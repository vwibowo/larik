# Extensibility

> The [core runtime contract](core-runtime.md) describes the current Bash-first implementation. HTTP/SSE is deferred; historical transport and specialized-tool details below are reference material.


Larik has seven extension mechanisms. Most either **add tools** to the registry or **run at points in the loop**; the TUI panels customize what you see without adding model tools.

| Mechanism | Seam | Configured by | Package |
|---|---|---|---|
| Subagents | the `task` tool | `.larik/agents/*.md`, `.claude/agents/*.md` | [subagent](../internal/subagent), [worktree](../internal/worktree) |
| MCP servers | `larik mcp` from Bash; rules name `mcp__server__tool` | `mcp_servers`, `.mcp.json` | [mcp](../internal/mcp) |
| Skills | system-prompt index + the `skill` tool + `/name` expansion | `SKILL.md` folders | [skills](../internal/skills) |
| Hooks | lifecycle points in the loop | `hooks` in settings | [hooks](../internal/hooks) |
| Language servers | edit/write results + the `lsp` tool | `lsp` in settings, or on `PATH` | [lsp](../internal/lsp) |
| Web | `web_fetch`, `web_search` tools | env keys, `web` in settings | [web](../internal/web) |
| TUI panels | footer status line + `/info` sidebar display | `status_line`, `sidebar` commands | [tui](../internal/tui) |

## Custom TUI panels

The TUI has two display-only customization points. `status_line` adds command output to the footer's left side while keeping Larik's model/context/cost and safety information on the right; `sidebar` adds command output below the built-in `/info` sections. Both commands receive the session JSON on stdin and may inspect the project (for example, to show Git changes). The payload includes Larik's `larik.activity`, `larik.active_tool`, `larik.turn_running` and `larik.background_tasks` fields, so a script can render activity-specific text or a simple animation.

Configure them in personal settings only, since each setting runs a shell command:

```json
{
  "status_line": {
    "type": "command",
    "command": "~/.config/larik/status.sh",
    "refresh_interval_ms": 1000
  },
  "sidebar": {
    "type": "command",
    "command": "~/.config/larik/sidebar.sh",
    "refresh_interval_ms": 1000
  }
}
```

The interval defaults to one second and accepts 300–60000 milliseconds. Commands run when session state changes and are polled at that interval; they have a five-second timeout. The sidebar command runs only while the sidebar is open. Footer output is limited to three lines and sidebar output to twelve lines, with output bytes capped. The footer's first custom line shares the row with Larik's built-in right-side information; additional custom lines appear below it. A shared `.larik/settings.json` cannot cause these commands to execute. These hooks customize displayed information; they do not add interactive TUI widgets or model tools. Use MCP or Larik's tool extension points for actions. See [Custom sidebar](../README.md#custom-sidebar) and [Status line](../README.md#status-line) for examples.

## Subagents

The `task` tool ([task.go](../internal/subagent/task.go)) lets the model delegate. A subagent is a full `Agent`, created with `parent.Spawn` ([spawn.go:50](../internal/agent/spawn.go:50)).

**What the child gets:**

- A fresh context (it can't see the conversation, so the prompt must be self-contained).
- A system prompt: the definition's body + a footer asking for a complete final report + the skills index, when the definition allows the `skill` tool + the shared context: the main prompt's safety rules, the env block, instructions and the date.
- The parent's tools filtered by the definition's `tools` list, minus `task`, `task_wait` and `task_stop` (no nesting).
- A model chosen by the task's `model` input, else the definition's `model`, else the parent's ([`Tool.model`](../internal/subagent/task.go)). Either can name a role (`worker`, `explore`, …) or a `provider/model`. The built-ins default to the `worker` and `explore` roles, and an unset role inherits. The task tool reads roles through `Tool.Roles` on every request, so `/routing` changes apply without a restart, and offers the `model` input only once some role has a model. Unmapped `opus`/`sonnet`/`haiku` aliases resolve only on Anthropic; elsewhere the child falls back to the parent's model with a notice.
- At most 100 model turns, or the role's `max_turns`. When the cap is hit, or the loop guard ([loop.go](../internal/agent/loop.go)) sees the same calls with the same results 4 times in 8 turns, the parent gets an error result telling it to check the child's changes, followed by the child's last message.
- Its own worktree when its role has `isolation: "worktree"` and neither the task nor the definition sets isolation. Only inside a git repository; elsewhere it works in place, with a notice.
- A smaller shared context when its role has `context: "minimal"`: `Tool.MinimalContextFunc` ([app.go](../internal/app/app.go)) in place of `ContextFunc`, built from `agent.MinimalContextSections` ([prompt.go](../internal/agent/prompt.go)) — the safety rules, the env block, this project's own `AGENTS.md`/`CLAUDE.md` with project scope for the instruction files.

**What it shares with the parent:** the permission checker (same mode and rules), hooks (with `SubagentStop` instead of `Stop`), the checkpoint store, language servers and the shell credential filter. Its usage is added to the parent's totals, priced for the model that served each request (`UsageInfo.Model`). A transcript is saved under `<session>-agents/`. The parent's session budget covers it too: `checkBudget` ([budget.go](../internal/agent/budget.go)) walks up to the root agent, whose cost already includes every subagent's spend.

**What comes back:** only the child's final text message, truncated to the tool output cap. Tool calls and permission prompts are forwarded as events labelled `Agent: "explore: find auth"`, so the UI can nest them, but they never enter the parent's context.

```mermaid
sequenceDiagram
    autonumber
    participant P as Parent Agent
    participant T as task tool
    participant W as worktree
    participant C as Child Agent
    participant F as Front end
    P->>T: tool_use task{subagent_type, prompt, isolation?}
    T->>T: agent.FromContext(ctx) → parent, emit
    opt isolation = worktree
        T->>W: Create(repo): git worktree add -b larik/task-xxxxxx at HEAD
        W-->>T: path, branch, base
        Note over T: cwd, perms.WithCwd,<br/>no checkpoints, no lsp tool
    end
    T->>C: parent.Spawn(opts).Run(ctx, prompt)
    loop child turn
        C-->>T: EvToolStart / EvToolEnd / EvPermission / EvNotice
        T-->>F: forwarded with Agent label
        C-->>T: EvUsage
        T->>P: AddUsage(model, usage)
    end
    C-->>T: EvAssistant (final text), EvDone
    opt worktree
        T->>W: Finish: commit leftovers, then remove if no commits or keep
        W-->>T: report: branch, files, how to diff and merge
    end
    T-->>P: tool_result = final text (+ worktree report)
```

`task` reports itself as read-only. The call itself changes nothing (every tool call inside the child is checked on its own), and read-only tools run in parallel, so several `task` calls in one response run as parallel subagents.

### Worktree isolation

With `isolation: "worktree"` (or `isolation: worktree` in the definition), the child works in its own checkout ([worktree.go](../internal/worktree/worktree.go)):

- Created under `~/.local/share/larik/worktrees/` from the current `HEAD`, on branch `larik/task-xxxxxx`. Uncommitted changes in your checkout are not included.
- The child's cwd, relative paths and path rules point into the worktree. Writes elsewhere ask for permission like any path outside cwd.
- On finish, leftover changes are committed (with `--no-verify`, falling back to a Larik identity). No commits → worktree and branch are deleted. Otherwise both are kept and the result tells the parent how to review (`git diff base...branch`) and merge.
- Git operations on the shared repo are serialized with a per-repo lock, so parallel tasks can start and finish safely.

### Background tasks

With `run_in_background: true`, `task` calls `parent.StartBackground` ([background.go:78](../internal/agent/background.go:78)) and returns `bg-N` immediately. At most 8 run at once.

```mermaid
sequenceDiagram
    participant M as Model
    participant A as Agent
    participant B as background hub
    participant F as Front end
    M->>A: task{run_in_background: true}
    A->>B: StartBackground(label, runChild)
    A-->>M: "Started background task bg-1…"
    Note over B: child runs on its own context,<br/>events go to Agent.Background()
    B-->>F: EvToolStart / EvPermission (labelled)
    B-->>F: EvTaskDone{bg-1, status, result}
    alt agent mid-turn
        A->>A: next loop iteration: takeNotifications()
        A->>M: task-notification appended to the next request
    else agent idle
        F->>A: RunNotifications(ctx)
        A->>M: new turn: task-notification + "Background task results arrived…"
    end
```

The model can also block with `task_wait` (all tasks or specific ids) or cancel with `task_stop`. Background tasks survive Esc on the foreground turn; `/tasks stop` or quitting stops them. In `-p` mode Larik exits only after every task has finished and been delivered.

### Definitions

Files are `<name>.md` with YAML frontmatter (`name`, `description`, `tools`, `model`, `isolation`) and a body that becomes the system prompt, the same format as Claude Code. Discovery ([defs.go](../internal/subagent/defs.go)), lowest to highest precedence: `~/.claude/agents`, `~/.config/larik/agents`, then `.claude/agents` and `.larik/agents` in each directory from the repo root down to cwd. Built-ins: `general-purpose` (all tools) and `explore` (read, grep, glob, lsp).

## MCP servers

[mcp.go](../internal/mcp/mcp.go) uses the official Go SDK over stdio, streamable HTTP or SSE.

- `NewManager(cfg).Start()` in `app.Setup` connects every enabled, approved server **in the background**, so startup isn't blocked.
- When the session selects `mcp`, `App.loadTools` starts the servers and adds no tools. `App.systemPrompt` adds one line naming the enabled servers and the `larik mcp` commands. `App.Open` starts an `mcp.Bridge` ([bridge.go](../internal/mcp/bridge.go)) and appends its socket and token to the Bash environment after credential scrubbing.
- `larik mcp` ([cmd/larik/mcp.go](../cmd/larik/mcp.go)) sends one `mcp.Request` to the bridge, or runs `Manager.Exec` itself when no bridge is set. `Exec` waits, bounded, for approved servers, then lists them, describes a tool, validates and calls it, or lists and reads resources. Images are saved to files, and their paths are printed.
- Permissions: `permission.MCPShellCall` recognizes `larik mcp call SERVER TOOL`, and `decideShell` judges it by the rules for `permission.MCPToolName(server, tool)`. That is the same function `mcp.ToolName` uses, so rule names can't drift.
- Each server tool is still a `tools.Tool` named `mcp__<server>__<tool>` (sanitized, de-duplicated) inside the manager, and `Manager.Registry` still builds the old tool set for callers that want one. It is read-only only if the server declares `readOnlyHint: true` **and** `openWorldHint: false`: an open-world tool could leak data through its inputs.
- Text results pass through. Images (PNG, JPEG, GIF or WebP, up to 5 MB and 4 per call) go to the model with the result; other images, audio and binary resources are summarized.
- **Deferred tools** ([deferred.go](../internal/tools/deferred.go)). The app collects the selected specialized tools (not MCP, which goes through Bash) in one deferred registry. `tools.Registry.Defer` keeps them in `byName` and adds `tool_search` and `call_tool` to the declared schemas.
  - `tool_search` carries the index of deferred tools in its description (names with short descriptions; past 8 KB names grouped by server, then counts), and returns definitions as text for keywords or `select:<names>`.
  - `call_tool` takes `{tool, arguments}`. `runTools` unwraps it with `Registry.ResolveCall` before `authorize`, so `permission.Decide`, hooks, the trace and the events all see the deferred tool's own name, input and read-only flag. Only the result block keeps the name the model called, which providers match results by.
  - The alternative, adding a tool to the request once it's found, would change the tool list mid-context and invalidate the prompt cache each time. Two fixed tools keep the prefix byte-identical and work with every provider; the cost is that arguments aren't schema-constrained by the API, so the model follows the schema it read. Larik closes the gap itself: `tools.InputValidator` checks the arguments against the server's `inputSchema` before the permission prompt, and a mismatch goes back to the model as `INVALID_ARGUMENTS` (see [tools](tools-and-permissions.md#argument-validation)).
  - `childTools` gives a subagent the deferred tools its definition allows, with the two tools over just those.
- Project-scoped servers need `/mcp approve`, pinned to `MCPServer.Hash()`.
- **Resources** ([content.go](../internal/mcp/content.go)): at connect, `open` notes whether a server has the resources capability; `Registry` then adds `list_mcp_resources` and `read_mcp_resource` (read-only). The agent attaches `@server:uri` mentions through the `agent.MCPContent` interface (`IsServer`, `ReadResource`), so the loop doesn't import the MCP package. A mention whose server isn't connected stays prose.
- **Prompts:** listed at connect and run as `/mcp__<server>__<prompt>`, expanded in `runWith` by `MCPContent.ExpandPrompt` (arguments in order, the last takes the rest). A failing expansion ends the turn with an error before any request.
- **OAuth** ([oauth.go](../internal/mcp/oauth.go)): streamable HTTP transports get an SDK `AuthorizationCodeHandler`. The SDK's SSE transport has no OAuth hook, so for `sse` servers the same handler sits in the HTTP client (`oauthTransport`): it adds the bearer token to the event stream's GET and each message POST, and on a 401 or 403 runs `Authorize` and sends the request once more (message bodies are buffered for the retry). Larik supplies the redirect (a local listener on `127.0.0.1`), the browser step and token storage (`mcp-auth/<server>-<url hash>.json`, `0600`, rewritten when a token refreshes). Background connections use a fetcher that fails with `errNeedsLogin`, giving `StateNeedsAuth` rather than a surprise browser window; `Manager.Login` reconnects with an interactive one. Without `oauth.client_id` the client registers dynamically. `oauth` is part of `MCPServer.Hash()`, so changing it needs re-approval for project servers.

## Skills

[skills.go](../internal/skills/skills.go) implements [Agent Skills](https://agentskills.io) with **progressive disclosure**:

1. At startup, `Discover` scans the skill roots (user dirs, then `.agents/skills`, `.claude/skills`, `.larik/skills` from repo root to cwd; later overrides earlier).
2. Sessions with the `skills` add-on include `name: description` lines in the system prompt (`Set.Index`). The app reloads the index for each fresh context, so a new or edited skill is picked up after `/clear`.
3. When a task matches, the model calls the read-only `skill` tool to load the full body, then reads bundled files with normal tools.
4. The user can run a skill directly with `/name args`; `Set.Expand` replaces the prompt with the body (`$ARGUMENTS` substituted).

Frontmatter flags: `disable-model-invocation` removes a skill from the index; `user-invocable: false` hides it from `/`. The `skills.hide` setting does the same as `disable-model-invocation` for skills whose names match its `path.Match` patterns (`Set.Hide`, applied again on each `Reload`). Hiding only narrows what the model is offered, so `config.merge` adds up the patterns from every file, shared ones included. The `/config` row edits only `LocalSettingsPath` (`Config.SetProjectSkillsHide`): showing the merged list and saving it to the user config would carry one repository's shared patterns into every project.

**Custom commands** (`commands/<name>.md` under `~/.claude`, the config dir, and `.claude` or `.larik` from repo root to cwd) are loaded into the same `Set` by `parseCommand`, with `Skill.Command` set. Their roots come first in `Roots`, so a skill overrides a command of the same name. Frontmatter is optional (the first body line stands in for a missing description); only commands with a `description` are model-invocable. `argument-hint` is read as a raw line, because Claude Code's `[a] [b]` style isn't valid YAML. When the user runs one, the agent replaces each `` !`cmd` `` with the bash tool's output, but only for commands `permission.Decide` allows without asking ([inline.go](../internal/agent/inline.go)); the rest are left out with a note. `allowed-tools` isn't honored, because a repository's file must not grant itself permissions.

**Built-in commands** ([builtin.go](../internal/skills/builtin.go)): `/review` and `/security-review` are command files embedded in the binary (`internal/skills/builtin/*.md`), added to the `Set` before any root, so a command or skill of the same name on disk replaces them (without counting as shadowed). They are user-invocable only, so the skills index, and with it the system prompt, is unchanged. Their body has a `{{CHANGES}}` marker, which `runWith` fills with `Agent.reviewChanges` ([review.go](../internal/agent/review.go)) instead of passing the text through `runInline`: the diff would otherwise have any `` !`command` `` it quotes executed. `collectChanges` picks the scope from the arguments (a PR number through `gh`, a revision or range checked with `rev-parse --verify --end-of-options`, otherwise the working tree, the branch's commits since the default branch, or the last commit) and runs git directly, without a shell, with `--no-ext-diff --no-textconv` and `core.fsmonitor=false` so the repository can't make it run a program. The fixed, read-only Git commands work in Plan mode.

## Hooks

[hooks.go](../internal/hooks/hooks.go) runs shell commands at lifecycle points, in Claude Code's format, so existing scripts work.

```mermaid
flowchart LR
    SS["SessionStart"] --> UPS["UserPromptSubmit"] --> PC["PreCompact<br/>(when compacting)"] --> REQ(("model<br/>request"))
    REQ --> PTU["PreToolUse"] --> PERM{{"permission"}} --> RUN(("tool")) --> POST["PostToolUse"] --> REQ
    PERM -.-> NOTE["Notification"]
    REQ --> STOP["Stop / SubagentStop"]
    STOP -->|"block: continue"| REQ
    STOP --> END(("turn ends"))
    END -.-> SE["SessionEnd<br/>(on exit)"]
```

How a hook runs ([hooks.go:191](../internal/hooks/hooks.go:191)):

- Matchers are case-insensitive regexes over the target (tool name, or `startup`/`resume`/`clear`, or compaction trigger). All matching hooks for an event run **in parallel**; results are combined.
- Stdin is a JSON payload (`session_id`, `transcript_path`, `cwd`, `hook_event_name`, `tool_name`, `tool_input`, `tool_response`, `permission_mode`, …). `LARIK_PROJECT_DIR` and `CLAUDE_PROJECT_DIR` are set. Each hook has its own process group and a timeout (60 s default).
- **Exit 0**: success; stdout may be JSON with `decision`, `reason`, `continue: false` + `stopReason`, `systemMessage`, or `hookSpecificOutput` (`permissionDecision`, `updatedInput`, `additionalContext`).
- **Exit 2**: block; stderr is the reason and goes to the model (for `PreToolUse` it's a deny).
- **Other codes**: non-blocking error shown to the user.

**Prompt hooks** (`"type": "prompt"`, [prompt.go](../internal/hooks/prompt.go)) send the hook's `prompt`, with `$ARGUMENTS` replaced by the input JSON, to a model through the runner's `Evaluator`, which `app.hookEvaluator` supplies per session: the hook's `model`, else the `explore` role, else the session's model, with spend added to the agent's totals. The hooks package itself has no model code. The reply is parsed for `{"ok": …, "reason": …}` (prose or a code fence around it is tolerated, as is the older `decision: approve|block`), and `ok: false` becomes the same `Result` as exit code 2. Unreadable answers, timeouts (30 s default) and errors fail open with a message.

A worked `Stop` hook, "run the tests before the turn may end", is in the README under [hooks](../README.md#hooks) with a script in [examples/require-tests.sh](examples/require-tests.sh); it relies on the exit-2 and five-continuation behavior above, and `internal/hooks/recipe_test.go` runs it against a scratch repository so the two don't drift apart.

Inside the agent ([agent/hooks.go](../internal/agent/hooks.go)), hook output enters the conversation wrapped in `<hook-context source="…">` or `<hook-feedback source="…">` tags, so the model can tell it apart from the user.

## Language servers

[lsp/manager.go](../internal/lsp/manager.go) starts built-in servers (gopls, typescript-language-server, pyright, rust-analyzer, clangd) when their binary is on `PATH`, lazily on the first matching file, once per project root.

Language servers come with the `lsp` add-on. The model edits files through Bash, so Larik cannot tell which file a command changed and appends no diagnostics to `bash` results; the model asks the `lsp` tool's `diagnostics` action, or runs the build. Where Larik does know the file, after `apply_code_action` or `notebook_edit`, `tools.Env.Diagnostics` syncs it to its server and waits (up to 3 s; 15 s while the server is loading) for fresh diagnostics, then appends new errors and warnings to the tool result, such as `ERROR 5:19 undefined: gret`.

Servers that support **pull diagnostics** (a `diagnosticProvider` in `initialize`, or a dynamic registration for `textDocument/diagnostic`) are asked with `textDocument/diagnostic` after the sync; a failed or unsupported pull falls back to waiting for `publishDiagnostics`.

The read-only `lsp` tool offers definition, references, hover, symbols, workspace symbols, diagnostics and **code actions** ([actions.go](../internal/lsp/actions.go)). `code_actions` refreshes the file's diagnostics and passes those overlapping the line, so quick fixes come back. `apply_code_action` (not read-only; rules and modes treat it like `edit`) re-requests the actions on the current text, picks one by title, resolves it with `codeAction/resolve` if the edit is deferred, applies its `WorkspaceEdit` (`changes` or `documentChanges`; file creates, renames and deletes are refused) through `tools.Env.RewriteFile` (project boundary, protected paths, undo snapshot, atomic replace), then runs its command. The client answers the server's `workspace/applyEdit` only while that command runs; any other time it refuses, so a server can't change files on its own.

## Web

`web_fetch` ([fetch.go](../internal/web/fetch.go)) converts HTML to Markdown (stripping scripts, nav, headers, footers), resolves links, pages long content with `start`/`max_length`, and caches for 15 minutes. `web_search` picks a backend (Brave, Tavily, SearXNG) from personal config or environment keys. Both ask before running; see [security](security.md#web-tools) for the network protections.

### Browser

The classic `desktop_page_*` browser automation tools and page-control API have been retired. Larik Desktop still has native browser panes, while CLI and TUI sessions do not register those Desktop tools.

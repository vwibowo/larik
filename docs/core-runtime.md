# Core runtime

Larik follows FreeHand's small model interface while keeping explicit modes, session approvals, context recovery, and task supervision. There is one Bash-first runtime for direct API models. The opt-in Claude CLI adapter owns an inner loop and advertises that difference.

## Architecture

`internal/app` composes the runtime. `internal/agent` owns turns, streams and active memory behind execution (`ToolExecutor`), persistence (`Transcript`), optional language-service (`LanguageServices`), and task adapters. Provider SDKs, concrete LSP processes, HTTP types and frontends stay outside the loop. `internal/permission` owns decisions; `internal/tools` owns shell processes and output; `internal/subagent.Control` owns tasks; `internal/worktree` owns isolated snapshots.

Every call receives one result, including errors and cancellation. Deferred extension calls are unwrapped before authorization. Results retain call order. The agent mutex is not held across providers, execution, or transcript writes. The system/tool prefix stays fixed within a context. A compact runtime meter appends usage, context, cost, elapsed time and task count to results.

The four default schemas are `bash`, `task`, `context`, and `ask_user`. A test pins their combined size (`TestDefaultToolBudget`), and the runtime prompt has its own limit (`TestPromptSizeBudget`). Growing either takes `larik bench` evidence. LSP, skills, memory, notebook, raw-output lookup and web adapters are explicit extensions. MCP adds no schemas: the model reaches servers from Bash with `larik mcp` (see below). Disabled MCP servers do not connect. Execution profiles, automatic approval classifiers and model-driven plan exits are removed; old execution configuration is rejected rather than migrated.

## Modes and approvals

Build allows recognized reads, project file operations and builds/tests. Destructive Git changes, bulk deletion, credentials, outside-project writes, external mutations and unknown execution ask. Plan and Chat deny project mutations and unknown execution; Plan produces a plan and stops, Chat answers conversationally. Only user actions change modes. Tightening cancels active work before changing permissions. Yolo bypasses permission decisions; validation, cancellation and resource limits remain.

Bash inspection uses `mvdan.cc/sh/v3/syntax` and examines quoting, compound statements, redirects and nested commands. Personally configured credential paths include symlink targets. Dynamic execution is unknown. `larik mcp call SERVER TOOL` is judged as `mcp__SERVER__TOOL`. Deny rules stop it. Personal allow rules permit it in every mode. Otherwise it asks in Build and is denied in Plan/Chat. Server annotations never grant authority.

Inspection is **advisory, not an OS sandbox**. Recognized builds execute repository code with account privileges. Approved programs can perform effects the inspector cannot infer.

Exact grants and approved standing scopes live in private `<session>.jsonl.grants.json` files. Exact keys bind the project, command, executable and script content. Changed scripts invalidate grants. Resume retains them; children share the policy within its scope; forks and new sessions start fresh. Approval never writes project defaults, and edited context cannot grant authority. Shared configuration can only tighten access.

## Execution and research

Bash accepts `command`, optional `timeout_s`, `background`, `raw_output`, and explicit checkpoint paths. Foreground timeout defaults to 120 seconds; zero disables the deadline. There is no 600-second ceiling. Background jobs have no deadline unless requested. Cancellation terminates owned process groups. Overflowing duration values are rejected.

Conservative output compression is enabled by default. Recognized formats can be shortened; unknown output and diagnostics survive. Exact output remains in private files and the result includes a Bash-readable path. `raw_output: true` bypasses filtering without rerunning the command. Savings are estimates; billing uses provider-reported usage.

`larik web search QUERY` uses personally configured Brave, Tavily or SearXNG search. Missing configuration returns an actionable error. `larik web fetch URL` uses bounded fetching, metadata-address protections and HTML conversion. Both work through Bash in Plan/Chat. Optional web adapters remain deferred tools.

Headless mode denies interactive approvals immediately and returns nonzero when approval is required. Trusted personal rules or Yolo can authorize intentional unattended operation. Managed jobs are drained before successful completion.

## MCP through Bash

As in FreeHand, MCP servers are not model tools. With the `mcp` add-on, the system prompt lists the configured server names once per fresh context. The model runs `larik mcp list|describe|call|resources|read` from Bash. In a session, the command reaches the session's `mcp.Manager` through `mcp.Bridge`: a Unix socket in a private `0700` directory, authenticated by a random per-session token passed in `LARIK_MCP_SOCKET`/`LARIK_MCP_TOKEN`. Connections stay warm, and server credentials never enter the scrubbed Bash environment. Without a bridge, `larik mcp` connects the approved servers itself for one command. Arguments are validated against the server's schema before the call, and returned images are written to files.

## Instruction trust

Project `AGENTS.md`/`CLAUDE.md` files and project skills reach the model only when the folder is trusted. Trust comes from `trust_instructions` in private project settings (`/trust on|off`) or from `--trust-project` for one process. Shared configuration cannot set it. The user's global `AGENTS.md` and user skills always load. Untrusted project skills stay available to the user as `/name`, but are hidden from the model's index and the `skill` tool. Subagents (`subagent.Control.Trusted`) follow the same decision. The change applies from the next fresh context, which keeps the prefix stable.

## Progress reminders

In interactive root sessions, `progress_updates` (default on) appends `<progress-reminder>` to a tool-result batch. This happens after five consecutive responses without text, or after one silent response and a minute without text. At most three reminders are sent until the model writes again. Like the runtime meter, the reminder rides on a tool result: it starts no request, interrupts nothing, and leaves the prefix and the append-only transcript alone. Subagents, unattended runs and the Claude CLI runtime get none.

## Context management

`<session>.jsonl` is append-only audit history. `<session>.jsonl.context.json` is editable active memory:

```json
{"revision":1,"messages":[{"role":"user","blocks":[{"type":"text","text":"Relevant task context"}]}]}
```

`context` with `action: "status"` reports its path and private scratch directory. The model can shorten or reorganize completed exchanges, retaining the exported revision. System instructions, schemas, modes and grants are outside this file. Plan/Chat permit owned memory and scratch writes, while arbitrary scripts remain denied.

Edits load between complete exchanges. Validation checks revisions, roles, block types, signed provider blocks, and ordered tool pairs. Messages created since export are retained as a live tail. Accepted replacements become journal events. Malformed/stale edits retain prior memory. Transcript-schema rejection by the provider restores the previous context and retries once. Resume and fork replay memory events without rewriting actual history or usage.

`context compact` queues a summary after the batch; `/compact` requests it manually. Automatic compaction starts at 85% of the effective window. Input accounting uses measured usage and estimates for additions; outgoing response tokens are bounded by remaining room. Unknown windows use the catalog fallback as an estimate.

Older history is summarized without tools. Recent complete exchanges are retained up to the smaller of 20,000 tokens or 20% of the window; the latest user request survives verbatim. Summary usage counts against session limits. Failed summaries preserve context. Overflow permits one recovery attempt. A prefix that itself fills the window cannot be repaired by summarizing messages.

The Claude CLI disables native execution tools and bridges actions through Larik. Active-file edits, Larik compaction and the 85% check apply between outer invocations. Inner context management belongs to the CLI. `/compact` uses a separate tool-free invocation; edits cannot change a running inner context.

## Parallel tasks

Task actions are `spawn`, `list`, `wait`, `cancel`, `diff`, and `integrate`. Spawn accepts a complete prompt, `kind: "research"` or `"build"`, and an optional model/role. Research children share the project under a restricted checker. Writers require Build/Yolo and Git. Child registries omit delegation, limiting depth to one.

Writers receive worktrees seeded with tracked and non-ignored untracked parent files, including deletions. An index-tree baseline records dirty parent state without creating a commit. Only child changes relative to that baseline are returned.

`diff` returns a patch and review hash. Integration requires that hash, rechecks current child content, project permissions and patch applicability under a repository lock, and checkpoints changes. Conflicts retain the worktree and leave project files unchanged. No commit is created automatically. Pending writer metadata persists beside the session and is reviewable after resume; processes are not restarted.

Defaults: four concurrent children, one delegation level, 100 turns, and the parent's model. Personal `tasks.concurrent` and `tasks.max_turns` override limits. Root spending limits include child usage exactly once. Admission limits can be exceeded by already-running requests before usage is reported.

## Delivery and compatibility

If startup reports an obsolete execution setting, remove `execution` and `model_execution` from the configuration file named in the error. Provider, model, and authentication settings can remain. These keys no longer select runtime behavior.

TUI and headless are supported. Desktop's terminal launcher runs the same TUI. `larik serve` returns an explicit unavailable error until HTTP/SSE integration is completed separately. Retained transport rendering helpers cannot re-enable retired tools or change modes.

There is no migration profile or alias for retired modes. Direct provider adapters and existing authentication remain. Packaging stays local; this refactor does not publish, push, tag, or add remotes.

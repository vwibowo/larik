# How Larik compares

Every coding-agent harness has the same core: a loop that sends a conversation to a model, runs the tools it asks for, and sends back the results. They differ in what they optimize around that loop. This page describes Larik's choices and how they compare with the approaches other well-known harnesses take.

The comparisons describe publicly documented behavior at a high level. These projects move fast; check their docs for current details.

## At a glance

| | **Larik** | FreeHand | Claude Code | OpenAI Codex CLI | Gemini CLI | OpenCode | Aider |
|---|---|---|---|---|---|---|---|
| Language / distribution | Go, one static binary | Python (runtime: standard library only) | TypeScript (Node) | Rust | TypeScript (Node) | TypeScript + Go TUI | Python |
| Model providers | Anthropic, OpenAI, Gemini, Ollama, any OpenAI-compatible, ChatGPT plan, Claude Code CLI | OpenAI, Anthropic, OpenAI-compatible, Bedrock, Azure, Vertex, gateways | Anthropic (incl. via cloud platforms) | OpenAI-first, others configurable | Gemini-first | Many | Many |
| What the model sees before a task | A ~130-word prompt and 4 tools: `bash`, `task`, `context`, `ask_user` | A ~200-word prompt and 1 tool: `bash` | A long prompt and many specialized tools | Several tools | Several tools | Several tools | Edit formats parsed from text |
| Usage visible to the model | Runtime meter on every tool result | Meter after every turn | — | — | — | — | — |
| Context management | Model-editable `context.json`, plus automatic compaction at 85% | Model prunes its own transcript; compaction off by default | Automatic compaction | Automatic compaction | Automatic compaction | Automatic compaction | Repo map, manual |
| MCP | From Bash (`larik mcp`), judged by `mcp__…` rules | From Bash | Model tools | Model tools | Model tools | Model tools | — |
| Approvals | Modes (Build, Plan, Chat, Yolo), Bash inspection, session grants | None (a `pre_bash` hook can block) | Modes and rules | Approval modes | Approval modes | Rules | Confirmations |
| OS sandbox for shell | No (inspection is advisory) | No (container recommended) | Available (Seatbelt / bubblewrap) | Seatbelt / Landlock, central to its design | Optional containers / Seatbelt | No | No |
| Repo instruction files | Only in folders you trust | Only in trusted folders | Loaded | Loaded | Loaded | Loaded | Conventions file |
| Subagents | `task`: parallel research and writers in git worktrees, integrated after a hash-checked review | None, by design | Built in | — | — | Built in | — |
| Hooks, skills, custom commands, `.mcp.json` format | Claude Code–compatible | Own hooks, skills | Native | Own formats | Own formats | Own formats | — |
| Headless and API | `-p` (text / JSON events) | `run`, ACP, web UI | `-p`, SDK | `exec` mode | Non-interactive mode | Server + clients | Scripting |

## What makes Larik different

### 1. Provider-neutral, but cache- and reasoning-correct

Many multi-provider harnesses translate every conversation into a lowest-common-denominator format, which throws away provider-specific state: Anthropic thinking signatures, OpenAI encrypted reasoning, Gemini thought signatures. Losing them makes models less capable across turns, or makes the API reject the request.

Larik keeps a neutral transcript where each block remembers its producer (`Message.Model`, `Block.Provider`), plus an opaque escape hatch (`BlockOpaque` + `Raw`). At request time `ReplayableBlocks` sends each provider only what it can accept. You can switch from Claude to GPT to a local model mid-session and back, and each model gets its own reasoning replayed. See [providers](providers.md#switching-providers-mid-conversation).

The OpenAI adapter uses the Responses API statelessly (`store: false` + encrypted reasoning), so no conversation state lives on the vendor's servers, which also makes fork and resume trivially correct.

### 2. Prompt-cache stability as a design rule

Several choices exist only to keep the prompt prefix byte-identical between requests, so every request after the first reads from the provider's cache (cheaper and faster):

- The system prompt changes only at a fresh context: instruction-file edits, new skills and a language change all wait for `/clear`.
- The tool set is fixed per context, and MCP adds nothing to it: servers are reached from Bash, so connecting or approving one never changes the prefix.
- The transcript is append-only: `/undo` becomes a note on the next message rather than an edit.
- Compaction is one clean cut to a single summary, done with the same prefix so the summary request is itself cached.

Most harnesses benefit from caching; Larik treats cache invalidation as a bug. See [agent loop: why](agent-loop.md#why-the-loop-looks-like-this).

### 3. FreeHand's small model interface, with modes and review kept

[FreeHand](https://github.com/microsoft/FreeHand) (Microsoft) argues that a frontier model needs very little from its harness: "minimal for the model, complete for the human." Larik follows that design for what the model sees, and keeps more for the human.

Taken from FreeHand:

- **A short prompt and Bash.** About 130 words and four tools. Tests pin both sizes, and growing them takes `larik bench` evidence.
- **A usage meter the model sees.** Context, window, tokens, cost, time and running tasks ride on each tool result.
- **Context the model can manage.** It can edit `context.json` and ask for compaction itself.
- **MCP from Bash.** `larik mcp` keeps the tool list fixed whatever servers are connected.
- **Progress reminders.** These ask a silent model for a status line without starting a request.
- **Trusted folders.** A repository's `AGENTS.md`/`CLAUDE.md` and skills reach the model only after you trust the folder.

Kept, where FreeHand deliberately has none:

- **Modes and approvals.** Build, Plan, Chat and Yolo, with Bash inspection (`mvdan.cc/sh`) and session grants bound to the exact command and script content. FreeHand runs every command with no approval and recommends a container instead.
- **Subagents.** `task` runs research children and writers in git worktrees. Writer changes come back as a diff with a review hash and are applied only through `integrate`.
- **Automatic compaction at 85%.** It's on by default, and the model can manage context too. FreeHand turns automatic compaction off by default. Its own results show weaker models doing better with more help from the harness, and Larik runs many local and small models.

See [core runtime](core-runtime.md) and [shell command access](security.md#shell-command-access).

### 4. One event stream, many front ends

The loop emits a single `Event` stream and needs only permission replies back. The TUI and `-p` headless mode (text or JSON lines) are thin consumers that share the same JSON schema. The HTTP + SSE server is unavailable until it is reconnected to the new core ([core runtime](core-runtime.md#delivery-and-compatibility)). Adding an editor integration or web UI means consuming events, not forking the loop. See [architecture](architecture.md#one-event-stream-three-front-ends).

### 5. Compatible with the Claude Code ecosystem

Hooks (same events, stdin payload, exit codes, JSON output; `CLAUDE_PROJECT_DIR` set), skills (`~/.claude/skills`, `.claude/skills`), custom commands (`.claude/commands/*.md`, with `$ARGUMENTS`, `$1`… and `` !`cmd` ``), subagent definitions (`.claude/agents/*.md`), `CLAUDE.md` instructions and `.mcp.json` all work unchanged. A team can adopt Larik for non-Anthropic models without rewriting its automation. Where Larik differs, it tightens: project hooks and project MCP servers need approval pinned to a content hash. A repository's instructions and skills need a trusted folder (`/trust on`). Hooks on `mcp__…` tool names don't fire, because MCP calls are `bash` commands.

### 6. Shared config can't loosen security

Settings from the repo (`.larik/settings.json`, `.mcp.json`) can only make things stricter: disable LSP servers or web tools. Broader access (shell credential passthrough, new LSP commands, the search backend, approvals) is honored only from personal files. Cloning a repo can't widen what the agent may do. See [state: config layers](state-and-persistence.md#configuration-layers).

### 7. Language servers on request

The `lsp` add-on gives the model diagnostics, definitions, references and code actions from the project's language servers. It is opt-in, like every tool beyond the four defaults.

### 8. Parallel, isolated subagents with a review step

The `task` tool spawns research children, which share the project under a read-only checker, and build children, each in its own git worktree seeded with your uncommitted state. Up to four run at once. A writer's changes never touch your checkout until the parent calls `diff`, gets a review hash, and calls `integrate` with it. Integration rechecks the content and permissions under a repository lock, and checkpoints the result for `/undo`. See [core runtime: parallel tasks](core-runtime.md#parallel-tasks).

### 9. Local models are first-class

The Ollama adapter uses the native API to request a usable context window (Ollama's OpenAI-compatible endpoint silently loads 4096 tokens), reads back the window actually loaded, warns when a request fills it, and warns when a model can't call tools. Compaction sizes itself to the real window.

## Trade-offs

Choices that cost something:

- **No text-based edit formats.** Larik requires native tool calling. Models without it (some small local ones) can't work, where Aider's diff formats would. Larik only warns when a model can't call tools.
- **Bash-first suits strong models best.** Fewer, more general tools leave more to the model. FreeHand's own benchmarks report that the advantage reverses for weaker models, so check a model with `larik bench` before relying on it.
- **Sessions are never pruned.** Session files keep everything, including history from before compaction. Worktrees kept by subagents stay until `/worktrees remove`. Checkpoint snapshots, which are full copies of edited files and may include secrets, are kept for 7 days by default (`checkpoint_retention_days`) so `/undo` works after a resume, then deleted at startup.
- **`/undo` has limits.** In a git repository it restores what shell commands changed in files git tracks (or would track), plus any files a `bash` call lists in `checkpoint_paths`. It doesn't see other files git ignores, changes a command makes by moving `HEAD`, a file an MCP server writes, or anything outside a repository. It reaches back as far as snapshots are kept (7 days by default) within a session (including after `larik -c`), but a branch starts with no undo history. Git remains the safety net.
- **MCP through Bash.** Server tools aren't schema-checked by the model API, because the model writes the JSON in a shell command. `larik mcp call` validates it against the server's schema before calling. A tool's read-only annotation no longer skips the approval prompt: trust a server with an allow rule such as `mcp__docs`. Outside a session, `larik mcp` starts stdio servers for each command, which is slower.
- **Untrusted folders get less help.** Until you run `/trust on`, the model doesn't see the repository's `AGENTS.md` or skills. The startup notice says what is being left out.
- **Prompt changes wait for a fresh context.** Edits to `AGENTS.md`/`CLAUDE.md` and new skills take effect after `/clear` or in a new session, not mid-conversation.
- **Compaction is lossy.** One summary replaces the whole context and nothing from before it is replayed. The summary names the transcript file so the model can grep it for exact details, but it has to think to look.

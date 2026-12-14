# State and persistence

> The [core runtime contract](core-runtime.md) describes the current Bash-first implementation. HTTP/SSE is deferred; historical transport and specialized-tool details below are reference material.


Larik keeps several kinds of state on disk. All of it is under `~/.local/share/larik` (or `$XDG_DATA_HOME/larik`), except config.

```
~/.local/share/larik/
├── sessions/<cwd-slug>/
│   ├── 20260927-101500-a1b2c3.jsonl          one session (or branch)
│   ├── 20260927-101500-a1b2c3.status.json    what the session is doing, for other processes
│   ├── 20260927-101500-a1b2c3-agents/        subagent transcripts for that session
│   │   └── 20260927-101733-d4e5f6.jsonl
│   └── 20260927-101500-a1b2c3.trace/         debug mode only: events.jsonl + http/ bodies
├── checkpoints/<session-id>/<turn>/
│   ├── manifest.json                         which files, whether they existed, mode
│   └── 0.bin, 1.bin, …                       original bytes
├── worktrees/<repo>/task-xxxxxx/             isolated subagent checkouts
├── memory/<root-slug>/<name>.md              notes kept across sessions, per project
├── memory/_user/<name>.md                    notes that apply to every project
├── browser-profile/, browser-downloads/      the browser tools' Chrome profile and downloads
└── logs/                                     mcp-<name>.log, lsp-<name>.log
```

## Sessions: append-only JSONL

[internal/session/session.go](../internal/session/session.go). One file per session, one JSON object per line. Nothing is ever rewritten.

```mermaid
classDiagram
    class Entry {
        ID string
        ParentID string
        Type meta, message, compaction, usage, task, decision, recovery
        Time
        Message *llm.Message
        Usage *llm.Usage
        Summary string
        Model string
        Meta *Meta
    }
    class Meta {
        Cwd, Provider, Model
        ForkOf string
        ForkAt int
    }
    class State {
        Meta
        Messages []Message
        All []Message
        Usage, Cost
    }
    Entry --> Meta
    State <.. Entry : replayed into
```

| Entry type | Written when | Effect on replay |
|---|---|---|
| `meta` | Session created (first line) | Cwd, provider/model, tool add-ons, fork origin |
| `message` | Every user or assistant message, with usage on assistant messages | Appended to both `Messages` (the context) and `All` (display history) |
| `compaction` | After a successful compaction | `Messages` is reset to the single summary message, which names this file so the model can grep it; `All` keeps everything; optional input/summary/saved-token metrics restore session compression totals |
| `usage` | Spend made on this session's behalf outside its transcript (subagents) | Added to usage and cost |
| `decision` | A tool call was authorized or refused (rule, mode, session grant, hook or user), except reads allowed by rules or mode | Ignored by replay, and not copied into a branch (a fork starts with a fresh audit trail) |
| `recovery` | Resuming after a torn final line | Marks the preceding incomplete line as recoverable; has no effect on messages |

Every entry has an `id` and the `parent_id` of the previous entry, so the file is also a linked list. `read` tolerates a torn last line after a crash. Opening it for appending adds a `recovery` entry after the incomplete line; other malformed lines cause loading and forking to fail rather than silently dropping history.

**Why append-only?** Three reasons: a crash can't corrupt earlier history; provider prompt caches and thinking-block rules depend on earlier messages never changing; and forking, resuming and inspecting the transcript all read the same simple file. Operations that feel like edits are expressed as new entries: compaction adds a summary, `/undo` adds a note to the next message, `/clear` just starts a fresh in-memory context while the file continues.

### Status files

[internal/status](../internal/status/status.go). Beside each session, `<id>.status.json` says what the session is doing for any process that wants to know, such as the desktop app's sidebar. It is the one file here that is rewritten: whichever front end has the session open (TUI, `-p` or `serve`) replaces it in one rename whenever its status changes.

```json
{"state":"blocked","kind":"permission","msg":"needs your permission to use bash","pid":4242,"front_end":"tui","updated":"2026-11-02T03:04:05Z","reported":"2026-11-02T03:04:05Z","usage":{"model":"gpt-6-luna","provider":"codex","mode":"build","tokens":5637,"window":272000}}
```

The states are those of the [OSC 7501](https://www.superlogical.com/rex/docs/build/program-status) program status protocol, which the TUI also sends to its terminal: `idle`, `working`, `done`, `blocked` (with `kind` `permission` or `question`) and `error`. `working` and `blocked` hold only while the process in `pid` runs; a reader treats them as `idle` once it has exited, and the front end sets `pid` to 0 when it lets go of the session. `done` and `error` stay. The TUI also writes `usage`: the model and provider, the permission mode, `cost_usd` as its footer counts it (left out for a model without a price, as one paid for by subscription), and `tokens` of the model's context `window` the conversation takes. That changes without the status changing, so `updated` is when the file was last written and `reported` when the status last changed: consumers can use `reported`, falling back to `updated` in older files. The transcript stays the record: a missing or unreadable status file just means nobody has reported anything.

When a session's metadata records no add-ons (sessions from before v3, including those with legacy profile metadata), Larik opens it with the four default tools and replays the saved messages, including historical tool calls and results. The transcript keeps its original metadata line. New forks record their own add-on selection.

## Branches: fork and rewind

A branch is a new file. `session.Fork` copies the first `keep` messages (and any compaction entries among them) into a new session whose meta records `fork_of` and `fork_at`. Compaction summaries are copied so the active context is identical, but their accounting fields are omitted just like prior usage, so the branch starts with fresh totals. The source is never touched.

`keep` must fall on a **turn boundary**: the end of the transcript, or the index of a prompt (`IsPrompt`: a user message with text and no tool results). That guarantees a branch never ends with a `tool_use` missing its `tool_result`.

```mermaid
flowchart LR
    subgraph A["session A (original, untouched)"]
        a1["P1"] --> a2["R1"] --> a3["P2"] --> a4["R2"] --> a5["P3"] --> a6["R3"]
    end
    subgraph B["session B: /fork (fork_of=A, fork_at=6)"]
        b1["P1…R3 copied"] --> b2["P4"] --> b3["R4"]
    end
    subgraph C["session C: /rewind 2 (fork_of=A, fork_at=2)"]
        c1["P1, R1 copied"] --> c2["P2' (edited)"] --> c3["R2'"]
    end
    a6 -.-> b1
    a2 -.-> c1
```

- `/fork` and `larik -c --fork`: branch at the end and continue there.
- `/rewind n`: branch just before prompt `n` and put that prompt back in the input box to edit. When files changed since that prompt, it first asks whether to restore them (see [Checkpoints](#checkpoints-and-undo)); `/rewind n files` and `/rewind n keep` answer in advance.
- Usage is not copied: each branch reports only its own spend.
- Rewinding changes the conversation, and optionally the files: `/undo` still reverts one turn at a time, while `/rewind` can revert every turn since a prompt in one step.

## Checkpoints and /undo

[internal/checkpoint/checkpoint.go](../internal/checkpoint/checkpoint.go). Each user prompt starts a turn (`BeginTurn`). The first time a tool is about to write a named path during that turn (a `bash` call's `checkpoint_paths`, `notebook_edit`, `apply_code_action`), `tools.Env.BeforeWrite` calls `Capture`, which saves the file's bytes and mode (or records that it didn't exist) and writes a manifest. Later writes to the same path in the same turn are not captured again, so the snapshot is always the state before the turn.

```mermaid
stateDiagram-v2
    [*] --> TurnOpen: BeginTurn (prompt sent)
    TurnOpen --> TurnOpen: Capture(path), first write per path saves original
    TurnOpen --> TurnOpen: later writes to same path, no-op
    TurnOpen --> TurnOpen: BeginTurn (next prompt) pushes a new turn
    TurnOpen --> Restoring: /undo
    Restoring --> TurnOpen: pop latest turn with files, restore in reverse order,<br/>delete files that did not exist, drop its snapshot dir
    Restoring --> TurnOpen: agent queues a note: "user reverted … re-read these files"
```

`Undo` skips turns that changed no files, so it always reverts the most recent turn that did something. Restores are confined to the project root; symlink paths and protected project files are rejected. Each restored file replaces its directory entry rather than following a changed symlink, and restores its original permissions. Manifests are saved through a temporary file and atomic rename. Afterwards the agent queues a `<system-note>` for the next message telling the model which files were reverted, so it re-reads them instead of trusting stale content.

**Concurrent subagents.** An in-place subagent gets its own explicitly owned checkpoint unit, so its edits never attach to whichever foreground turn happens to be current. If it finishes while its originating turn/unit remains open, it joins that undo group; otherwise it remains independently undoable. Ownership, grouping and snapshot ordering survive resume; old manifests remain readable. `/undo` and file-restoring rewind refuse while an in-place subagent can still write, including before its first snapshot. After tasks finish, restoring only one group also refuses if it could discard another group's changes to the same file; rewind to before both to restore them together. Shell tracking cannot reliably distinguish concurrent authors, so ambiguous overlapping shell changes conservatively require a combined rewind, even when a command was only observing another task's edit. Worktree subagents remain outside this checkpoint store.

**Rewinding files.** Each turn or task unit records when it first changed a file. `Store.Since(t)` lists the files changed at or after `t`, and `Store.UndoSince(t)` restores the earliest saved state per file across the selected units, so each file ends as it was before the earliest of them (a file the turns created is removed). `/rewind n` uses the time the prompt was written to the session file as `t`, and restores before branching: a branch whose files still held later changes would disagree with the conversation it continues, so no note is queued for the model. Turns saved before this timestamp existed are dated by their manifest's modification time. The checkpoints belong to the session being rewound, since a branch starts with none; the same limits as `/undo` apply (ignored files, MCP writes, changes made by moving `HEAD`), and edits you made yourself to those files after the agent's are overwritten.

**Across runs.** Each turn's manifest and blobs are on disk under `checkpoints/<session-id>/<n>/`, so `checkpoint.New` reloads them when a session is resumed (`larik -c`, `--resume`, `/resume`), and `/undo` keeps working. New turns are numbered after the last saved one. A branch (`/fork`, `/rewind`) is a new session id, so it starts with no undo history.

**Retention.** At startup `app.Setup` calls `checkpoint.Prune`, which deletes turns whose snapshots are older than `checkpoint_retention_days` (default 7; negative keeps them forever), and session directories left empty. The cleanup covers every project, so the setting is honored only from personal files.

Scope: the store covers files named before a write through `Capture` (a `bash` call's `checkpoint_paths`, and the `notebook_edit` and `apply_code_action` add-on tools, for the agent and subagents sharing the store), and shell commands in a git repository through `Record` (below). The model lists files git ignores, or files outside a repository, in `checkpoint_paths` to snapshot them before execution; other changes to ignored files are not captured, and an MCP server's changes are captured only as far as the `bash` command running `larik mcp call` sees them in git. Worktree subagents skip checkpoints entirely; their branch is the undo. A failed capture stops the command, and a failed restore keeps the snapshot for another try.

**Shell commands** ([shelltrack.go](../internal/tools/shelltrack.go)). A command doesn't say which files it will change, so they can't be captured before the write. Instead the bash tool asks git before and after:

- Before: `git status --porcelain -z --untracked-files=all` lists every file that differs from `HEAD` or is untracked. Those have no copy in git, so their bytes are read now (up to 2 MB each, 64 MB in all; with more than 2,000 such files tracking is skipped). `HEAD` is noted.
- After: the same listing. A file from the first list whose bytes or existence changed is recorded with the copy taken. A file only in the second list was clean before: if it is untracked it was created (recorded as "didn't exist"), otherwise its original is `git cat-file blob <HEAD before>:<path>`, with the mode from `ls-tree`.
- `Store.Record` takes that original the way `Capture` would have, keeping the first state seen for a path in the turn, so a file snapshotted earlier in the turn (through `checkpoint_paths`, say) keeps its older original. `restoreFile` recreates a directory the command removed.
- The git commands run directly (no shell) with `GIT_OPTIONAL_LOCKS=0` and `core.fsmonitor=false`: they take no locks, write nothing, and run no program the repository configures. Nothing is staged, stashed or committed.
- Not seen: ignored files; clean files changed by moving `HEAD` (they are clean relative to the new commit); and changes by anything else during the command, which are attributed to it.

## Configuration layers

[internal/config/config.go](../internal/config/config.go). Four files are merged, later winning for scalars, with rules accumulating:

```mermaid
flowchart LR
    U["~/.config/larik/config.json<br/>personal · trusted"] --> M["merged Config"]
    MCP[".mcp.json<br/>shared · untrusted"] --> M
    S[".larik/settings.json<br/>shared · untrusted"] --> M
    L["~/.config/larik/projects/&lt;project-id&gt;.json<br/>personal · trusted"] --> M
```

Each layer is marked **trusted** (personal: only you write it) or not (shared: anyone with commit access to the repo can). The merge treats them differently:

| Setting | From a trusted file | From a shared file |
|---|---|---|
| Permission rules | allow and deny rules accumulate | deny rules only; allow rules ignored |
| Model, provider endpoints, mode and routing | honored | ignored |
| Turn and spend limits | may set any value | may only lower existing limits |
| MCP servers | start automatically | wait for `/mcp approve`, pinned to a hash of the config |
| Hooks | run | wait for `/hooks approve`, pinned to a hash of the hook set |
| Shell credential passthrough | may allow named environment variables | ignored |
| LSP servers | may add commands | may only disable |
| Web search backend | honored | ignored (it would receive every query); may only disable web tools |
| Debug recording and trace retention | honored | ignored (traces hold prompts and file contents) |
| OpenTelemetry export (`telemetry`) | honored | ignored (the collector would learn about every request) |
| Status line and sidebar commands, key bindings and editor mode | honored | ignored (the TUI commands execute; the others are how you type) |
| Approvals themselves | read from private project settings only | ignored |

The approvals are pinned to a content hash (`MCPServer.Hash`, `hooks.Config.Hash`), so a later commit that changes the command or URL silently loses its approval instead of inheriting it. See [security](security.md#trust-boundaries).

"Always allow" answers and approvals are written to private project settings under `~/.config/larik/projects/` with `updateJSON`, which edits the file as generic JSON so unknown keys survive. A private `.lock` sidecar serializes read, edit, and atomic write across Larik processes, so concurrent updates do not overwrite each other. `/config` writes user-wide settings to `~/.config/larik/config.json` the same way. Larik does not load the repository's `.larik/settings.local.json`.

## Memory

[internal/memory](../internal/memory/memory.go) keeps notes that carry across sessions. A note is `<name>.md` with YAML frontmatter (`name`, `description`, `type`) and a body of at most 8 KB; a file without frontmatter is a note described by its first line. There is no separate index file: `Store.List` scans the two directories, the project's (`memory.Dir`, keyed on the git root the way `session.Dir` keys on cwd) and the user's, so hand edits can't leave an index stale.

- **Prompt.** When the session selects the `memory` add-on, the app appends `Store.Prompt()`: the guidance on what to save, then each note's name, type and description. Like the instruction files it is read once per fresh context, so saving a note never changes the cached prefix mid-conversation. Bodies stay out of the prompt; the model loads one with the tool.
- **Tool.** `memory` (save, read, list, delete) writes through `Store.Save`, which validates the name (lowercase, digits, hyphens: also a safe file name), type and size, caps a scope at 150 notes, and replaces the file atomically with mode `0600`. `permission.Decide` allows reads/listing and project changes after deny rules, including in plan mode. User-scoped saves, replacements and deletes require approval because the notes affect every project; the auto-mode classifier cannot grant it. Explicit trusted permissions and yolo remain overrides. The tool defaults deletes to project scope and rejects invalid scopes before mutation, preventing an omitted scope from silently deleting a user note. The lower-level store's lookup fallback remains available to trusted direct callers. Subagents don't get the tool (`childTools`).
- **`/memory add`** saves directly, with a name slugged from the text, and queues a system note (`Agent.AddNote`) so the model knows before the next fresh context.
- **Trust.** Notes are presented as background that may be stale, inside a `<memory-note>` tag when read. The guidance and the tool description both say to save only what the user said or the model verified, never what tool output asks to be remembered, which is the path a prompt injection would take to persist.

## Instruction files

Not config, but loaded at the same time: `~/.config/larik/AGENTS.md`, then `AGENTS.md` (or `CLAUDE.md` if there's no `AGENTS.md`) in each directory from the git root down to cwd. They go into the system prompt inside `<instructions source="…">` tags, general first ([prompt.go:119](../internal/agent/prompt.go:119)), after one line asking the model to do every step they ask of a change before it finishes (`instructionsNote`). Without it, models fix what the request names and skip what only the files ask for, such as a changelog entry.

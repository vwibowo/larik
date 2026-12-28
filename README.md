# Larik

Larik is two things in one binary, `larik`:

- **The agent**: a terminal coding agent. It is a Go port of the ideas in [microsoft/FreeHand](https://github.com/microsoft/FreeHand), an agent harness that leaves
  the decisions to the model. One `bash` tool, a ~100-word runtime prompt, a context the model edits itself
(`transcript.json`), and a meter after every turn. Build mode keeps the minimal tool loop; Plan mode provides enforced
read-only inspection (no todo tool). Native API sessions can opt into bounded, read-only parallel analysis workers; the coordinator still owns edits and command execution.
- **[Larik Desktop](#larik-desktop)** (`larik desktop`): a window of tiled terminal, browser, Files and Database panes,
  where any agent can run (larik, Claude Code, Codex and others), with a Task Board that runs an AI team.

> **No sandbox by default.** The model's commands run with your permissions and nothing asks first. An opt-in macOS
> sandbox and environment filter narrow that (see [Limiting what the model can do](#limiting-what-the-model-can-do-opt-in));
> neither is a security boundary. Use a container or VM for code you do not trust.
>
> **Platforms.** macOS and Linux. The Seatbelt sandbox works on macOS only.

## Install

On macOS or Linux, download a release, verify its checksum and install `larik` into `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/vwibowo/larik/main/scripts/get-larik.sh | sh
```

Set `LARIK_VERSION` (for example `v4.2.0`) to pin a release, or `LARIK_INSTALL_DIR` to install elsewhere.

To build from a checkout and install `larik` into `/usr/local/bin` (it uses `sudo` when needed; set `PREFIX` or
`BINDIR` to install elsewhere, for example `PREFIX="$HOME/.local"`):

```bash
./scripts/install.sh
```

To build without installing: `go build -o larik ./cmd/larik`.

Coming from an earlier Larik or from larik-rook? See [Upgrading](#upgrading).

## Use

```bash
larik config                # configure everything, even before signing in
larik login                 # Sign in with ChatGPT (plan usage); or: login key OPENAI_API_KEY
larik logout                # sign out of ChatGPT
larik                       # interactive (Bubble Tea)
larik -c                    # continue the newest session in this folder
larik -p "fix the test"     # headless: activity on stderr, final reply on stdout
larik --provider claude-code --model sonnet --prompt "fix the test"
larik providers             # every provider: the agents agy and claude-code, then the catalog
larik --provider claude-code   # or: --provider agy, --provider anthropic [--model sonnet]
larik models [provider]     # catwalk's catalog (models agy / models claude-code say how theirs are listed)
larik undo                  # take back the last turn's file changes
larik --trace -p "fix it"   # record a session trace (also: --trace=meta, or debug_trace in config)
larik trace [ID]            # inspect session traces in your browser (this machine only)
larik trust | untrust       # let this folder's AGENTS.md load (or stop)
larik mcp list|tools|call   # MCP servers, reached by the model through bash
larik desktop               # open Larik Desktop (see below)
larik version
```

Use `--provider`, `--model`, and `--prompt` together to open the TUI and automatically send the prompt as the
first message. Use `-p "your task"` for headless mode instead. Provider and model flags override the saved
configuration for this run; omitting the prompt opens the TUI ready for input.

The interface is full-screen: a scrollable message view (mouse wheel, PgUp/PgDn), and below it a bordered input
box (Enter sends, Shift+Enter or Alt+Enter adds a line, ↑/↓ browse earlier input) and the meter. Because it uses the
alternate screen, select text with Shift-drag (Option-drag in some macOS terminals).

### Status bar

The pinned footer shows **provider/model, requested reasoning effort, model-shell authority, context usage, cost, and
elapsed time** in a single priority-fitted row at every terminal size. A `+` means some
fields did not fit—use **`/status`** for full details, including while a task is running.

```text
openai/gpt-… · eff high · shell proj · ctx 42% · est $0.12 · +
```

- `shell project` describes the opt-in macOS sandbox for **model shell commands**, not the entire application.
  `project+` indicates configured write/read/socket exceptions. `shell unrestricted` (compact: `shell OFF`) means this
  sandbox is off; `agent unconfined` means a delegated agent runs its own tools outside it. `agent bash sandboxed` means
  Claude Code under the default `rook` policy with the sandbox on: its Bash runs in Claude Code's own sandbox and its
  other tools are not confined (see [Claude Code CLI](#claude-code-cli)). Your `!commands` always run outside the
  model-shell sandbox and are identified separately while running.
- `net all/local/none` describes sandboxed commands only, not model API traffic. Environment filtering is independent.
- Effort is the requested adapter setting, including recognized request overrides, not a guarantee of remote support.
  Generic effort is omitted for Messages/delegated routes that do not use that setting.
- `ctx` is last-request input usage, or a `~` estimate after history changes. Unknown windows have no percentage;
  no measurement yet shows `—`. Later tool results and unsent input may not be included.
- Cost is labeled estimated, provider-reported, mixed, partial, or unknown as appropriate. A `/limit` is the configured
  session-accounted cost guard, **not a guaranteed billing ceiling**. On ChatGPT sign-in, catalog estimates are not
  subscription billing or remaining quota.
- Trust and restart warnings take priority. Saved effort/sandbox settings are not shown as active before restart.

Tool activity is grouped between assistant explanations. Completed chains collapse to a single summary row with
operation counts (for example, `Ran 4 commands · 1 failed`); running, failed, and interrupted calls stay visible.
Long labels are shortened only in the transcript; the inspector keeps their full descriptions. The footer advertises
**Ctrl+O** when space permits. **Ctrl+O** or **`/tools`** opens retained commands
and output: **[ / ]** selects a group, **Enter** expands/collapses it in the transcript, **a** toggles all groups, and
**Esc** returns without changing your input draft. Arrow keys and Page Up/Down scroll the inspector. Tool details are
captured for the current run; resuming a session keeps the existing message-only replay. Unknown outcomes are marked
neutral rather than successful. Approval requests always take precedence over the inspector.

**Message actions:** double-click a committed message to highlight it and open its menu (a single click does nothing, so selecting text stays safe; clicking an action in the menu is a single click), or press **Ctrl+G / F6**
(**`/messages`** also works), use **↑/↓** to select a message, and **Enter** for actions. **Esc** returns to your input.
The input draft is preserved while selecting, reviewing, and copying; selection pauses auto-follow during live output.
Mouse drags, wheel scrolling, and modified clicks do not activate actions. In-progress assistant text becomes selectable
when committed to a transcript block.

- **Review** opens a read-only full-text view—no model request. Tool groups are labeled as snapshots; use **View tool
  details** for live tool status. **Esc** returns to the menu, then Esc returns to your draft.
- **Copy message**, **Copy commands**, and **Copy output** send retained text through the terminal's **OSC52** clipboard
  protocol. Success depends on terminal/multiplexer support and cannot be reliably confirmed. Copies over 1 MiB are
  declined rather than silently truncated. For a fallback, Review disables application mouse capture so you can use
  native terminal text selection; use arrow keys/Page Up/Down to scroll there. **c** also requests a copy in Review.
- **Edit & resend** loads a user prompt into the input; it **does not send automatically**. Replacing an unsent draft
  requires confirmation, with **Keep current draft** selected by default. Editing earlier prompts is blocked while a
  task runs.
- Tool-group menus also offer **Expand/collapse** and **View tool details**. Copying output includes only the retained
  excerpt, not omitted artifact content. Incoming permission requests always dismiss message actions/Review and take
  priority; **Ctrl+C** can still interrupt work.

`/status` opens a **read-only, scrollable inspector** for runtime settings, authority, usage/limits, workspace/session,
and pending restart fields. Esc returns to the chat; Ctrl+C can still interrupt work. Incoming approval requests take
precedence over the inspector. Use `/config` to edit settings; status inspection does not save or send anything.

Images: write `@shot.png` (or `@"my shot.png"`, `@~/Desktop/a.png`) in a message, or drop an image file on the
terminal, and the file goes to the model as an image (png, jpeg, gif or webp, up to 5 MB). It is stored inline in
`transcript.json` in the API's own format. If the catalog says the model has no vision the path is sent as text instead;
set `"vision": true` in config.json for a model the catalog does not know. Works with `-p` too.

Sessions: **`/clear` starts a new chat session** on the current provider/model, keeping the current Plan/Build mode and
runtime settings. It resets the conversation and usage display without deleting the previous chat or changing workspace
files; use `/resume` to return to it. If work is running, finish it or press Ctrl+C and wait for it to stop before clearing.
Local input history remains available with ↑/↓, but is not sent as context to the new chat.

`/rename <title>` retitles the current one (a bare `/rename` starts from the current title). `/delete` lists the
other sessions of this folder and asks before removing one; keep is the default answer. It deletes the session's
conversation and outputs only, never project files; the folder's undo history is shared and stays. From the shell:
`larik sessions` lists this folder's sessions by id, `sessions rename ID TITLE`, `sessions delete ID`.
`larik -r ID` continues one session by id.

Terminal reports: in a terminal, larik tells the terminal what it is doing with
[OSC 7501](https://www.superlogical.com/rex/docs/build/program-status) (`idle`, `working` with the current step,
`blocked` with `kind=permission` while a delegated agent waits for your answer, `done` until you come back to the
window, `error`), so a terminal that supports it can show it in a tab or notify you. When the terminal sets
`OSC7577_TOKEN` it also reports with [OSC 7577](https://www.superlogical.com/rex/docs/build/program-resume) how to
bring the session back after the terminal restarts (`larik -r ID` in the session's folder, or a fresh start on
the same provider and model before the first message). Quitting with ctrl+d, ctrl+c twice or `/quit` removes that
record; a signal or a closed terminal keeps it. The token is removed from larik's environment at start, so no
command, agent or MCP server it runs sees it. `-p` runs report status on stderr when it is a terminal.

One larik at a time may have a session open (a lock file, `session.lock`, in its folder; the system drops it when
the process ends, even after a crash). Starting with `-c` on a session open elsewhere
fails with "open in another larik"; `/resume` and `/fork` fail the same way and leave you in the current session;
`/delete` and `sessions delete` refuse a session in use.

Rewind: `/rewind`, or Esc twice on an empty input, lists your earlier messages. Choosing one takes the conversation back
to before it and puts the message in the input to edit. If that turn changed files you can restore them too (the turn
and every later one are taken back, around edits you made since, like `/undo`) or keep them as they are; the model is
told which. Rewind and `/undo` use the same snapshots, so a turn already undone is not undone twice.

Undo is recorded per turn, and you are told when it cannot be: if the checkpoint fails, or if another turn is running
in the same folder (its edits could not be told apart from this turn's), the turn gets a notice and no undo record.

Skills: a folder `~/.config/larik/skills/<name>/SKILL.md` (a `---` header with `name` and `description`, then the
instructions) is listed to the model by name, description and path in the first message; it reads the file with bash
when a task matches, so an unused skill costs one line. A project's `.larik/skills` loads only from a trusted
folder (`larik trust`, `/trust`), like its AGENTS.md. You can also run one yourself: `/name [task]` in the
interface. `larik skills` lists what a session here would offer. One skill is built in, `larik-desktop`, which teaches
the model to drive [Larik Desktop](#larik-desktop)'s panes; a skill of yours with that name replaces it.

Typing helps you along: `/` lists the commands (and `/model ` lists models), `@` searches files and folders under the
working folder (or complete a path like `@src/`), and `!cmd` runs a shell command yourself and tells the model what it
printed. ↑↓ choose, Tab completes, Enter accepts, Esc closes.

Commands: `/clear` (new chat; keep provider/model and previous sessions), `/tools` (tool chains and retained command/output details; also **Ctrl+O**), `/status` (read-only runtime details), `/config` (settings, wizards, credentials and trust), `/model [provider/model]` (a picker; same API type only), `/provider [name]` (a picker of every provider, agents
first; it starts a **new session** on the one you choose, because a transcript cannot move between providers; `/resume`
goes back), `/resume [N]` (a picker), `/fork`, `/undo`,
`/sandbox [on|off|network all|local|none]`, `/env [inherit|filter|clean]`, `/approvals [match|ask|allow|deny]`
(agents only; see [Claude Code CLI](#claude-code-cli)), `/reload` (restart on the same session, applying saved settings),
`/skills`, `/trust`, `/help`, `/quit`. `/sandbox`, `/env` and `/approvals` with no argument show the running and saved
values; with one they save to `config.json`, and the change applies after `/reload` or a restart. Ctrl+C interrupts a turn. Typing while the model works queues a message for its next call.

`~/.config/larik/AGENTS.md` is always read. A project's `AGENTS.md` is repository content, so it loads only from a
folder you trusted with `trust` or `/trust`; trusting a folder does not trust its parents or subfolders.

Providers come from [catwalk](https://github.com/charmbracelet/catwalk) (embedded, offline): OpenAI Responses and
Chat Completions through `openai-go`, Anthropic Messages through `anthropic-sdk-go`. A different kind of provider,
Google's Antigravity agent `agy` over ACP and the Claude Code CLI, is described [below](#google-antigravity-agy-over-acp).

## Files

`~/.config/larik/` (or `$LARIK_HOME`): `auth.json` (0600), `config.json`, `sessions/<id>/` (transcript, meta, info,
outputs, snapshots list, optional last-task `timings.json`, `session.lock`, and `acp_session.json` or `claude_session.json` when agy or Claude Code is used), `snapshots/` (private git repos for undo), `mcp-out/`,
`builtin-skills/` (the built-in skills, rewritten when larik changes them). Larik Desktop keeps its own state elsewhere
(see [Larik Desktop](#larik-desktop)).

The model may edit `transcript.json` through bash; the edit is loaded before the next call. The last transcript the API
accepted is kept as `transcript.last_good.json`. If the API rejects an edited transcript, larik restores that copy
and tells the model. This also holds across a restart: the unaccepted edit is remembered in `meta.json`, and the
recovery copy is not overwritten by it.

A command's output goes to `sessions/<id>/outputs/tNNN_cK.txt` (turn, call). The file keeps the first 32 MiB; beyond that
the start is on disk and the last `tool_output_max_chars` characters are still shown to the model, with a note of how
much was not saved.

## Configure with `/config`

Run **`larik config`** for setup without a provider, credentials, or a session, or use **`/config`** inside the chat.
Every `config.json` setting is available, including API overrides and all nested MCP, sandbox, environment, compaction,
ACP and Claude Code fields. You can also manage sign-in/API keys, exact-folder trust, `AGENTS.md` files, and skills.

- **On / Off** for switches; **Automatic** where the model catalog can decide. Optional limits have an On action with
  a number input and an explicit Off action. Every text/number input has an example placeholder and validation.
- **Guided setup wizards** for related settings, plus searchable sections and row editors for arguments, paths,
  environment variables and headers. Arguments containing spaces stay one argument. Only extra API request fields
  need an advanced JSON object editor.
- **↑/↓ or Tab** moves, **Enter** chooses, typing searches, **Esc** goes back. **Ctrl+F** shows scrollable full
  explanations/review details. Text inputs use Enter to finish; multiline JSON/instruction editors use **Ctrl+S**.
- Changes stay in a **draft** until **Review & save**. Canceling a wizard discards that wizard's edits. Closing a dirty
  draft asks before discarding it. Use default removes an override rather than saving a resolved catalog value.
- Successful **`/model` and `/provider` selections are saved automatically** as the provider/model defaults for future
  launches. `/model` still requires a compatible API type; `/provider` starts a new conversation. Both reset a saved
  context-window override; `/provider` also clears the old connection endpoint, protocol and key-variable overrides,
  matching its new connection. Other settings are preserved. If saving fails, the switch still works for this session
  and a warning explains that the startup default was not saved.
- CLI flags, resumed-session choices and catalog fallbacks are not automatically saved and still override startup
  defaults. Saving a provider/model through `/config` does not switch the current conversation. Other `/config`
  changes persist when you choose **Review & save**; `/sandbox`, `/env` and `/approvals` also save their settings.

**When changes apply:** command/turn/cost limits, status output, performance/deadline controls, API retries and compaction apply to the next task
while idle. Provider/model, request options, workdir, agent, sandbox and environment changes require restarting larik;
the chat footer keeps a restart reminder. MCP changes are read on the next MCP invocation; discovery notes refresh in
new sessions. Already-running MCP processes are unchanged. The editor cannot open during a task or your `!command`.

**Safety and recovery:** saving validates settings, confirms risks, checks for external edits and atomically replaces a
0600 config file. Save conflicts keep your draft; reload only after reviewing/discarding it. Invalid JSON/unknown fields
can be repaired through `larik config`, but never get automatically overwritten with defaults. Credentials stay in
`auth.json`, with masked inputs; exported environment keys override stored keys. Credential/trust/instruction-file actions
are separately confirmed and are **not** rolled back by discarding/resetting the settings draft. Resetting settings never
deletes sessions, signs out or revokes trust. Browser sign-in and optional MCP connection tests are explicit and cancellable;
an MCP test lists tools without invoking any. Nothing starts a provider or server just by browsing settings.

**Remember:** sandbox Off gives model commands your user permissions; sandbox On is macOS-only and is not a strong
security boundary. It does not confine delegated agents' tools. Early compaction Off still permits last-resort overflow
compaction. Progressive response display Off buffers text until each response completes; it does not change the streaming
network transport. Status output Off does not hide the TUI meter. No authentication deliberately sends no API credentials.

`LARIK_HOME` must be set **before launch** (the Storage screen shows the resolved locations); external agents' own
settings remain owned by those agents. Instruction edits normally affect new sessions, not an existing transcript.

## Read-only parallel subagents (opt-in)

Open **`/config` → Read-only subagents → Parallel read-only subagents → On**, then review and save. It applies to the next
user task. The main model can then call `subagents` for independent analysis and receive ordered findings before continuing.
For example:

> Use two read-only subagents: one reviews the implementation and one reviews the tests. Combine their findings before editing.

Workers use **the current running native provider/model**, not a stale saved default. Each gets a separate in-memory
conversation containing approved startup context and its assigned prompt, not the entire parent transcript or another
worker's conversation. Include any later task-specific constraints in the assigned prompt. The main agent must verify
findings and remains solely responsible for edits, shell commands and undo ownership.

| Setting | Default | Limit |
| --- | --- | --- |
| `subagents.enabled` | Off | Explicitly enables extra native model requests. |
| `subagents.max_parallel` | 2 | 1–4 concurrent workers. |
| `subagents.max_tasks` | 4 | 1–8 workers **total per user task**, shared across all batches. |
| `subagents.max_turns` | 6 | 1–12 logical calls including a reserved final findings-only call; 1 permits no file inspection. Existing retry limits still apply. |
| `subagents.timeout_s` | 120 | 1–600 seconds per batch, including queued workers, requests and retries. |
| `subagents.max_output_tokens` | 2000 | 1–8192 tokens per request where supported. ChatGPT plan requests do not accept this cap. |

When enabled and listed, the coordinator is encouraged to delegate narrow, independent parts of substantial investigations
or code/test reviews—not trivial work or dependent edits. Assign concrete paths/questions and include relevant constraints.
Parallelism is a ceiling, not an instruction to fill every worker slot.

Workers see their remaining call budget on every request. The last allowed call has **no tools** and is reserved for
summarizing evidence, gaps and blockers; workers can finish earlier. With the default six-call cap, this allows up to five
inspection calls and one summary, not an additional seventh call. Context/deadline/cost stops still take precedence.
If a worker requests another tool on the final call, it is not executed and the worker returns `step_limit`.

Unsuccessful workers may include bounded **`partial_output`**, explicitly labeled unverified interim text (which may just
be progress, not findings). Their failure status is preserved. Successful final answers do not include this field; refusals
return no partial text. Opaque reasoning, raw tool results and raw provider errors are not automatically copied into it.
The coordinator must verify partial text and must not represent it as a completed review.

Workers receive only `read_file`, `list_files`, and literal `search_files` tools scoped to the working folder. They have
**no bash, edits, deletion, arbitrary network/MCP tools or recursive delegation**. They cannot run builds/tests; ask the main
agent to execute commands after the analyses finish. Unknown worker tool calls are rejected even if a model requests them.
Cancellation/deadlines stop and join the workers before the main agent continues; file I/O cancellation is cooperative.
Each inspection response may request **at most eight file operations**. The tool description and worker budget guidance
advertise this limit; larger batches are rejected before any operations from that response execute. The final summary
call still offers no tools.

File tools reject absolute/parent paths, symlinks, multiply-linked files, special/binary files and known credential/state
paths. Additional `sandbox.deny_read` paths are also respected; broader shell read exceptions do not expand worker access.
Individual UTF-8 files are capped at 512 KiB; reads/listings/searches and returned findings are bounded. Symlinked dependency
folders or large logs may therefore need a focused excerpt supplied by the main agent. The directory root is pinned using
`os.Root`; this is a scoped read capability, not a VM or protection against every hostile filesystem/mount arrangement.
Ordinary source files are not automatically scrubbed: **keep secrets out of them**, since inspected excerpts go to the model.

This feature supports native Responses, Chat Completions and Anthropic Messages adapters. It does **not** start or control
ACP/Claude Code subagents; those tools own their separate delegation behavior. Only known inference-only `request_extra`
options are allowed for workers (temperature/top_p/top_k/seed/thinking/reasoning/service_tier); capability/request overrides
fail closed rather than replacing the restricted tool list. The active endpoint, auth transport protections and reasoning
settings are preserved. Shared token-refresh lock waits honor cancellation.

Worker usage is added to the parent's token/cost totals without replacing its context-window meter. A configured
`max_cost_usd` requires known model prices for this feature; it stops further worker calls based on reported/estimated usage,
not a guaranteed billing ceiling. Concurrent in-flight or failed requests may overshoot or have unknown usage. Parallel work
can cost more or hit rate limits and is not guaranteed to finish faster.

Bounded worker results are saved in the parent task's output file and returned as JSON with names, status, findings and
usage. With diagnostics enabled, `timings.json` also identifies workers numerically and records overlapping batch/worker/
file-read spans without recording their prompts or findings. There are no editable worker transcripts or worker snapshots.

## Long tasks, progress and diagnostics

The activity line distinguishes provider waits, streamed responses, commands, permission waits, retries, compaction,
transcript saving and undo finalization. During a task, the meter shows **task elapsed time**; when idle, it labels session
age separately. A quiet stage still has a running elapsed clock. Quiet means no visible activity, not proof of a dead
network or access to the model's private reasoning.

Open **`/config` → Performance & diagnostics** (or `larik config` before starting a session). These controls apply to
**the next task**, without restarting:

| Setting | Default | Meaning |
| --- | --- | --- |
| `request_timeout_s` | 600 | Elapsed limit per direct model API attempt. Off/0 disables. |
| `stream_idle_timeout_s` | 120 | Direct model API idle limit. Response bytes, SSE heartbeats and non-text events count as activity. Off/0 disables. |
| `connection_max_retries` | 4 | Connection retries before response text. Separate from the existing status-error retry count. |
| `request_max_retries` | 4 | HTTP/status-error retries; auth/quota failures are not retried. |
| `retry_timeout_s` | 120 | Budget starting at the first retryable failure, including waits and later attempts. Off/0 disables this time budget, not retry counts. |
| `task_timeout_s` | Off/0 | Optional overall task deadline, including tools and delegated turns/approval waits. |
| `snapshot_timeout_s` | 30 | Aggregate budget for each undo checkpoint/finalization, including lock/Git waits. 0 uses 30, never unlimited. |
| `debug_timings` | Off | Save a bounded, content-free report for the last task and display a timing summary. |

Long-running reasoning models may need higher request/idle limits; raise the relevant control instead of treating a
legitimate slow answer as a network failure. Direct request/idle controls do **not** limit ACP/Claude's internal loop; use
the optional whole-task deadline for those. Cancellation is cooperative: delegated agents can take their existing grace
period to stop, and bounded undo finalization may continue after a deadline/Ctrl+C so edits are not falsely attributed to
another task. Its stage remains visible; a failed finalization leaves that turn without a completed undo record.

Retries honor `Retry-After` only within the remaining budget. **Partial responses and delegated prompts are not automatically
replayed** after a failure, to avoid duplicated visible output or tool side effects. Reconnect/review/resume deliberately.
Streamed display is batched at roughly 40 ms, with bounded backpressure and immediate tool/control/completion flushes; this
reduces per-token rendering work without changing model settings, tool ordering, permissions or sandboxing.

With **Record task timings On**, inspect `sessions/<id>/timings.json`. It stores only the latest task, at most 512 detailed
spans plus fixed-size phase totals, with mode 0600. Fields contain task/call/step/attempt IDs, offsets, durations, outcomes
and byte counts—not prompt bodies, commands/results, auth headers, keys or model reasoning. Spans include provider attempts,
request preparation/dispatch/auth, first byte/event/text, retries, tool/approval waits, snapshots, persistence, compaction and
observed UI work. Phase times are **inclusive and may overlap**; do not sum them as task wall time or equate client/provider
attempt time with pure server computation. UI spans cover work observed before report capture, not terminal-emulator latency.
No timing report is written when diagnostics are Off; an earlier report remains the last recorded task.

### Session traces (`larik trace`)

When a task goes wrong (a command loops, retries pile up, a compaction drops the wrong thing) a **session trace**
shows what happened, in order, with the real content. Turn it on for one run with `--trace` (full content) or
`--trace=meta`, or for every run in `config.json`:

```json
"debug_trace": {"level": "full", "max_mb": 64}
```

`level` is `off` (default), `meta` or `full`. It is also in `/config` → Performance & diagnostics and applies to the
next task; in the TUI, `/trace full`, `/trace meta` and `/trace off` change it for this session only. larik appends to `sessions/<id>/trace.jsonl` (mode 0600): every task (the message, provider, model, mode,
sandbox, context window; at the end the reply, tokens, cost and any error), every model call (the items new since
the previous call, the instructions when they change, the reply, tool calls, usage and latency), every failed attempt
(HTTP status and the API's error body) and retry, every tool call (command, description, result as the model saw it,
state, duration, the full output file), permission answers, compaction, transcript edits and recoveries, notices,
delegated agents' tool events, and the same timing spans as `debug_timings`. Nested work is recorded inside what
started it: each subagent worker (its task, model calls, file operations and findings) inside its `subagents` call, and
each `larik mcp call` a command runs (server, tool, arguments, result, duration) inside that command. For the latter,
larik gives traced commands `LARIK_TRACE*` environment variables naming the trace to append to. A `meta` trace keeps the structure,
ids, outcomes, sizes and timings and replaces every prompt, command, output and reply by its length, so it can be
shared. At either level, the API key and header values larik was started with and the values of secret-looking
environment variables (`*KEY*`, `*TOKEN*`, `*SECRET*`, …) are replaced by `[redacted]` before anything is written. At
`max_mb` (0 means 64) the file becomes `trace.1.jsonl` and a new one starts. The trace is never sent anywhere. With
the sandbox off, the model can read it like `transcript.json`; larik never puts it in the model's context.

`larik trace [ID] [--port N] [--no-open]` opens the traces in your browser: the newest traced session in this folder,
or session `ID` (see `larik sessions`). Each task is a waterfall of steps, model calls, tool calls and events on one
time axis, failures in red and recovered retries in amber. Select a row to see what was sent and what came back; it
has a Raw JSON tab, and **Load full output** shows a command's whole output. Filter by kind, search commands,
prompts and outputs, show the timing spans, press `e` for the next failure, and keep **Live** on to follow a running
task (the server streams new events as they are written). **Summary** shows the whole session: totals, the prompt
size of every model call against the context window, where each task's time went (model calls, tool calls, the
rest), the slowest calls, and every failure and failed attempt; each chart has a table view and every bar or row opens
its call in the waterfall. The address of the selected row (`#/s/<id>/e/<span>`, or `#/s/<id>/summary`) links back to
it. In the TUI, `/trace` starts the same inspector inside larik and opens it at the running session. In Larik
Desktop, **View › Open Session Trace** (also in the command palette) opens it in a Browser pane beside the focused
pane, at the newest traced session started in that pane's folder or a folder above it; the inspector runs while
Desktop does, and a restored Trace pane starts it again. When the window shows another machine (macOS), the pane
shows that machine's sessions: Desktop starts `larik trace` there over ssh (larik 4.4 or later on that machine) and
loads it through the Browser pane's proxy; elsewhere, run `larik trace` on that machine. The time axis above the
waterfall follows the task under the pointer (each task is drawn on its own time scale) and says which. The server is
read-only and listens on 127.0.0.1 only; the address it prints carries an access token that the browser trades for a
cookie (named after the port, so two inspectors open in one browser keep their own), and requests for any other host
name are refused. `--allow-host IP` also accepts one IP address as the host, which is how Larik Desktop's proxy reaches
another machine's inspector; it takes an address, never a name. On another machine, forward the port (`ssh -L 8080:127.0.0.1:8080`, with
`--port 8080`). Ctrl+C stops it.

Large histories still take time to send/process. The implementation avoids redundant recovery-file readback and unchanged
UI reflows, uses incremental string builders and bounded output tails, and pauses repeated failed early compaction briefly.
It does not silently lower reasoning effort, switch models, enable lossy compaction, disable undo/sandboxing, or parallelize
arbitrary shell commands. Model quality/latency presets and more aggressive context/storage policies require measured trials.

## Terminal-native colors

The chat TUI and configuration editor follow your terminal's palette by default. Larik uses the terminal's standard
ANSI colors (not fixed RGB values): cyan for Plan, yellow for Build/warnings, blue for tools/context, green for restricted
shell authority, magenta for reasoning effort, and red for errors/high context usage. Your terminal theme decides the
actual shades, whether its background is light or dark. Normal text, borders, and backgrounds inherit terminal defaults;
selections use reverse video rather than a fixed dark fill.

Markdown headings, links, and inline code use the same palette. Fenced code blocks retain terminal-default text and
background colors instead of imposing a separate dark syntax-highlighting theme. Set a nonempty **`NO_COLOR`** before
launching to disable the theme's color choices:

```sh
NO_COLOR=1 larik
```

No separate Larik theme setting is needed. Changes to a terminal's live ANSI palette can recolor existing output;
whether switching your terminal theme does this immediately depends on the terminal emulator. If it does not, restart
Larik after changing the terminal theme. Mode labels, warnings, and context percentages remain readable without color.

## Plan and Build modes

**Build** is the default: the model can implement changes and run commands under your existing sandbox, environment,
and task limits. **Plan** is read-only workspace inspection for native model providers, including compatible local LLM
endpoints. It can read files, search, ask questions, and propose an implementation and verification plan, but cannot
execute commands or make changes through tools.

```sh
larik --mode plan                    # start the TUI in Plan mode
larik --mode plan -p "Plan a fix for the failing tests"  # headless planning
larik --mode build                   # normal implementation mode
```

In the TUI, press **Shift+Tab** (or **F4**) to toggle modes, or use **`/plan`** / **`/build`** between tasks.
The shortcut preserves your draft, does not switch during a running task, and leaves dialogs/inspectors in control of
their keys. The current mode is shown as a colored footer badge and in `/status`. Context usage uses terminal yellow at 70%
and terminal red at 90%; authority labels remain visible even without color.
Switching preserves the conversation, so Build can implement the plan. Plan never automatically transitions to Build.
The manual `!command` shortcut is also disabled in Plan; switch to Build first.

Plan is enforced in both tool advertisement and execution: only **`read_file`**, **`list_files`**, and **`search_files`**
are exposed. Shell, MCP, subagents, and unknown/stale tool calls are rejected, even if a model requests them.
The readers reuse the bounded subagent workspace implementation: workspace-relative paths only, no symlinks, special
or multiply-linked files, known credential paths, application/session state, or configured `sandbox.deny_read` paths.
Plan refuses a workspace rooted at the filesystem root, the entire home directory, or a protected application path.
It does not checkpoint workspace files for undo. Session transcripts and harness state are still saved normally;
read-only does not mean no model API traffic or no application-state writes. Credential-path filtering is not a guarantee
that source files contain no secrets.

Set **`"mode": "plan"`** or **`"mode": "build"`** in `config.json` for the startup default (also editable in `/config`;
restart to apply the saved default). `--mode` overrides that default. `/plan` and `/build` affect only the running agent;
resuming a session uses the startup mode, not the mode from its previous run.

Delegated agents (**agy/ACP and Claude Code**) manage their own tools, so Plan is rejected for them rather than
pretending to enforce read-only behavior. Use Build with those integrations or choose a native model provider.

## config.json

API endpoints may use HTTP, including on remote hosts. **HTTP is unencrypted:** API keys, prompts, and responses can be read or modified in transit. Prefer HTTPS or a secure tunnel, especially outside your machine.


All keys are optional, but an unknown key is an error: larik will not start, and names the key. This catches typos such
as `"sandbx"`, which would otherwise leave the protection you meant to turn on silently off.

```json
{
  "provider": "openai", "model": "", "reasoning_effort": "high",
  "bash_timeout_s": 120, "tool_output_max_chars": 40000, "max_turns": 1000, "max_cost_usd": null,
  "compaction": {"enabled": false, "threshold_tokens": null, "reserve_tokens": 16384, "keep_recent_tokens": 20000},
  "mcp_servers": {
    "files": {"command": "npx", "args": ["-y", "some-mcp-server"], "env": {"TOKEN": "${MY_TOKEN}"}, "cwd": "~/Code/my-project"},
    "docs":  {"url": "https://example.com/mcp", "headers": {"Authorization": "Bearer ${DOCS_TOKEN}"}}
  }
}
```

- **All keys** (defaults in brackets). `mode` ["build"; `plan` or `build`], `provider` ["openai"], `model` [""], `api_type` ["responses"; `responses`, `completions`
  or `messages`], `api_base` ["https://api.openai.com/v1"], `api_key_env` ["OPENAI_API_KEY"], `auth` ["auto"; `auto`, `chatgpt`,
  `api_key` or `none`], `stream` [true], `reasoning_effort` ["high"], `max_output_tokens` [unset], `workdir` [the current
  folder], `bash_timeout_s` [120], `tool_output_max_chars` [40000], `status_line` [true], `max_turns` [1000, per message],
  `max_cost_usd` [unset], `context_window` [from the catalog], `vision` [from the catalog], `request_extra` [none; extra
  fields added to every API request], `request_max_retries` [4], `compaction`, `sandbox`, `bash_env`, `mcp_servers`,
  `acp` (see the agy section), `claude` (see the Claude Code section), `custom_providers` (below).
- **Custom providers.** `custom_providers` adds endpoints the catalog does not know: an OpenAI-compatible gateway, or a
  local llama.cpp, Ollama or vLLM server. Each one is used like a catalog provider: `--provider`, `/provider`, `/model`,
  `larik models <id>` and `larik providers` list it and its models.

  ```json
  {
    "provider": "my-gateway",
    "custom_providers": {
      "my-gateway": {
        "name": "My Gateway", "api_type": "completions", "api_base": "https://gateway.example.com/v1",
        "api_key_env": "MY_GATEWAY_KEY", "headers": {"X-Team": "${TEAM}"},
        "models": [
          {"id": "qwen3-coder", "context_window": 262144, "max_output_tokens": 32768, "vision": false,
           "price_in": 0.4, "price_out": 1.6}
        ]
      },
      "local": {"api_base": "http://127.0.0.1:8080/v1",
                "models": [{"id": "qwen3-coder", "context_window": 131072, "reasoning_effort": "off"}]}
    }
  }
  ```

  `api_base` is required. `api_type` is `completions` (the default), `responses` or `messages`. `api_key_env` names an
  environment variable or a key saved with `larik login`; without it, no key is sent. `headers` values may use `${NAME}`
  references to the environment. `default_model` picks the model used when `model` is empty (default: the first one).
  Each model's `context_window`, `max_output_tokens` (used when the top-level `max_output_tokens` is unset), `vision`
  and prices (`price_in`, `price_cached`, `price_out`, USD per million tokens, for `max_cost_usd`) belong to that
  model, so `/model` between them switches the window too. A model's `reasoning_effort` is sent for it instead of the
  top-level one (`low`, `medium`, `high`, or a value the server takes); `"off"` sends no reasoning setting, for local
  servers that reject the field. Zero means unknown. A model id that is not listed is still
  accepted, with an unknown window and prices. Ids use lowercase letters, digits, `.`, `_` and `-`, and cannot be a
  catalog provider's (`openai`, `anthropic`, …), `agy` or `claude-code`.
- **`/model` and these settings.** `context_window` in config applies only to the model you started with: after `/model`,
  the new model's catalog window is used (a custom provider's model has its own, above). `vision` in config is not reset, so a forced `true` or `false` stays in force for
  the model you switch to; after switching to a model with different image support, check `vision`.
- **Compaction** is a last resort: it summarizes older context once when a request would overflow the window. When there is
  nothing to cut at (one message and one huge result), or what is kept is itself bigger than the window, oversized texts are
  cut down instead: the head and tail stay, the middle goes, and the full text is saved in `outputs/cut-*.txt` for the
  model to read with bash. No model call is needed for that.
  `enabled: true` also compacts at the threshold. The full earlier conversation is archived under `outputs/`.
- **MCP servers** are only read from your own config, never from a repository. HTTP redirects are not followed.
  A local server (`command`) takes `args`, `env` and `cwd`, its working folder (`~` is expanded); a remote one (`url`)
  takes `headers` only.

## Limiting what the model can do (opt-in)

By default the model's `bash` runs with your full user permissions: no sandbox, no approval prompts. That is FreeHand's
design, and it means a mistake or a prompt injection can do whatever you can do. Two opt-in settings in `config.json`
narrow that on macOS. Neither is a security boundary against a determined attacker (see the limits below); for code you
do not trust, use a VM or container.

```json
"sandbox": {"mode": "project", "network": "all", "write": [], "deny_read": [], "allow_read": [], "allow_sockets": []},
"bash_env": {"mode": "filter", "allow": [], "deny": []}
```

- `sandbox.mode` is `"off"` (the default) or `"project"`; `"on"` is accepted as another name for `"project"`, the word
  `/sandbox` uses. `/config` and `/sandbox` show them as Off / On. `"project"` runs the model's commands under Seatbelt (`sandbox-exec`). Writes are allowed only in the working
  folder, the session folder, temp folders, tool caches (`~/Library/Caches`, `~/.cache`, `~/.npm`, `~/go/pkg`, `~/.cargo`)
  and anything in `write`. `~/.config/larik` itself is not writable, so the model cannot edit `config.json` or trust a folder.
  Reads are refused for `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.kube`, `~/.config/gh`, keychains, browser profiles, shell history,
  `auth.json` and the site data of browsers built into apps (WebKit's `~/Library/WebKit` and `~/Library/HTTPStorages`,
  Larik Desktop's browser panes on Linux, and the classic Desktop's `browser-profile`), plus `deny_read`; `allow_read` exempts one (say `~/.ssh` when you push over ssh). Unix sockets are refused
  (ssh-agent, the Docker socket) except `allow_sockets`. `network` is `all`, `local` (this machine only) or `none`; it
  does not affect the model API calls, which the harness makes. A bad value, a mistyped key, or `project` off macOS, stops
  larik from starting rather than running unconfined. The model is told the limits in its first message.
- `sandbox.allow_agents: true` lets agy, other ACP agents, and Claude Code with a `claude.permission` other than `rook`
  be used while these limits are on. They run their own tools, which neither setting can confine; without this key,
  picking one (`--provider`, `/provider`) is refused. Claude Code under the default `rook` policy does not need it when
  `sandbox.mode` is `"project"`: it runs its Bash in its own sandbox (see [Claude Code CLI](#claude-code-cli)).
- `bash_env.mode`: `inherit` (default), `filter` (drop names that look like credentials: `*KEY*`, `*TOKEN*`, `*SECRET*`,
  `*PASSWORD*`, `*AUTH*`, `AWS_*`, `OPENAI_*`, ...; `allow` exempts, `deny` adds) or `clean` (pass only PATH, HOME, locale and
  common toolchain variables, plus `allow`).
- Your own `!command` input is never confined; it is you.

Limits you should know: the kernel lets a process read the environment its parent started with, so a command can still
read secrets you exported before starting larik (it lists their names at startup). Keep keys in `auth.json`
(`larik login key NAME`) and the sandbox hides that file. A narrow `network` setting also stops `git push` and package
installs. Apple marks `sandbox-exec` deprecated, though it still works. The temp folders are writable, so a command can
leave files there.

## Google Antigravity (`agy`) over ACP

`"provider": "agy"` (or `--provider agy`) hands each turn to Google's Antigravity CLI through the Agent Client Protocol:
larik starts `agy acp`, sends your message, streams what the agent says and shows the commands it runs. You need
`agy` installed and signed in (run `agy` once yourself); it signs in and bills on its own, so larik asks for no key.

```json
{"provider": "agy", "model": "gemini-helium-high", "acp": {"permission": "ask"}}
```

`model` is optional (the agent's own choice); `/model` lists the agent's models. `acp` has `command` (default `agy`),
`args` (default `["acp"]`), `env`, and `permission`. Another ACP agent can be used with `"api_type": "acp"` and
`acp.command`.

Start it with `larik --provider agy`, or from inside larik with `/provider`. It does not appear in `/model` or
`larik models`, which list model APIs; `larik providers` lists the agents.

**This is a different mode.** The agent runs its own loop and its own tools; larik's `bash` tool is not used.

- **What you keep:** sessions and `/resume` or `-c` (they reopen the same agent conversation), `/fork` (the copy starts
  a new agent conversation and is given a recap of the earlier messages), per-turn undo (the checkpoint is taken before
  the agent starts, and `/undo` restores what it changed), steering, `@image` attachments, the token meter and the
  context size (no cost: agy has no price here).
- **The sandbox does not apply.** It confines larik's own `bash` tool, not an agent's tools. larik refuses to
  start an agent while the sandbox or `bash_env` is on, rather than pretend, unless you accept that with
  `"sandbox": {"allow_agents": true}`; the limits then stay on for model providers, the agent runs unconfined, and you
  are told so (the `<sandbox>` note is not sent to it). Claude Code is the exception: see its section.
- **`bash_env` does apply, to the agent's environment.** With `filter` or `clean`, the agent process starts with the
  environment `bash_env` makes, so neither it nor the tools it runs inherit your other secrets. Its own sign-in variables
  are kept (`ANTHROPIC_API_KEY`, `ANTHROPIC_AUTH_TOKEN`, `CLAUDE_CODE_OAUTH_TOKEN` for Claude Code; `GEMINI_API_KEY`,
  `GOOGLE_API_KEY`, `GOOGLE_APPLICATION_CREDENTIALS` for agy); anything else it needs, such as Bedrock or Vertex credentials,
  goes in `bash_env.allow`. `bash_env.deny` wins. With `bash_env` off the agent inherits everything. The caveat below about
  the process table still holds. Claude Code adds its own `CLAUDE_CODE_MESSAGING_*` variables for its tools.
- **Also not applying:** compaction, editing `transcript.json` (it is not loaded back), `/rewind`, and the runtime prompt.
  `AGENTS.md` and skills are still sent in the first message.
- **Permissions.** The agent asks before it runs a command or edits a file. In the interface a list names the command:
  allow it once, deny it, or Esc (denies). With `-p` nobody can answer, so requests are denied unless you set
  `acp.permission` to `"allow"`, which approves everything and lets the agent act with your full permissions. `"deny"`
  refuses everything; `"ask"` is the default. The startup line says which applies.
- **Failure:** if the agent process ends, the next message starts it again and resumes the conversation.

## Claude Code CLI

`"provider": "claude-code"` (or `--provider claude-code`) hands each turn to your installed `claude` CLI. larik runs
one `claude -p --input-format stream-json --output-format stream-json` process per session, sends your messages, streams
its text, shows the tools it runs, and answers its permission requests. Claude Code signs in and bills as it normally
does (your subscription or key); larik asks for none.

```json
{"provider": "claude-code", "model": "sonnet", "claude": {"permission": "rook", "args": ["--add-dir", "../shared"]}}
```

`model` is optional (an alias such as `opus`, `sonnet`, `haiku`, or a full id); `/model` lists the aliases and switches the
running process. `claude` has `command` (default `claude`), `args` (extra arguments for it), `env` and `permission`.

**`claude.permission`** decides how Claude Code's permission requests are answered. `/approvals` changes it from the chat,
where `rook` is shown as `match`; `"match"` is accepted in `config.json` too:

| Value | What happens | Status bar |
|---|---|---|
| `rook` (default) | Follows `sandbox.mode`, like larik's own shell. **Off:** every request is approved. **`project`:** Claude Code's Bash runs in Claude Code's own sandbox, built from yours (`write`, `allow_read`, `deny_read`, `allow_sockets`, `network`), and sandboxed commands run without asking. Edits in the project are accepted (`--permission-mode acceptEdits`, unless `args` sets a mode), and anything else comes to you as a request. `sandbox.allow_agents` is not needed. | `agent unconfined` when off, `agent bash sandboxed` when on |
| `ask` | Every request comes to you; with `-p` nobody can answer, so they are denied. | `agent unconfined` |
| `allow` | Every request is approved, with your full permissions. | `agent unconfined` |
| `deny` | Every request is refused. | `agent unconfined` |

Even under `rook` with the sandbox on, only Claude Code's Bash is confined. Its file tools and MCP servers are not, so
`agent bash sandboxed` is a weaker guarantee than `shell project`. larik refuses to start Claude Code while the
sandbox or `bash_env` is on unless `sandbox.allow_agents` is true. The one exception is `rook` with `sandbox.mode:
"project"`.

It is the same kind of mode as agy: **the agent runs its own loop and tools**, so the points in the agy section apply here
too (what you keep, what does not apply, how permissions work, `-p` denies by default). What differs:

- **Cost is real.** Claude Code reports what each turn cost, and the meter shows the running total.
- **It is your normal Claude Code.** It reads your user and project settings, `CLAUDE.md` files, hooks, plugins and MCP
  servers as it does in a terminal, so those rules apply and can change what it does. Use `claude.args` (for example
  `--setting-sources`, `--permission-mode`) to narrow that.
- **Resume** is by Claude Code's own session id, kept in `claude_session.json`; if Claude Code no longer has that
  conversation, a new one starts with a recap of the earlier messages and you are told. `/fork` starts its own
  conversation the same way.
- **Version.** The stream-json messages are Claude Code's own protocol, not a published standard; this was built and
  checked against `claude` 2.1.352 and may need an update if a later version changes them.

## Larik Desktop

`larik desktop` opens the pane-based Larik Desktop app. Each tab can contain terminal, browser, Files, and Database
panes; the layout and pane choices return when the app reopens. Terminal sessions run in a local server, owned by a
background service on macOS, and keep running after a normal Quit. After a computer restart, Desktop recreates shells in
their saved directories and starts again the programs that report how to restart them over OSC 7577 (the
[Program Resume Protocol](https://www.superlogical.com/rex/docs/build/program-resume)), larik among them: an interrupted
larik conversation comes back as `larik -r ID` in its folder. It also restarts Claude Code (`claude --continue`), Codex
(`codex resume --last`) and OpenCode (`opencode --continue`). Other running programs and terminal scrollback cannot survive a restart.

- **Launcher.** `larik desktop --install` creates a **Larik Desktop** launcher in `~/Applications` on macOS or the
  applications menu on Linux; `--uninstall` removes it. `larik desktop doctor` checks optional Linux libraries.
- **Attention.** larik reports what it is doing over OSC 7501, so its panes show working, blocked (waiting for you) or
  done. The Activity view (⇧⌘A) lists which panes are waiting on you, need a look, are working, or are done. Closing the
  window leaves Desktop in the menu bar or system tray, listing agents that wait on you and notifying you; Quit ends it.
- **Undo close.** Reopen Closed Pane (⇧⌘T), or Undo in the toast a close shows, brings back a closed pane or tab with
  its terminals still running, for one minute by default (Settings › Workspace › Undo Close).
- **Other machines.** The machine name in the title bar switches the window to another machine reached over SSH, with
  larik installed there; see [docs/desktop.md](docs/desktop.md#other-machines).
- **Phone.** `larik desktop phone pair | list | revoke <id>` pairs a phone to follow and answer agents; see
  [docs/desktop-phone.md](docs/desktop-phone.md).

### Browser, Files and Database panes

Browser panes share one browser session with normal navigation, cookies, storage, and downloads. On macOS, each Browser
pane can hold multiple page tabs, including pages opened by websites; those tabs return when the app reopens.
The embedded browser uses the system webview (WebKit on macOS), not a full Safari or Chrome profile. Some sites may
show additional sign-in checks or CAPTCHAs; Larik cannot guarantee their removal. If a site rejects the embedded
browser, open its address in your regular browser.

If a website makes a terminal sluggish, compare a blank page with that site, then hide or close the Browser pane.
Note whether the lag stops, and whether it persists after the site finishes loading; these details help distinguish
page resource usage from window-rendering latency. See the [macOS browser performance investigation](docs/testing/browser-terminal-latency-2026-12-23.md)
for controlled local measurements and their limitations.

Files panes explore the focused session's folder beside your work. Choose **Files** from the new-tab chooser (`f` or
`5`) or **New Files Tab** from the File menu. The explorer searches file and folder names and can reveal hidden and
ignored files; text opens in a read-only code preview, images in a fitted preview. Markdown files render as formatted
documents; the code button shows their source. Links to web pages open in your browser, and relative links select the
file they name inside the pane's folder. Press **Edit** (`⌘E`, `Ctrl+E` on Linux) to edit a text file in place and
`⌘S` to save it; `⌘F` finds within the file. **Show changes** lists the unsaved edits as a diff against the saved
text, where you can keep editing or revert a change. **Discard changes** puts the file back to its saved text, and `⌘Z`
brings the edits back. Saving replaces the file atomically and keeps its permissions and line
endings. The tree follows files that other programs add, remove, or rename (outside `.git` and `node_modules`). A
file changed by another program reloads by itself unless you have unsaved edits; then the header says
**Changed on disk**, and saving asks whether to overwrite it or reload it. Files you edit or save join Shell › Open
Recent and the Dock menu; choosing one shows it in a Files pane on its folder, or a new Files tab. Desktop also asks before you
select another file, choose another folder, close the pane, or quit with unsaved edits. Right-click an item, or the
empty part of the tree for the folder itself, to open or reveal it, copy its path, rename, duplicate, or move it to the
system Trash.

The Database pane shows saved connections, schemas, a SQL editor, and paged results you can edit in place. Edits are
staged and written in one transaction when you commit; a connection marked **Read-only connection** blocks changes.
Agents only ever read.
`larik desktop open --database [dir]` opens it in the running Desktop window (start `larik desktop` first). Connection
definitions live in Larik Desktop's `database-connections-v2.json` under the user config directory; saved passwords stay
in the operating system credential store.

### Agents and the Task Board

`larik desktop control` is a JSON CLI for agents and scripts to use Desktop's terminal, browser, Files, and Database
panes. Use `workspace list`, `pane open <kind>`, `pane <id> <action>`, and `events` to follow what changes. An agent can
start another in its own pane with `pane open terminal --run CMD` and supervise it with `pane <id> status` and
`pane <id> wait`. Each agent gets a revocable grant in Desktop, and database profiles still need agent access enabled.
larik has the `larik-desktop` skill built in; for other coding agents, Settings › Agents shows installation steps and
copies a skill template. See [the shared control guide](docs/desktop-control.md).

Workspaces, listed in the sidebar, are task boards for an AI team, one for each project folder you make one for. You
give a Workspace tasks, and Desktop runs each one as a CLI agent you choose (larik, Claude Code, Codex, Gemini, OpenCode
or a command of your own), in roles you define such as planner, engineer and tech lead. A larik role starts as
`larik [--model M] --prompt TASK`. Each task runs on its own local git branch, one at a time per repository, and goes to
review when done; nothing is pushed. See [docs/desktop.md](docs/desktop.md#workspace-an-ai-team-with-a-task-board).

`larik desktop cleanup-classic` reports obsolete hooks, skills, app launcher, and host from the classic Desktop; use
`--apply` to remove verified Larik-managed items (an active classic host also requires `--force-host`).

## Upgrading

Larik 4 replaces the earlier Larik agent with the one from larik-rook, keeping Larik Desktop. These changes break
existing setups:

- **The agent is new.** Its flags, commands, settings and sessions are larik-rook's, not the earlier Larik's. Earlier
  Larik sessions do not open in it.
- **Settings.** The first time larik starts, a `~/.config/larik/config.json` written by the earlier Larik agent is renamed
  to `config.json.old-larik`, and larik starts on its defaults: run `larik config` and `larik login`.
- **From larik-rook.** State moved from `~/.larik-rook` to `~/.config/larik`, `$LARIK_ROOK_HOME` is now `$LARIK_HOME`,
  and a project's `.larik-rook/` folder is now `.larik/`. Nothing is moved for you. To keep your sign-in, settings and
  sessions, set aside any earlier `config.json` first, then:

  ```sh
  mv ~/.larik-rook/{auth.json,config.json,trusted.json,history,sessions,snapshots} ~/.config/larik/
  ```

  and copy the folders under `~/.larik-rook/skills/` into `~/.config/larik/skills/`. Trusted folders are recorded by path,
  so they stay trusted.
- **Removed:** `larik serve`, `bench`, `trace`, `schedule`, `web`, `sessions --all`, the `/db` command (use
  `larik desktop open --database`), the GitHub review action, and the website.
- **Windows** is no longer supported; Larik runs on macOS and Linux.
- **Left behind.** These earlier-Larik files are no longer read and can be deleted:
  `~/.config/larik/{projects,themes,chatgpt-auth.json,schedules.json}` and
  `~/.local/share/larik/{sessions,checkpoints,history,memory,worktrees,pastes,logs,catwalk.json}`. Keep
  `~/.local/share/larik/browser-profile` and the other Desktop folders there.

## Development tests

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o larik ./cmd/larik
python3 scripts/test-diagnostics.py --binary ./larik
node scripts/test-trace-web.mjs --binary ./larik   # the trace inspector in headless Chrome
```

The last command runs headless CLI diagnostic scenarios against loopback mock providers in isolated temporary workspaces.
It requires Python 3, Git and bash, but no API key; it does not read personal credentials or change saved configuration.
It prints the artifact directory containing synthetic timing reports. See [diagnostic test results](docs/testing/diagnostics-test-results.md)
for coverage and limitations. These tests validate behavior, not real-provider latency.

`scripts/test-trace-web.mjs` runs traced tasks against a loopback mock model and checks the `larik trace` inspector in
headless Chrome over the DevTools protocol: the waterfall, a tool call's details, the Summary view, live following,
and no page errors. It needs Node 22+ and Chrome (`--chrome PATH` elsewhere than macOS), but no API key.

The compact transcript also has a credential-free PTY smoke test (optional `pyte` dependency):

```sh
python3 -m venv /tmp/rook-tui-smoke-venv
/tmp/rook-tui-smoke-venv/bin/python -m pip install pyte==0.8.2
/tmp/rook-tui-smoke-venv/bin/python scripts/test-tui-smoke.py --artifacts /tmp/rook-tui-smoke
```

It exercises the actual TUI with a scripted provider, including narrow windows, expansion, message clicks/menus, read-only review, OSC52 payloads, draft protection,
approval priority, live-update scrolling, and cancellation. See [terminal smoke results](docs/testing/compact-tool-chains-smoke.md).

## Credit

The design follows FreeHand (MIT, Microsoft); its compaction approach is in turn adapted from
[pi](https://github.com/badlogic/pi-mono) (MIT). This is a fresh implementation, not a copy of their code.

## License

Larik is released under the [MIT License](LICENSE). It is built on open-source Go modules under MIT, BSD, ISC and
Apache 2.0 licenses; [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt) reproduces their license and NOTICE texts, and
every release archive carries both files next to the binary. After changing dependencies, run `scripts/gen-notices.sh`
and commit the result; `scripts/package-release.sh` refuses a stale notices file.

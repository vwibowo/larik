# Debug mode and session traces: plan

Status: phases 1–5 are built: the trace file and hooks, `--trace` and the `debug_trace` config key, the `larik trace`
web inspector (waterfall, details, Summary view with charts, live follow over Server-Sent Events), `/trace` in the
TUI, checked in a real browser by `scripts/test-trace-web.mjs`, and coverage of subagent workers and `larik mcp`
calls, and Larik Desktop's Trace pane. Decisions taken: `--trace` alone
means `full`; every task of the session is kept (up to `max_mb`, then one rotated part); requests are recorded as the
items new since the previous call, not as the exact wire body. The config key is `debug_trace`, because the earlier
agent's config used `trace` and larik uses that key to recognize its old files. The secret registry is
process-wide (`trace.AddSecret`, fed by `setup.Build`) rather than threaded through the agent.

## Goal

When a task goes wrong (a tool call loops, a retry storm, a compaction that dropped the wrong thing, a delegated
agent that stalls), the person should be able to open one place and see **what happened, in order, with the real
content**: every model request and response, every `bash` call with its command, exit code, output and timing, every
retry, permission answer, compaction and transcript recovery, nested under the task and step that caused it.

This is the DeepSeek Harness (dsh) model: an append-only log of typed session events that can be inspected, replayed
and exported to OpenTelemetry tools (SigNoz, Braintrust, Jaeger). Larik already has most of the instrumentation points;
what it lacks is a content-bearing record and a viewer.

## What exists today

| Piece | Where | Limits |
| --- | --- | --- |
| `debug_timings` → `sessions/<id>/timings.json` | `internal/telemetry`, `internal/agent/performance.go` | Content-free by design, **last task only**, 512 spans. Says how long, never what. |
| Context scopes (task, step, call, attempt, worker) | `telemetry.Scope`, `Call`, `Worker` | Already threaded through the agent loop, retries, tools, subagents. |
| Transcript + `outputs/` | `internal/session` | Has the content, but no timing, retries, errors, permissions, or what was actually sent. The model may edit it. |
| Delegated-agent tool events | `provider.Observer.ToolEvent` | Shown in the TUI, not recorded. |
| Activity line, meter | `internal/tui` | Live only. |

v4.0.0 removed the earlier agent's `larik trace`; this plan replaces it with one built for this agent.

## Design

### 1. One instrumentation layer, two sinks

Do not instrument twice. Generalize `telemetry.Recorder` into a sink interface that the existing `telemetry.Start` /
`Record` calls feed, and add a second sink, the **trace writer**. Spans get optional attributes (`map[string]any`);
the timings sink ignores them, so `timings.json` stays content-free exactly as documented.

New calls are added only where a span alone is not enough (the request and response bodies, the tool command and result).

### 2. The trace file

`sessions/<id>/trace.jsonl`, append-only, one JSON event per line, mode 0600, written through a buffered goroutine so
the loop never waits on disk. Every event has:

```json
{"v":1,"seq":42,"t":"2026-12-28T21:04:05.123Z","task":3,"step":7,"call":2,"attempt":1,"worker":0,
 "type":"tool_end","dur_ms":812.4,"outcome":"ok", "...": "type-specific fields"}
```

Event types (each `*_start` has a matching `*_end` with `dur_ms` and `outcome`):

| Type | Fields |
| --- | --- |
| `session_start` | larik version, provider runtime (`setup.Result.Runtime()`: provider, model, API type, endpoint, auth *category*), context window, prices, mode, sandbox and bash_env modes, prompt size and hash, tool specs |
| `task_start` / `task_end` | user text, reply, turns, tokens, cost, error |
| `model_request` / `model_response` | items sent (as transcript indices plus the new items, not a full copy), instructions hash, request size, estimated tokens; response items, text, tool calls, reasoning *summary* if any, usage, finish reason, provider request id, first byte/text latency |
| `retry` | HTTP status, error code, clipped error body, delay, budget left |
| `tool_start` / `tool_end` | call id, command, description, cwd, sandbox/env mode; exit code, signal, timeout, stdout/stderr bytes, truncated flag, `outputs/` file, result preview |
| `permission` | what was asked, answer, who answered (person, policy, headless deny) |
| `compaction` | reason, tokens before/after, kept range, archive path, or the "cut" fallback and its files |
| `transcript` | adopted model edit, recovery from `transcript.last_good.json` and why |
| `snapshot` | undo checkpoint prepare/finish, outcome |
| `worker_start` / `worker_end` | worker id, name, assigned task; status, findings, model calls, usage. Inside the `subagents` tool call (`parent`); the worker's model calls (purpose `subagent`) and file operations (`tool_start`/`tool_end`) are inside the worker |
| `mcp_start` / `mcp_end` | server, tool, arguments, transport; result as printed, tool error, error. Written by `larik mcp call` itself, inside the bash command that ran it |
| `delegated_tool` | ACP / Claude Code tool events from `Observer.ToolEvent` |
| `notice`, `error` | anything shown to the person as a warning or failure |

### 3. Levels and privacy

`trace` config key, opt-in:

```json
"trace": {"level": "off", "max_mb": 64}
```

- `off` (default): nothing written.
- `meta`: the event stream without content: sizes, hashes, exit codes, durations. Safe to attach to a bug report.
- `full`: content too (prompts, commands, outputs, responses).

Always, at every level: no auth headers, no credential values. The writer scrubs the exact key strings `setup` loaded
(API key, ChatGPT token, `custom_providers` header values) and the values of secret-looking variables that `bash_env`
would filter, before anything reaches disk. Reasoning is recorded only as the provider returns it (summaries,
never encrypted content).

Turned on with `--trace[=meta|full]`, `/trace on|off|meta|full` in the TUI (applies to the next task, like other
diagnostics), or `/config` → Performance & diagnostics. `larik -p --trace` prints the trace path on exit.

Bounds: at `max_mb` the file rotates to `trace.1.jsonl` (one generation kept); a single oversized payload is stored
as a reference to the `outputs/` file that already holds it, never copied twice.

### 4. Web inspector

The trace is viewed **only** in the browser: a dev-tools view served by larik itself on this machine. There is no
terminal viewer; `trace.jsonl` stays plain JSON Lines for anyone who wants `jq`, but larik's only reader of it is
the web server.

**Layout.**

- **Sessions:** the sessions list (title, folder, model, when, failed tasks), newest first, with search.
- **Timeline:** for the chosen session, one row per span on a shared time axis (task → step → model call / tool
  call / retry / compaction), colored by kind, red for failures. Zoom and pan; hover for duration and tokens.
- **Tree:** the same events as a collapsible tree, with filters (`tool`, `model`, `retry`, `failed`) and text
  search over commands and outputs.
- **Details:** the selected event. Model calls show the request (items, instructions, tools) and the response
  (text, tool calls, usage, latency, request id) side by side; tool calls show the command, cwd, sandbox mode, exit
  code, and stdout/stderr with ANSI colors, with the full `outputs/` file one click away. Raw JSON tab on every event.
- **Summary:** tokens and cost per step (chart), slowest spans, retries by status, tool exit codes, context use
  against the window over the session.
- **Live:** for a running session, new events stream in (Server-Sent Events from the growing `trace.jsonl`), the
  timeline follows the tail, and a failure jumps into view.

**How it is served.** Same pattern as the phone app in `web/mobile`: plain HTML, CSS and JS with no build step,
embedded with `go:embed` in a new `web/trace` package, so the binary still has no runtime dependencies.

- `larik trace [session]` starts a read-only HTTP server on `127.0.0.1` with a random port, prints the address and
  opens the browser at that session (default: the latest in this folder). `--port` fixes the port; `--no-open` only
  prints. `/trace` in the TUI starts it for the running session and opens it.
- API: `GET /api/sessions`, `GET /api/sessions/{id}/events?since=<seq>&type=…`, `GET /api/sessions/{id}/stream`
  (SSE), `GET /api/sessions/{id}/outputs/{name}`, all JSON, all read-only.
- It reads the session folders and nothing else: ids are matched against `session.List`, file names against the
  session's `outputs/`, so no path in a request reaches the file system.

**Security.** Traces at `full` hold prompts, commands and outputs, so the server is locked down like a Jupyter
server:

- Loopback only. No option binds another interface; for a remote machine, use `ssh -L`. (A later option could put
  it behind Desktop's phone server, which already has pairing and HTTPS with Larik's own CA.)
- A random token in the opened URL is exchanged for an `HttpOnly`, `SameSite=Strict` cookie; every request needs it.
- `Host` must be `127.0.0.1:<port>` or `localhost:<port>` (stops DNS rebinding); no CORS headers; a strict
  `Content-Security-Policy` (no inline script, no outside origins); trace text is always rendered as text, never as HTML.
- Read-only: no endpoint changes a session, runs anything, or calls a model.
- It stops on Ctrl+C, or after an idle hour when started by `/trace`.

**Larik Desktop.** The Trace pane is just a browser pane on this address: Desktop starts `larik trace --no-open
<dir>` for the terminal's session (the directory comes from the OSC 7577 record) and opens the
printed URL. Desktop imports nothing from the agent, so `TestDesktopStaysOutOfTheAgent` is unchanged.

### 5. Out of scope

Not part of this plan; each could be proposed separately later:

- A terminal viewer (`larik trace` tree, `--follow`, `--json`). Over SSH, forward the port with `ssh -L` instead.
- `export --html` (a self-contained offline copy of the inspector), OTLP export to SigNoz/Jaeger/Braintrust, and
  replay through the `fake` provider.

## Invariants kept

- **Minimal for the model:** no new model tool, no prompt text. Tracing is for the human.
- **The model may edit `transcript.json`:** the trace is written by larik only, so it is the record that shows what
  was really sent and returned when the transcript was edited.
- **Tests need no key or network:** traces are tested with the `fake` provider and loopback mocks; the server with
  `httptest`.
- In plan mode and for subagents, the session directory is already a state directory the model cannot read; in build
  mode the trace has the same exposure as `transcript.json`, which is documented.

## Phases

1. **Writer and hooks.** Sink interface in `internal/telemetry`; `internal/trace` writer (buffered, 0600, rotation,
   scrubbing); events from the agent loop (`submit`, `call` in `retry.go`, `runCall`, `compact`, session
   recovery, permissions, snapshots); `trace` config key, `--trace`, `/trace on|off|meta|full`; README section.
   Tests: golden event sequence for a fake-provider task with a tool call, a retry and a compaction; scrubbing;
   rotation; `meta` carries no content.
2. **Web inspector.** `web/trace` app and the `larik trace` server: sessions, timeline, tree, details, raw JSON.
   Tests: API handlers with `httptest` (token, cookie, `Host` check, path containment, `since` paging); the app
   checked in a headless browser against a fixture trace, as `scripts/compare_agents.py` does for dashboards.
3. **Live and summary.** SSE follow of a growing `trace.jsonl`, the summary charts, `/trace` opening the running
   session. Tests: SSE tail across appends and rotation.
4. **Coverage.** Subagents (worker scopes), delegated agents via `Observer.ToolEvent`, `larik mcp` calls (a
   separate process: it appends to the session trace through an inherited `LARIK_TRACE` path). *Built:* events carry
   an optional `parent` span, so nested work hangs under what started it. A traced task gives each bash command
   `LARIK_TRACE`, `LARIK_TRACE_TASK`, `LARIK_TRACE_LEVEL` and `LARIK_TRACE_PARENT` (empty when it is not traced, so an
   outer larik's trace does not leak in); `larik mcp call` appends to that file only if it already exists and is
   named `trace.jsonl`, with span ids prefixed by its pid, never rotating it, and scrubs the server's `env` and
   `headers` values as well.
5. **Desktop Trace pane:** a browser pane on the server. *Built:* **Open Session Trace** (View menu, palette) starts
   one `larik trace --no-open --exit-with-stdin` child per Desktop (it ends when Desktop does, even after a crash, as
   its standard input closes) and opens `#/w/<folder>`, which the page resolves to the newest traced session of the
   pane's folder or the nearest one above it, so Desktop needs no session ids. A Trace tab saves its folder, not its
   address (port and token change each start), and loads a fresh address when restored. Another machine's
   sessions come from an inspector Desktop starts there over ssh (`rex.RemoteLarik`, the login-shell command line
   of `remote-ensure`), ended by closing ssh's input. The Browser pane reaches it through its proxy, which names the
   other machine's loopback 192.0.2.4, so that inspector runs with `--allow-host 192.0.2.4`: an IP address only, so
   DNS rebinding stays shut out. The session cookie is named after the port, so inspectors on two machines (or two on
   one) do not replace each other's. Linux Desktop has no such proxy, so there the pane says to run `larik trace` on
   that machine.

Phases 1–2 answer "what did the tool call actually run and what came back"; 3 makes it live; 4–5 are reach.

## Open questions

1. Default level when turned on without one: `full` (most useful) or `meta` (safest to share)?
2. Keep traces for every task in the session (proposed) or, like `timings.json`, only the last?
3. Should `--trace` also write the **exact wire request** (the JSON body sent to the API), or is the transcript-index
   form enough? Exact bodies are larger but settle "what did the provider actually see".
4. Web inspector reach: this machine only (proposed), or also from a paired phone through Desktop's phone server?

## References

- [DeepSeek Harness session trajectory and replay](https://qubittool.com/blog/deepseek-harness-session-trajectory-replay)
- [Tracing DeepSeek Harness with OpenTelemetry](https://alibabacloud.com/blog/tracing-deepseek-harness-with-opentelemetry_603485)
- [SigNoz: DeepSeek Harness observability](https://signoz.io/docs/deepseek-harness-observability)
- [Braintrust: DeepSeek Harness integration](https://braintrust.dev/docs/integrations/agent-frameworks/deepseek-harness)
- [dsh-debug-mode (third-party)](https://raw.githubusercontent.com/a554878526/dsh-debug-mode/4f0e437d8b7663978e4db1a61131cb2d7b51e624/README.md)

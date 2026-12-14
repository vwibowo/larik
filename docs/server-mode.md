# Server mode

> The [core runtime contract](core-runtime.md) describes the current Bash-first implementation. HTTP/SSE is deferred; historical transport and specialized-tool details below are reference material.


`larik serve` exposes the agent over a local HTTP API with one Server-Sent Events stream per session. The endpoint reference is in the [README](../README.md#server-mode); this page explains the internals.

## Structure

```mermaid
classDiagram
    class Server {
        app *app.App
        sessions map~string, live~
        +Handler() http.Handler
        +Close()
    }
    class live {
        id string
        a *agent.Agent
        bus *bus
        busy bool
        cancel CancelFunc
        pending map~string, pendingPerm~
        +prompt(text) error
        +interrupt() bool
        +answer(id, reply) bool
        -loop(ctx, ch)
        -drainBackground()
        -deliverNotifications()
    }
    class bus {
        seq int64
        ring [4096]Event
        subs set of chan
        +publish(Event) Event
        +subscribe(after) replay, ch, gap
    }
    class pendingPerm {
        ev Event
        reply chan PermissionReply
        bg bool
    }
    Server "1" *-- "many" live
    live *-- bus
    live *-- "many" pendingPerm
    live --> Agent
    Server --> App : shared MCP and LSP
```

- One `app.App` per server, so all sessions share MCP connections and language servers.
- One `live` per loaded session ([live.go](../internal/server/live.go)). It owns the `Agent`, a busy flag, the cancel function of the current run, and the permission requests waiting for an answer.
- One `bus` per session ([bus.go](../internal/server/bus.go)): a ring buffer of the last 4096 events with increasing sequence numbers, and a set of subscriber channels.

## A prompt, end to end

```mermaid
sequenceDiagram
    autonumber
    participant C as Client
    participant S as Server
    participant L as live
    participant B as bus
    participant A as Agent
    C->>S: GET /v1/sessions/{id}/events (Last-Event-ID: 41)
    S->>B: subscribe(after=41)
    B-->>C: replay 42…N, then live events
    C->>S: POST /prompt {text}
    S->>L: prompt(text)
    L->>B: status{busy: true}, user_message
    L->>A: Run(ctx, text)
    S-->>C: 202 {after_seq}
    loop events
        A-->>L: Event
        L->>B: publish (assign seq)
        B-->>C: id: seq / event: kind / data: JSON
    end
    A-->>L: EvPermission{Reply}
    L->>L: pending["perm-3"] = reply
    B-->>C: permission_request, request_id perm-3
    C->>S: POST /permissions/perm-3 {allow: true}
    S->>L: answer("perm-3")
    L->>A: reply <- PermissionReply
    L->>B: permission_resolved{allowed}
    A-->>L: EvDone
    L->>L: deliver finished background results, if any
    L->>B: status{busy: false}
```

With `{"wait": true}`, the handler subscribes before starting the run, then filters events using a sequence boundary captured atomically when its own run starts. Completion from a preceding run cannot satisfy the wait. It reads events itself and returns the final answer in the HTTP response. If the turn compacted, the response also contains every compaction result for that turn. The compact endpoint returns both `summary` and `compaction`; the latter has `before_tokens`, estimated `after_tokens`, signed `saved_tokens`, `trigger`, `estimated`, and `available`. When a provider reports no usage, `available` is false and clients should not display the zero-valued metric fields. The same object is carried by `compacted` SSE/JSON events, while session status usage includes cumulative `compactions`, `compaction_measurements`, and `compaction_saved_tokens`.

## Session tools

Send a `tools` array such as `["lsp","raw_output"]` when creating a session. Session details return its selected add-ons. Omit the field on resume to reuse the saved selection. On the fork endpoint, omission inherits the source selection and an empty array selects only the core tools. An override that changes the selection on resume returns HTTP 400. Clients that previously sent `profile` can omit it to use the six FreeHand tools.

## Design points

**Events are the agent's own.** The SSE `data` is the `agent.Event` JSON (the same schema as `-p --output json`) plus `seq`, `session`, and `request_id` for permission requests. The server adds four kinds: `status`, `user_message`, `permission_resolved`, `session_closed`.

**Reconnects replay.** A client reconnecting with `Last-Event-ID` (or `?after=`) gets every retained event after that sequence, then live ones. If the gap is older than the ring, or the client's sequence is ahead of the session's (the server restarted or the session was reloaded, so numbering began again), the stream starts with a `: gap` comment telling the client to refetch `/messages`, followed by every retained event. Without a cursor, a stream starts with new events only. Malformed or negative `Last-Event-ID` / `?after=` cursors return HTTP 400.

**Slow clients don't slow the agent.** Each subscriber has a 1024-event buffer. `publish` never blocks: a subscriber that falls behind is disconnected and can reconnect and replay. Writes coalesce whatever is queued into one flush, and a keepalive comment goes out every 15 s.

**Permission requests outlive the HTTP request.** A pending request holds the agent's reply channel until any client answers. Its `requested_at` timestamp (RFC 3339) records when the agent asked, not when a queued prompt becomes visible, so clients can distinguish approval waiting from model execution. Older events may omit it. The TUI displays an elapsed approval timer, including while the foreground is idle. When a run ends, its unanswered requests expire (`permission_resolved: expired`). Requests from background tasks survive until the tasks end. Background events include a unique `task_id`; cleanup matches that identity rather than the display label, so tasks with the same description cannot expire one another's requests.

**Auto mode.** With `--mode auto` (or a session in that mode), a permission request is published only for calls the model check didn't approve; its event carries `auto_reason`, why the check handed it over.

**Approving a plan.** A permission request for `exit_plan_mode` carries the plan in `input.plan`. Answer `{"allow":true,"mode":"accept-edits"}` (or `"default"`) to approve it and leave plan mode; `mode` defaults to `default`. `{"allow":false,"reason":"…"}` keeps planning and passes the feedback to the model. An unknown `mode` is a 400.

**Always allow reports persistence.** An answer with `{"allow":true,"always":true}` waits for the private settings write and returns `{"allowed":true,"persisted":true}` on success. If the write fails, it returns `persisted:false` with an error, and the event stream emits a notice. The tool call remains allowed and the rule remains active only in that session. Other permission answers return 204.

**Idle sessions still deliver background results.** `drainBackground` reads `Agent.Background()` for the session's whole life. When a task finishes and the session is idle, `deliverNotifications` starts a turn by itself with `RunNotifications`, and `loop` keeps going until no undelivered results remain, so the model always sees them.

**One run at a time.** `prompt`, `compact`, `undo` and `clear` all mark the session busy; a second one returns 409. `cancel` cancels the current run's context. Resuming a session while it is still closing, or closing it twice concurrently, returns 409 until its resources and transcript lock have been released.

## Shutdown

On SIGINT/SIGTERM, `larik serve` gives session cleanup, HTTP shutdown and shared-service cleanup one five-second budget. New API work is rejected with 503, runs and background tasks are canceled, and SSE streams disconnect immediately. Loaded sessions, opens in flight and DELETE operations already closing sessions are all included in safe cleanup. `Server.Shutdown(ctx)` is idempotent and context-bounded; `Close()` remains the blocking cleanup API.

If a tool ignores cancellation or a cleanup callback stalls, the command force-closes HTTP connections at the deadline and returns a timeout. Cleanup may continue in the background for embedded callers. Transcript locks are held and shared services remain available until actual writers finish, rather than falsely reporting that a merely canceled task is done. Go cannot forcibly stop an arbitrary goroutine; a permanently uncooperative task may remain until process exit.

## Security

See [security: server mode](security.md#server-mode): bearer token (constant-time compare), loopback-only listener, Host header check against DNS rebinding, and `--allow-remote` to lift both.

# larik-rook hot-path review (performance and correctness)

Status: read-only source review of commit `1363dc3` (main), done 2026-12-21 as part of the
[opencode v2.6.3 comparison](opencode-comparison.md). Model under comparison: `gpt-6-luna`, reasoning effort medium,
ChatGPT sign-in route (`internal/provider/responses.go` with `Plan: true`). No product code was changed and no real model
request was made. This builds on [the long-turn review](../plans/long-turn-performance-review.md) and
[its implementation slice](../plans/long-turn-performance-implementation.md) instead of repeating them.

## Validation run

| Command | Result |
| --- | --- |
| `rtk go vet ./cmd/... ./internal/...` | No issues |
| `rtk go test -race ./cmd/... ./internal/...` | 270 passed in 21 packages, 0 failed, no races reported |
| `rtk go vet ./...` / `rtk go test -race ./...` | Fail, but only in the untracked benchmark fixtures under `scripts/bench/` (`overlays/t2`, `overlays/t5`, `hidden/t5`). These are deliberately incomplete task overlays from the benchmark harness that `./...` now picks up. Product code is unaffected. |

Follow-up for the harness: keep `./...` green by giving `scripts/bench/` its own module (a `go.mod` in `scripts/bench/`
above `fixture/`, `overlays/` and `hidden/`), or by adding a `testdata` path segment so the go tool ignores the folder.
Otherwise anyone running the documented validation commands will now see failures.

Measured locally (Apple M3, warm cache) for context:

- **Undo snapshot cycle** (`ls-files --others`, `add -A`, `commit`, `rev-parse`, the sequence `snapshots.commit` runs),
  against this repo using a scratch private git dir with alternates: about 87 ms cold (fresh private index) and about 55 ms
  warm. Both numbers include about 20 ms of timer overhead. That makes about 4 git spawns at roughly 10 ms each on this
  machine.
- **`bash -lc true`** takes about 0 ms on this machine, so login-shell startup does not affect this benchmark. It does
  depend on the person's profile, though: `nvm`, `conda` and similar init scripts can add 100+ ms to every tool call.
- **Transcript cycle** (from the earlier review): about 1 ms at 128 KiB and about 4 ms at 1 MiB per step.

## How a headless `-p` run spends its wall time

For `larik-rook -p`, wall time is roughly the number of model steps × per-step model latency, plus tool time, plus small
local overheads. Headless mode sets no `Text` callback (`cmd/larik-rook/main.go:209-221`), so the TUI stream path does
not apply. The local overheads per step measured here are in the single milliseconds (persistence) to tens of
milliseconds (undo finalization, once per task). So the findings that matter most for wall time are the ones that
change the **number or length of model steps**, or that turn a slow step into a **failed run**. The ranking below
follows that logic. Severity is about the likely impact on a real `-p` run, not about how hard the fix is.

## Findings, ranked by likely impact on `-p` wall time

### 1. High (unverified, measure first): a `[harness]` user message is inserted after every tool round

- **Where:** `internal/agent/agent.go:364-367`, on by default (`StatusLine: true`, `internal/config/config.go:83`).
  The benchmark leaves it on.
- **What happens:** after the tool results of each step, the loop appends a separate **user-role** message
  ("[harness] turn N | context … | … min session elapsed") before the next request. In the Responses API transcript, a tool
  round is then never "assistant → function_call_output → assistant". It is always followed by a new user turn.
- **Cost scenario:** OpenAI's reasoning models carry encrypted reasoning across function-call continuations
  (`include: reasoning.encrypted_content`, `responses.go:70`). Reasoning items from earlier turns can be dropped once a
  new user turn starts. If the backend treats each meter line as a turn boundary, every step loses the model's prior
  reasoning and re-derives it. That means more reasoning tokens and higher latency on **every** step, and in the worst
  case more steps. Each meter line also adds about 40–60 input tokens per step. This is a hypothesis: nothing in this
  repository proves the backend behaves this way. But it is the one harness default that can plausibly change per-step
  model latency across the whole run, and it is cheap to test.
- **Suggested fix:** A/B test it in the benchmark (`status_line: false` against the default, same tasks, and compare
  `reasoning_tokens`, step count and wall time). If it matters, attach the meter to the last `function_call_output` text
  of the step, or send it only every N steps or near context limits. Do not send it as a separate user message.

### 2. High (tail/failure): stream-idle and request deadlines are terminal, even before any output arrived

- **Where:** `internal/agent/retry.go:174-176` returns `ErrStreamIdle`/`ErrRequestTimeout` without a retry. The idle
  default is 120 s (`config.go:84`). The watchdog measures from the start of the attempt (`performance.go:30-66`), so
  time-to-first-byte also counts as idle. `responses.go:67-76` requests no reasoning summary, so during reasoning the only
  events are the initial `response.created`/`in_progress`/`output_item.added`.
- **Failure scenario:** a hard step (large context, medium effort) reasons silently for more than 120 s. The
  attempt is cancelled with `ErrStreamIdle`, `call` returns immediately, and the whole `-p` run exits with an error,
  possibly after many minutes of successful earlier steps. This happens even though nothing was streamed, so a replay is
  safe for a direct API (no tool has run). Whether the ChatGPT backend sends keep-alive bytes during reasoning is not
  established by this repo's tests. The loopback tests only use synthetic SSE comments.
- **Suggested fix:**
  1. Treat idle and request timeouts like any retryable connection failure when `!textSeen` and the adapter has seen no
     output-item content (still never for delegated providers).
  2. Raise the default idle limit, for example to 300 s, until traces show the real silent-reasoning distribution.
  3. Check with `debug_timings` (`first_event` against `first_text` against `provider_attempt` durations in
     `timings.json`) on the benchmark runs. A large `first_event`→`first_text` gap is the signal.
  4. Optionally request `reasoning.summary: "auto"` so liveness events flow. Note that it changes payload and cost, so make
     it explicit.

### 3. Medium (when subagents are on): the worker output cap is silently not applied on the ChatGPT route; elsewhere it can starve reasoning

- **Where:** `internal/provider/fork.go:46-54` sets `MaxOutputTokens` on the forked `Responses`, but
  `responses.go:77` drops `max_output_tokens` whenever `p.Plan` is true, and the fork copies `Plan`. The default cap is
  2,000 tokens (`internal/config/subagents.go:17`). Workers also inherit the parent's `reasoning.effort`.
- **Scenario:** with `subagents.enabled` on the ChatGPT route, `max_output_tokens` is documented as a bound, but workers
  run unbounded at medium effort. Each worker step can take as long as a main step, and the batch's 120 s deadline
  (`subagents/run.go:138`) becomes the effective bound. That leads to `deadline` results and wasted calls. On API-key
  routes the opposite happens: a 2,000-token cap counts reasoning tokens, so a medium-effort worker can hit the cap
  mid-reasoning and return `incomplete` (`run.go:263-266`) after spending its time.
- **Suggested fix:** on the Plan route, report "cap not enforceable" (or refuse subagents) instead of implying a bound.
  Give workers their own reasoning effort (default `low`). Size the cap so it covers reasoning, or detect a cap hit
  during reasoning and say so in the result.
- Subagents are opt-in (`Enabled` defaults to false), so this does not affect a default `-p` run.

### 4. Medium for large workspaces, low here: undo finalization sits on the critical path after the final answer

- **Where:** `internal/agent/agent.go:207-221` (deferred `FinishContext` after `submit` returns) and
  `internal/snapshots/snapshots.go:174-197` (`commit`: `ls-files --others` (a full untracked scan), `add -A` (a full stat
  pass), `commit --allow-empty`, `rev-parse`). This is 4 process spawns, plus `init` and `borrowObjects` the first time
  in a folder.
- **Cost scenario:** every task pays one serial finalization after the reply is ready: about 35–55 ms on this repo,
  but it scales with file count. On a fresh workspace copy (each benchmark run uses a new temp dir), the
  **checkpoint** also starts cold. Its private index has no stat cache, so every file is hashed. This overlaps the first
  model call and only shows up if the first step returns tool calls sooner than the checkpoint finishes
  (`waitSnapshot`, `performance.go:95-117`). A task that changed nothing still writes an "after" commit.
- **Suggested fix:**
  1. Skip the "after" commit when nothing changed: compare `git write-tree` with the before commit's tree, or run one
     `git status --porcelain=v2 -z` first and reuse it for the untracked/large-file scan in place of `ls-files`.
  2. Replace `commit` + `rev-parse` with `write-tree` + `commit-tree` + `update-ref`, which prints the hash directly
     and saves one spawn.
  3. Consider a headless `--no-undo` (or `snapshots: false`) for throwaway benchmark/CI workspaces, without changing the
     interactive default.

  This is the "unchanged-tree snapshot optimization" item that is still open (below).

### 5. Low (known, still open): returned tool calls run sequentially while `parallel_tool_calls: true` is advertised

- **Where:** `agent.go:342-352`; `responses.go:68`.
- **Scenario:** if the model batches three `cat`/`rg` calls, they run one after another. For the benchmark's small
  fixture tasks each call takes milliseconds, so the cost is small. It matters for slow independent commands (tests,
  builds). The new read-only subagents cover parallel *analysis* only, not shell calls. Unchanged from the earlier review;
  the safety reasoning there still applies.

### 6. Low: every step re-reads, re-hashes, re-indents and rewrites the full transcript, plus two metadata files

- **Where:** `agent.go:259` and `agent.go:358` (`AdoptEdit`: full `ReadFile` + SHA-256, twice per step);
  `internal/session/session.go:151-169` (`MarshalIndent` of the whole transcript, which re-indents every raw item, then
  `meta.json` and `info.json` writes); `session.go:173-187` (`transcript.last_good.json` copy, now reusing bytes).
- **Cost:** about 1–4 ms per step at the transcript sizes a benchmark task reaches, and about 30 ms at 8 MiB. That is
  irrelevant next to model latency for `-p`. It adds up only in very long sessions with inline images.
- **Suggested fix:** the still-open items below (an edit fast path using size/mtime before hashing, compact JSON or a
  journal, and skipping `info.json`/`meta.json` writes when unchanged). These are worth doing only with the recovery
  tests the earlier review listed.

### 7. Low: double JSON decode of every SSE event (Completions, Messages); full re-validation of the request body (all)

- **Where:** `completions.go:131` and `anthropic.go:134`. `stream.Current()` has already decoded the event into the SDK's
  large union type, then `RawJSON()` is copied to `[]byte` and decoded again into a local struct. `responses.go:83` /
  `completions.go:75`: `json.Marshal` of a map whose `input` is `[]json.RawMessage` re-scans and compacts every
  transcript item on every request (encrypted reasoning blobs and base64 images included).
- **Cost:** CPU and allocations per token event and per request, in microseconds to low milliseconds. This is
  network-bound in practice and not a wall-time factor for `-p`, but it is free to remove.
- **Suggested fix:** decode the SSE `data` bytes once (use the SDK's raw event or a small `ssestream` decoder that
  yields `[]byte`). Assemble the request body with a `bytes.Buffer`, writing the already-validated raw items directly.

### 8. Low (correctness): `call` can discard a completed response if a deadline fires just as `Send` returns

- **Where:** `retry.go:162-164`: `if attemptCtx.Err() != nil { err = context.Cause(attemptCtx) }` runs even when `Send`
  returned a full response with `err == nil`.
- **Scenario:** the request deadline (600 s) or the idle timer fires between the final `response.completed` event and
  this check. A finished, billed response is thrown away and reported as `ErrRequestTimeout`, which is terminal. The race
  window is narrow, but the failure ends the task.
- **Suggested fix:** override `err` only when `err != nil` (or when `resp == nil`).

### 9. Low (correctness/UX): spurious "undo is not available" notice on fast text-only answers

- **Where:** `agent.go:207-213`. The deferred cleanup calls `stopCheckpoint()` before waiting on the gate, so if the
  model answers with no tool call before the checkpoint finishes, the checkpoint is cancelled on purpose. `cerr` is then
  a cancellation, and the person gets "⟲ undo is not available for this turn: snapshot cancelled…" on stderr.
- **Scenario:** a quick Q&A `-p` run, or a cold first checkpoint in a large tree, prints a warning about an undo that
  was never needed. In the benchmark this shows up as noise in stderr logs.
- **Suggested fix:** stay silent when the checkpoint was cancelled by `stopCheckpoint` and no command ran (track
  whether `waitSnapshot` was ever needed).

### 10. Low (correctness): Messages adapter panics on an `input_json_delta` for a block that was not `tool_use`

- **Where:** `anthropic.go:168`: `partial[ev.Index].WriteString(...)`. `partial` only has entries for blocks whose
  `content_block_start` type was `tool_use` (`anthropic.go:146-148`). Any other block that receives an
  `input_json_delta` (a gateway quirk, or a new block type such as server tool use) dereferences a nil `*strings.Builder`.
- **Scenario:** an Anthropic-compatible proxy streams `server_tool_use` blocks with JSON deltas. The process panics
  mid-stream, and the session state from that step is lost.
- **Suggested fix:** look the builder up with `ok`, and create it lazily (or ignore the delta) when it is missing.

### 11. Low: per-step context re-wrapping when `debug_timings` is on

- **Where:** `agent.go:280`: `ctx = telemetry.Scope(ctx, …)` reassigns the loop's `ctx`, so each step adds one more
  `valueCtx` layer. Lookups of keys that are absent (`callPurposeKey` in `callStage`, `performance.go:85`) walk the
  whole chain. This only applies when diagnostics are on (`Scope` is a no-op otherwise), which **is** the benchmark
  configuration.
- **Cost:** O(steps) per stage event, which is negligible below about 1,000 steps.
- **Suggested fix:** keep a base task context and derive the step scope from it on each iteration.

### 12. Low (unverified): git auto-gc is not disabled in the private snapshot repository

- **Where:** `snapshots.go:90-92` passes `core.fsmonitor`, `core.quotePath`, `user.*` and `commit.gpgsign`, but not
  `gc.auto`.
- **Scenario:** with two commits per task, loose objects pile up. Every so often a snapshot `git commit` triggers
  `gc --auto`. That is normally detached, but it adds a pause and runs outside the 30 s budget's process group.
- **Suggested fix:** pass `-c gc.auto=0` and run `git gc --prune=now` explicitly at a quiet time (for example on `undo`
  list maintenance or session close).

### Not on the `-p` path, but noted: TUI stream refresh is still O(history + active stream) per batch

`internal/tui/tui.go:352-385`: each 40 ms text batch (`text_delivery.go:13-14`) re-wraps the whole active stream with
lipgloss and calls `vp.SetContent(m.fixed + stream)`, which re-splits the full history string. That is about 11.7 ms per
changed frame at 256 KiB (from the earlier review's benchmark), or about 30% of one core during long streamed answers,
and it grows with session history. Coalescing and the "unchanged" early return work as intended. This is the
incremental-wrapping / scrollback-virtualization item that is still open. It does not affect headless runs.

## Areas checked and found sound

- **Retry budget accounting** (`retry.go:126-216`): status and connection tries are counted separately; the elapsed
  budget starts at the first failure; `Retry-After` never shortens a wait or exceeds the remaining budget; cancellation
  interrupts backoff; text already seen blocks a replay.
- **Stream EOF handling:** Responses requires `response.completed`/`incomplete` (`responses.go:141-143`), Completions a
  `finish_reason` (`completions.go:167-169`), and Messages a `stop_reason` (`anthropic.go:193-195`, inside `Send`).
  Each returns a retryable "stream ended…" error rather than a false success. (This was the bug fixed after the
  diagnostics scenarios.)
- **Subagent join and cancellation** (`subagents/run.go:117-222`): every started worker is joined (`wg.Wait`); queue
  waits honour the batch deadline and cancellation; results are written per index, with no shared mutable state apart
  from the mutex-guarded cost counter; cost-limit cancellation propagates as a cause. Each worker has its own forked
  adapter and an in-memory child `Agent`, so no transcript or snapshot is touched. The race detector reports no issues.
- **Compaction triggers** (`agent.go:275-279`, `307-315`, `498-566`): threshold compaction is opt-in and has a cooldown
  after a failure; overflow recovery runs at most once per successful step (`compacted` is reset only after an accepted
  response); a failed summary restores `Turn` and leaves the transcript unchanged. One cost to know about: the summary
  call uses the main model and effort through the same `call` path. That is still open under the presets item below.
- **Telemetry** (`telemetry.go`): disabled mode is a cheap no-op (one `ctx.Value` per span). Enabled mode is bounded at
  512 events, phase names are allowlisted, and no content is recorded.

## Status of the earlier review's "Deliberately remaining" items

| Item (from `long-turn-performance-implementation.md`) | Status at `1363dc3` |
| --- | --- |
| Representative real-task traces and latency/quality/cost comparisons | **In progress:** the `scripts/bench/` harness (6 tasks × 3 runs per tool, `debug_timings` on) is the first such collection. There are no production p50/p95 numbers yet. |
| Fast/Balanced/Thorough presets, latency-oriented context thresholds, separate summary budgets | **Open.** The default effort is still `high` (`config.go:82`); compaction summaries still use the main model and effort. The benchmark sets `medium` explicitly, so the comparison is fair. |
| True incremental active-text wrapping / scrollback virtualization | **Open** (`tui.go:352-385`, see above). |
| Filesystem edit fast paths | **Open:** `AdoptEdit` still reads and hashes the whole file twice per step (`session.go:192-195`). |
| Compact JSON / journaling | **Open:** `MarshalIndent` of the full transcript on every save (`session.go:152`). |
| Unchanged-tree snapshot optimization | **Open:** every checkpoint and finish runs `add -A` + `commit --allow-empty` (`snapshots.go:185-196`); finding 4. |
| Larger-workspace profiling | **Open:** only this repo was measured here (about 55 ms per cycle). |
| Arbitrary shell commands sequential; independent batching needs a safety design | **Open for shell** (finding 5). **Partly addressed** for analysis by the opt-in read-only parallel subagents (`1363dc3`). |
| (P2 plan, not listed as remaining) skip redundant metadata writes | **Open:** `meta.json` and `info.json` are written on every save (`session.go:162-168`). |

## Suggested follow-ups, in order

1. In the benchmark, A/B test `status_line` on against off (finding 1) and inspect the `first_event`→`first_text` gaps in
   `timings.json` (finding 2). Both answers come from data the harness already collects.
2. Make idle and request timeouts retryable when nothing has streamed, and revisit the 120 s idle default (finding 2).
3. Fix the response-discard race and the Messages nil-builder panic (findings 8 and 10). Both are small and self-contained.
4. Give subagent workers their own effort and an honest cap on the Plan route (finding 3).
5. Skip unchanged "after" snapshots and cut git spawns (finding 4); then the still-open persistence items, with
   profiling at 1/8/32 MiB.
6. Give `scripts/bench/` its own module so `go vet ./...` and `go test ./...` pass again.

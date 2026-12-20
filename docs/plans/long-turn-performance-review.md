# Larik-rook: long-turn performance review and improvement plan

Status: review baseline and staged plan. The original review did not change runtime behavior. The first implementation
slice is now delivered; see [implementation status and validation](long-turn-performance-implementation.md) for what changed,
measured results, and intentionally deferred quality/parallelism decisions. Findings below describe the pre-change baseline.

Scope: the current working tree, including the new configuration UI. “Lari-hook” is interpreted as this larik-rook repository.
This is a source review plus isolated local measurements, **not** a diagnosis of a recorded production run. No personal
configuration, credentials, external provider requests, or external delegated agents were used.

## 1. Executive conclusion

There is no evidence yet that one local computation explains all long turns. The implementation has several different
ways to spend a long time, and currently does not measure them separately:

1. **Model/network waits can be very long or unbounded at the harness level.** Connection retries can run until cancelled.
2. **Snapshot cleanup delays completion and cancellation.** Returning the final model response still waits for undo work.
3. **Long streamed answers repeatedly refresh the entire active text.** Synchronous UI callbacks can slow stream ingestion.
4. **Large context and high reasoning effort increase remote work.** Current defaults favor capability over low latency.
5. **Growing transcripts are repeatedly read, serialized, hashed, and copied.** Measurable locally, but not a demonstrated
   minutes-long bottleneck at the measured sizes.
6. **The UI confuses session time with task time and hides stages.** A slow operation can look like endless “thinking.”

**Recommended order:** add timing and clear stage reporting; bound retry/cancellation behavior; fix streaming/UI hot paths;
then optimize context, persistence, and snapshots using the timings. Do not begin by rewriting the agent, disabling undo,
shortening every command timeout, or running arbitrary shell commands in parallel.

### Define the units first

- **Task / user turn:** one `Agent.Submit`, including all model calls, shell tools, compaction, retries and finalization.
- **Model step:** one iteration of `Agent.submit`; `Meta.Turn` counts these, not user messages.
- **Attempt:** one provider send within `Agent.call`; retries do not increase `Meta.Turn`.
- **Delegated turn:** an ACP/Claude `Send` may contain many internal model/tool steps that larik-rook does not control.

A task can legitimately include dozens of model steps. A retry limit, command timeout, and task deadline are different
controls and must be labeled accordingly.

## 2. Findings, prioritized

Priority indicates proposed delivery order, not a claim about the frequency of a problem in the user's sessions.

### P1 — Unbounded connection retries and no explicit request/idle/task budget

**Confirmed source behavior**

- `internal/agent/retry.go:125–161`: `request_max_retries` bounds status errors, but most retryable connection failures keep
  retrying until the caller cancels. Local connection refusal has a three-failure exception.
- Backoff reaches roughly 30 seconds per attempt (with jitter); total retry time is not bounded.
- `Agent.submit` bounds model-step count and known cost, not elapsed task time. The default allows 1,000 model steps.
- `internal/provider/responses.go`, `completions.go`, `anthropic.go`: sends use the supplied context; there is no configurable
  harness request deadline or stream-idle policy. SDK/transport behavior is not a substitute for a documented harness budget.
- UI/headless contexts are cancellation/signal based rather than carrying a task deadline.

**Why it matters:** a network outage, repeatedly broken stream, slow provider or still-open stalled connection can keep a
run alive much longer than a user expects. Reducing `request_max_retries` does not fix unbounded connection retries.

**Plan**

1. Add distinct, configurable per-request elapsed, stream-idle, retry-elapsed, connection-attempt and optional task budgets.
2. Use bounded retries with jitter, server `Retry-After` where available, and a remaining-time check before retrying.
3. Reset idle activity on relevant provider events, not only visible text: reasoning/tool events and transport heartbeats
   must not be mistaken for an absence of bytes. Track meaningful progress separately from transport liveness.
4. Preserve attempt identity and partial-output boundaries so a restarted stream does not silently concatenate duplicate
   text. Do not blindly replay delegated prompts after possible tool side effects; reconcile/resume or report the failure.
5. Show attempt count, elapsed retry time, next retry time, and a useful stop reason. No automatic retry of auth/quota errors.
6. Choose defaults from real traces; allow explicitly long runs. A short arbitrary timeout can break legitimate reasoning.

**Acceptance:** fake stalled/broken streams and network errors reach a documented bound; cancellation interrupts backoff;
non-text activity does not trigger a false idle timeout; a failed attempt never silently looks like a continued successful
stream; delegated retries do not repeat an operation without an explicit safe recovery policy.

### P1 — Undo snapshot work is on the completion/cancellation path

**Confirmed source behavior**

- `internal/agent/agent.go:156–176`: snapshot preparation overlaps the first API call, but the deferred cleanup always waits
  for preparation and then calls `Finish`, even after cancellation or a provider error.
- First model-tool execution waits for the snapshot gate; delegated execution waits before the agent starts at all.
- `internal/snapshots/snapshots.go:85–110`: each Git command gets a new 30-second background context, not the task context.
  This is **not** a 30-second bound on the whole snapshot operation.
- The private-repository lock at `snapshots.go:125–137` uses blocking `Flock` without cancellation/timeout. The separate
  workspace turn lock is nonblocking; these are different locks.
- Before/after commits perform multiple Git operations and inspect the workspace. Even unchanged tasks finalize a snapshot.

**Why it matters:** “the answer appeared but the run is still busy,” slow first tool execution, or Ctrl+C that seems not to
work may be undo preparation/finalization rather than model thinking.

**Local behavioral reproduction:** an already-cancelled submit with a synthetic 120 ms checkpoint and 80 ms finish returned
after approximately **202 ms**. This confirms the wait ordering; it does not measure Git's real-world latency.

**Plan**

1. Give checkpoint/finalization an explicit lifecycle context and aggregate time budget; use cancellable lock acquisition.
2. Reject already-cancelled submissions before starting new snapshot work.
3. Show `Preparing undo`, `Waiting for workspace lock`, and `Finalizing undo` stages with elapsed time.
4. Define safe failure semantics: report an incomplete/unavailable undo record rather than pretending it completed.
5. Optimize unchanged-tree commits and repeated scans only after benchmarking real workspace shapes. Preserve ignored-file
   behavior, large-file exclusions, concurrent-turn isolation, and the user's project Git repository/index.
6. Do not simply fire `Finish` into the background and start another task: that can mix edits across turns and corrupt undo
   ownership. Keep workspace ownership until finalization succeeds or a safe incomplete-state transition is recorded.

**Acceptance:** cancellation and lock contention have bounded tests; no stale locks/leaked workers; finalization state is
visible; undo never attributes a later task's edits to an earlier task.

### P1 — Stream-to-UI coupling does repeated whole-text work

**Confirmed source behavior**

- `internal/tui/tui.go:453–485`: every text delta, spinner tick and most other messages call layout/refresh.
- `tui.go:334–354`: refresh re-renders the entire active stream and calls `viewport.SetContent` on history plus active text.
  Completed block rendering is cached, but that does not eliminate active-stream wrapping or viewport content updates.
- `hook` calls `Program.Send` synchronously for each provider text chunk.
- In the pinned Bubble Tea v2.4.1, `Program.Send` sends through an unbuffered message channel. The producer can therefore
  wait for the UI event loop. ACP update callbacks are also invoked from its protocol reader.

**Why it matters:** long outputs and many tiny chunks cause CPU/allocation growth, reduce responsiveness, and can slow the
reader consuming the provider's stream. This is an actual coupling, not just a cosmetic animation problem.

**Plan**

1. Coalesce visible text on a bounded 30–60 ms cadence, flushing immediately on tool transitions, errors and completion.
2. Keep protocol parsing independent from rendering; use a bounded/coalescing text accumulator, not unbounded goroutines or
   an enormous message queue. Preserve text order and do not drop permission/tool/control events.
3. Skip viewport rebuilds on spinner/cursor ticks when visible content/size is unchanged.
4. Incrementally wrap active text or cache its completed lines; virtualize/window very large scrollback if needed.
5. Measure render duration and consumer lag; test Ctrl+C, typing, permissions, scrolling, resize and final flush under load.

**Acceptance:** a streamed 256 KiB fixture produces the exact same text without per-token whole-buffer reflow; p95 input
response below a provisional 100 ms local target; queue memory stays bounded and final/control events are never lost.

### P2 — Defaults/context policy can make remote work expensive

**Confirmed source behavior**

- `internal/config/config.go:70–76`: reasoning effort defaults to `high`, visible tool output to 40,000 characters, model-step
  limit to 1,000; `max_output_tokens` is unset by default.
- Direct API providers serialize/send current transcript items on each model request. Prompt caching helps, but does not
  make a large request free to construct, upload or process. Responses already sets a session cache key/header.
- Early compaction is opt-in; otherwise a failed context-overflow request can be followed by a summary call and another
  request. “Early compaction Off” is not “all compaction Off.”
- `Agent.compact` uses the same provider settings and retry path. A summary can therefore itself be slow/high effort.
- A failed threshold compaction is not given a fingerprint/cooldown policy; subsequent model iterations can try it again.

**Likely impact, not measured here:** model latency can dominate local milliseconds, especially for high reasoning,
large histories, repeated tool-output dumps, or extra summary calls. Provider/model-specific A/B evidence is required.

**Plan**

1. Offer explicit Fast / Balanced / Thorough presets through `/config`, with exact values, provider support and quality/cost
   tradeoffs shown before saving. Never silently change a running user's model or reduce task quality.
2. Compare medium vs high reasoning on representative tasks where supported. Anthropic/delegated modes have different
   controls; do not imply one common setting governs all of them.
3. Tune result excerpts: measure 8k–12k vs 40k characters, preserving full saved output and a clear path to it. Smaller
   excerpts can cause additional file-reading calls, so count those too.
4. Use an explicit latency-oriented context target below model capacity, not merely “compact when almost full.” Keep the
   actual model context window accurate; do not fake a smaller capability as a performance setting.
5. Add bounded summary budgets, failure cooldown keyed to context state, useful reduction targets and quality checks. Do
   not keep paying for repeated non-shrinking summaries of materially unchanged history.
6. Keep request-prefix/cache behavior stable where possible; measure input/cached tokens. Do not replace editable native
   transcripts with provider-managed conversation IDs without a separate compatibility/privacy design.
7. Compare a fresh session against an old session with the same task; test text and inline-image histories separately.

**Acceptance:** report wall time, successful completion, correctness tests, tokens/cost and extra tool calls for each preset;
compaction does not lose constraints/tool pairing; unchanged failing summaries do not loop without limit.

### P2 — Repeated transcript persistence scales with history size

**Confirmed source behavior**

- `internal/session/session.go:147–177`: every successful model step pretty-serializes and writes the full transcript,
  hashes it, then reads/copies it again for `transcript.last_good.json`; small metadata files are written as well.
- `AdoptEdit` reads/hashes the file even when unchanged. Direct API steps call it before the request and after tools.
- Work is proportional to total transcript size rather than just the newly appended step; inline images amplify bytes.
- Current session writes use rename-based atomic replacement; they do not call fsync. Do not attribute a measured delay to
  fsync when this code does not perform it.

**Measurement:** approximately 1.1 ms / 4.3 ms / 33.3 ms per no-edit maintenance cycle for nominal 128 KiB / 1 MiB / 8 MiB
fixtures. The 8 MiB fixture allocates approximately 49 MiB per cycle. This is worth improving but does not, by itself,
explain minutes per step on this machine.

**Plan**

1. Reuse the serialized bytes from Save for recovery-copy writes rather than rereading them.
2. Avoid redundant metadata writes when unchanged and preserve precise accepted/edit-pending semantics.
3. Prototype an edit-detection fast path (file identity/mtime/size plus appropriate full-content verification). Metadata or
   notifications alone must not miss same-size/rapid/atomic transcript edits or weaken edit recovery.
4. Measure compact vs indented JSON, then decide explicitly how much human-editability to preserve.
5. Only consider append journals/background batching if profiles justify the added recovery/concurrency complexity.

**Acceptance:** no regression in edit adoption, invalid-edit recovery, pending edits across restart, session locks or
interruption persistence; demonstrate reduced allocations/I/O at 1/8/32 MiB, not just a faster tiny fixture.

### P2 — Repeated string concatenation and full output readback

**Confirmed source behavior**

- `internal/provider/completions.go:126–145`: text/refusal/tool arguments repeatedly use string concatenation per delta.
- `internal/provider/anthropic.go:150–160`: text/thinking accumulation similarly copies growing strings; ACP uses `p.cur +=`.
- `internal/agent/bash.go:70–71`: even when showing a 40k excerpt, a finished command can read back the whole saved file,
  up to 32 MiB. The overflow-tail writer also reallocates/copies its tail repeatedly after the output cap.

**Plan:** use amortized-growth builders per relevant stream/block/call; keep ordering and protocol JSON unchanged. Read only
needed output ranges for excerpts and use a bounded ring for overflow tails. Preserve full-output caps, actual saved/lost
byte counts, UTF-8 behavior, command exit information and process-group cancellation. Profile login-shell startup separately
before proposing any change to `bash -lc` compatibility.

**Acceptance:** allocation/time growth is approximately linear in streamed bytes, with tests for many tiny chunks, multiple
tool calls, thinking/signature blocks, noisy output above 32 MiB, and identical displayed excerpts/exit results.

### P2 — Missing stage/progress information makes long runs hard to understand

**Confirmed source behavior**

- `Agent.StatusLine` and `tui.meter` use `time.Since(Meta.T0)`: this is **session age**, including previous tasks/idle time,
  not the duration of the current task.
- A tool start changes `m.act`; tool end does not explicitly transition it back to a provider-wait state. The UI can display
  the previous command's description while the next model call is actually running.
- Shell output is delivered at completion, not incrementally. High-reasoning provider activity may emit no visible text.
- Delegated permission requests wait for a user decision; that wait should be visible, not mistaken for model computation.
- `stream: false` intentionally buffers visible text, which can look slower without reducing network/generation work.

**Plan:** show task elapsed, current stage elapsed and last activity separately from optional session age. Distinguish
waiting for provider, receiving response, running command, awaiting approval, retrying, compacting, saving, and undo
finalization. Add a bounded live output tail or periodic command heartbeat. Show only activity metadata, not private model
reasoning. Keep approval decisions explicit; never auto-approve for performance.

**Acceptance:** simulated delays in every stage are correctly labeled; time spent idle before a task is not shown as task
runtime; a long quiet command/provider request remains cancellable and understandable.

### P3 — Sequential tools limit throughput, but blind parallelism is unsafe

`Agent.submit:300–309` executes returned tool calls in order although Responses advertises `parallel_tool_calls: true`.
Four independent 10-second commands therefore take roughly their sum, not their maximum. However, the single bash tool can
edit shared files, operate Git or launch dependent commands; independence cannot safely be inferred from arbitrary text.

**Plan:** first measure the distribution of multiple calls and dependencies. Consider explicit independent/read-only
batches or better model guidance, with bounded concurrency and barriers; keep sequential execution as the safe default.
Do not change ordering merely because an API can return several calls in one response. This is not a reason to remove
sandboxing, approval waits or undo ownership rules.

## 3. Local measurement record

Environment: macOS arm64, Apple M3, current Go toolchain; warm local filesystem, synthetic data, two short benchmark runs.
No real model latency, remote storage, terminal emulator or actual Git workload was benchmarked.

| Fixture / operation | Observed time per operation | Approximate allocation |
| --- | --- | --- |
| Transcript cycle, nominal 128 KiB | 1.07–1.12 ms | 0.69 MiB |
| Transcript cycle, nominal 1 MiB | 4.30–4.36 ms | 5.7 MiB |
| Transcript cycle, nominal 8 MiB | 33.27–33.31 ms | 49.3 MiB |
| Viewport refresh, active text 4 KiB | 0.517–0.518 ms | 0.14 MiB |
| Viewport refresh, active text 64 KiB | 3.217–3.219 ms | 1.2 MiB |
| Viewport refresh, active text 256 KiB | 11.88–11.90 ms | 5.0 MiB |
| Already-cancelled Submit with synthetic checkpoint/finalization | ~202 ms | Not measured |

Methodology:

- Transcript cycle: two unchanged `AdoptEdit` calls, `Save`, then `MarkGood`, on the same fixture. Text was repeated ordinary
  lines, stored as one valid raw JSON item; escaping/formatting makes file sizes slightly larger than nominal text labels.
  This isolates local no-edit maintenance, not a complete agent step or durability-to-physical-media latency.
- Viewport: `model.refresh` at width 100, fixed history of 2,000 short lines, prefilled active text at the indicated sizes,
  with an already-initialized viewport. This excludes actual terminal rendering and other Update/View work.
- Cancellation fixture: a fake snapshotter sleeps 120 ms in Checkpoint and 80 ms in Finish. Context is cancelled before
  Submit. This is a behavioral demonstration, not a real Git benchmark.
- Temporary benchmark/test sources were removed after execution; no instrumentation or performance fixes were installed.
  Raw local outputs were retained as session artifacts named `performance-review-benchmarks.txt` and
  `performance-review-cancellation.txt`.

Do not turn these microbenchmarks into a promised production speedup. For example, 33 ms of storage maintenance cannot be
credited with explaining or removing a two-minute provider wait.

## 4. Measurement-first implementation sequence

### Phase A — Baseline and attribution (small, first delivery)

Add monotonic, content-free spans with task/step/attempt IDs:

- Request preparation, auth refresh, request dispatch, first byte/event, first visible text, stream completion.
- Retry delays/count/reasons; tool duration/output bytes/exit; permission wait; compaction duration/size reduction.
- Snapshot preparation/gate wait/lock wait/finalization; transcript checks/serialization/save/recovery-copy.
- UI refresh duration, coalesced chunk count and UI lag; task start, final-response availability and task completion.

Report p50/p95 and one per-task critical-path breakdown in debug mode. Snapshot preparation can overlap the API call:
do **not** simply add every span and call that wall time. Separate blocked/inclusive spans from exclusive critical-path time.
Do not record prompt bodies, keys, auth headers, raw commands/results or model reasoning in a new timing log. Bound memory,
file size and retention; keep normal mode low-overhead and disabled tracing cheap.

Collect at least these comparisons: TUI vs headless; fresh vs long session; direct API vs ACP/Claude; small vs large workspace;
text vs image history; normal vs flaky provider; read-only vs editing task. Real paid runs need user approval.

**Exit criterion:** a slow task can be attributed to provider, tools, approvals, retries, snapshots, compaction, local I/O or UI
without guessing from a spinner or session-age counter.

### Phase B — Bound waits and expose stages

Implement the P1 retry/request/cancellation changes and stage UI. Extend snapshot interfaces with lifecycle contexts and
aggregate deadlines. Test partial response failures and delegation separately. Keep budgets distinct from arbitrary tool
or model-step limits. Carry any new settings through strict config validation, metadata, `/config`, save timing and docs.

### Phase C — Reduce repeated streaming work

Coalesce UI text, decouple readers, skip unchanged refreshes, replace growing-string concatenations and unnecessary output
readback. Add permanent benchmarks matching the review fixtures and correctness tests under cancellation/resize/backpressure.

### Phase D — Context and quality tuning

Add explicit performance presets and context/output policies; run a reproducible A/B workload with quality/cost checks.
Add compaction failure cooldown and summary budgets. Do not automatically change existing session behavior without consent.

### Phase E — Storage/snapshot optimization, then optional parallelism

Apply byte reuse/edit-check improvements with recovery tests. Benchmark workspace snapshots across 1k/10k/100k files,
ignored trees, large files, unchanged turns, lock contention and Git timeout. Optimize no-change cases safely. Only then
consider independent tool batches if traces show material benefit and dependencies can be represented safely.

## 5. Regression and success criteria

Provisional engineering targets, to validate against Phase A baselines rather than advertise as guaranteed speedups:

- A stalled request/network retry sequence always obeys its configured budget and reports why it stopped.
- Direct-provider cancellation reacts promptly; a provisional target is <1 second for UI acknowledgement. Task cleanup has
  a separately documented bound. ACP/Claude currently have deliberate ~5-second cancellation grace periods, and process
  shutdown/snapshot cleanup can add time; do not promise an unsupported universal one-second full exit.
- Final text becoming available and task completion/finalization are visible as different events when necessary.
- p95 local keyboard/interrupt handling stays below 100 ms on large streaming fixtures; no lost/duplicated text or controls.
- Target at least a 50% allocation reduction on the measured large transcript/stream fixtures, without recovery regressions;
  choose final performance thresholds after stable repeated baselines. Faster storage must retain existing edit semantics.
- Completion/quality tests, tool-call/result pairing, sandbox/env limits, permissions, undo ownership, session locks, atomic
  writes, resume/fork behavior, and image interoperability remain correct.
- Benchmarks cover first call vs warm call, tiny vs long streams, 1/8/32 MiB transcripts, stalled/partial streams and repeated
  compaction failure. Run `go test ./...`, `go test -race ./...`, `go vet ./...`, plus relevant benchmarks/profiles.
- Every new public setting is available in `/config` with clear units, examples, defaults and apply timing; no secret-bearing
  payloads enter timing diagnostics.

## 6. Safe experiments available before implementation

These are optional user experiments using existing settings, **not changes made by this review**:

1. Record the running provider/model, whether it is delegated, approximate context size, retry messages and the exact stage
   where it stalls. Distinguish “late first text,” “many tools,” and “late completion after final text.”
2. Keep progressive display On for feedback; this affects presentation, not model generation speed.
3. Where supported, compare medium vs high reasoning on the same representative task after the required restart. Compare
   task correctness and total steps, not just time to first text.
4. Try a smaller tool-output excerpt with full output files retained; check whether extra follow-up reads negate the gain.
5. For very large direct-model sessions, try explicit early compaction with an appropriate threshold/recent-context reserve,
   or compare against a fresh session. Compaction itself costs a request and can lose useful detail if set too aggressively.
6. Use a sensible model-step cap as a runaway-work guard, not as a claim of faster successful completion. The default shell
   timeout is not a hard task deadline; individual model tool requests can currently choose up to 86,400 seconds.
7. Do not disable sandboxing/undo, auto-allow permissions, delete recovery files, or reduce the recorded model capacity as a
   performance shortcut. Do not assume larik-rook's compaction/reasoning/tool settings control a delegated agent's own loop.

## 7. Immediate implementation recommendation

Start with **Phase A plus the bounded-retry and snapshot-cancellation work in Phase B**. In parallel, take the relatively
contained UI coalescing/string-builder improvements from Phase C. Use the resulting trace from an actual slow task to
choose between provider/context tuning and further local storage/snapshot work. This delivers predictable behavior and
explainable latency before risking changes to task quality or file-safety guarantees.

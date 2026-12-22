# Long-turn performance: first implementation slice

Status: implemented in the working tree. This delivers the main Phase A/B/C changes, the failed-compaction cooldown from
Phase D, and byte reuse/output excerpt improvements. It does not claim every exploratory item in the review is finished.
No real model workload was run and no personal settings were modified.

Follow-up validation now includes [18 passing CLI integration scenarios](../testing/diagnostics-test-results.md). These
uncovered and fixed premature-stream false success in the Completions/Messages adapters; a reusable credential-free
runner is available at `scripts/test-diagnostics.py`.

## Delivered

### Predictable waits and safe cancellation

- Configurable direct-model request deadline (600 s), stream-idle limit (120 s), finite connection retries (4), elapsed retry
  budget after the first failure (120 s), optional task deadline (Off), and undo lifecycle budget (30 s by default).
- Every control is represented in strict config validation and `/config`'s **Performance & diagnostics** section, with units,
  examples, explicit Off actions for optional deadlines, and next-task application.
- Request/idle limits do not pretend to control delegated agents' own loops. The optional task context does cancel those
  turns, including permission waits; existing delegated cancellation grace remains.
- Heartbeat/non-text traffic resets idle activity through supported SDK middleware without replacing or weakening SDK
  credential transport protections. Parsed event and first-byte timing remain distinct.
- Retry counts and elapsed time are bounded; server retry hints never cause an early retry or exceed the remaining budget.
  Neither a partially streamed response nor a delegated prompt is automatically replayed.
- Already-cancelled submissions start no snapshot or provider work. Snapshot interfaces accept lifecycle contexts; aggregate
  budgets cover private repository lock waits and Git commands. Cancelled Git process groups are reaped before newly created
  private lockfiles are cleaned up. Pre-existing locks and the user's repository/index are not modified by cleanup.
- Undo completion remains synchronous and workspace ownership is retained through a bounded finalization attempt. A cancelled
  or failed finalization never becomes a completed undo entry. This intentionally permits bounded cleanup after cancellation.
- Shell pipe-drain waits are bounded, process-group cancellation remains, and already-cancelled commands are not started.

### Stage visibility and timing attribution

- Activity stages distinguish task start, undo preparation/finalization, provider wait, response receive, running command,
  approval wait, retry, compaction and transcript save. Stale previous-task stage updates are ignored.
- Running UI time is task age, not time since the session was created. The idle meter/status explicitly identifies session
  age. Stage elapsed/quiet information remains available while a command/provider produces no visible text.
- Optional `debug_timings` writes the last task's private `timings.json`, capped at 512 detailed spans plus allowlisted totals.
  IDs distinguish task/model step/logical call/attempt, including a compaction call and a normal call in the same step.
- Timing output contains no prompts, commands/results, credentials, raw errors or model reasoning. It records phase offsets,
  durations, outcomes and request/UI byte counts. Overlapping spans are labeled inclusive, not falsely summed into wall time.
- Both TUI and headless mode show a diagnostic timing summary when enabled. No unbounded tracing queue or history is added.

### Less repeated work

- Token-sized text callbacks coalesce into ~40 ms batches. One batch may be in flight and one pending (64 KiB each), with
  bounded backpressure, rune-safe batch boundaries and explicit flushes before tool/control/final completion events.
- Spinner/cursor/input events no longer rebuild unchanged viewport content. Changed-content wrapping still uses the existing
  renderer; this slice reduces frequency rather than claiming a rewritten incremental layout algorithm.
- Completion text/refusals/function fragments, Anthropic text/thinking blocks and ACP text use amortized string builders.
- Recovery-copy writes reuse exactly the serialized bytes just saved, instead of rereading a full transcript. The extra buffer
  is dropped after MarkGood, and pending-edit recovery semantics remain intact.
- Tool output excerpts read only required file ranges. Overflow output tails use a bounded ring instead of allocating/copying
  a tail on every dropped chunk. Full-output caps, excerpt formatting, exit status and lost-byte counts are preserved.
- Failed early compaction gets a three-model-step cooldown unless context grows materially (10% or 4k estimated tokens,
  whichever is larger). Actual overflow recovery is never blocked by that cooldown. No reasoning/model defaults were lowered.

## Validation

Automated coverage includes:

- Connection/status retry counts, elapsed retry budget, Retry-After handling, no replay after partial text/delegation.
- Request/task deadlines, silent-stream timeouts, synthetic non-text activity, actual loopback SSE comments/heartbeat bytes.
- Already-cancelled task behavior, joined checkpoint cancellation, bounded private lock waits, cancelled finalization,
  reaped worker groups, new lock cleanup and preservation of pre-existing locks.
- Timing privacy, bounded concurrent recording, allowlisted phase names, request identity and disabled diagnostics.
- Coalesced text exactness/rune safety/order, bounded buffer memory, cancellation-unblocking, task-vs-session clocks and stale
  stage rejection; large fragmented streams preserve assistant text and sorted tool-call arguments.
- Output range excerpts compared against the original full logical-output implementation over varying tail/excerpt sizes.
- Recovery-copy byte identity and buffer release, failed compaction cooldown/overflow override, startup validation and live
  config application/provenance. Existing undo, session, provider, sandbox, permission and TUI tests remain enabled.

Validation commands: `go test ./...`, `go test -race ./...`, `go vet ./...`, build `bin/larik-rook`, and the permanent benchmarks:

```sh
go test ./internal/session ./internal/tui -run '^$' \
  -bench '^(BenchmarkSessionCycle|BenchmarkStreamRefresh)$' -benchtime=200ms -count=2
```

Interactive terminal smoke testing is still not claimed: the earlier PTY allocation failure in this environment has not
been worked around. Tests drive the UI models directly. No real ChatGPT/API login, paid inference, or external MCP tool was
invoked for performance validation.

## Measured local results

Same synthetic fixture shapes as the review, Apple M3/macOS arm64, warm local filesystem. Raw after-results are retained in
[long-turn-performance-after.txt](long-turn-performance-after.txt); baseline is
[long-turn-performance-baseline.txt](long-turn-performance-baseline.txt).

| Operation | Before | After | Interpretation |
| --- | --- | --- | --- |
| 8 MiB transcript cycle | ~33.3 ms, 49.3 MiB allocated | ~32.1–32.5 ms, 38.5–39.7 MiB allocated | About 19–22% less allocation; modest elapsed improvement, not a minutes-long speedup. |
| Unchanged 256 KiB active-stream refresh | ~11.9 ms, ~5 MiB allocated | Fast unchanged-content check, 0 allocation | Avoids unnecessary reflow on idle/spinner events. This is a no-change microbenchmark, not overall rendering speed. |
| Changed 256 KiB active-stream refresh | ~11.9 ms | ~11.7 ms | Roughly unchanged per changed frame; batching reduces how often it is performed. |

The review's provisional 50% allocation-reduction target is **not met by transcript byte reuse alone**. Further persistence
work needs profiling and correctness review. No production wall-time or task-quality speedup is asserted from these tests.

## Deliberately remaining

- Collect user-approved representative real-task traces and latency/quality/cost comparisons. There is no fabricated p50/p95
  of production tasks and no automatic causal verdict based only on a spinner or aggregate inclusive span totals.
- Fast/Balanced/Thorough model/reasoning presets, latency-oriented context thresholds, distinct summary budgets, or automatic
  quality tradeoffs need workload evidence and explicit user choice.
- True incremental active-text wrapping/scrollback virtualization, filesystem edit fast paths, compact JSON/journaling,
  unchanged-tree snapshot optimization and larger-workspace profiling remain follow-ups, not silent format/undo changes.
- Arbitrary shell commands are still sequential. Any independent tool batching needs explicit dependencies and a separate
  safety design; no permissions, sandbox rules or undo ownership were relaxed for throughput.

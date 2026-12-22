# larik-rook vs opencode on gpt-6-luna

Status: first real-model, head-to-head run (2026-12-21). larik-rook at `1363dc3`, opencode v2.6.3, model
`gpt-6-luna` on both through the same ChatGPT plan sign-in, reasoning effort **medium** on both. The code review that goes
with this run is in [larik-rook-review.md](larik-rook-review.md). The summarized data is in
[opencode-comparison.json](opencode-comparison.json); the harness is [`scripts/bench/bench.py`](../../scripts/bench/bench.py).

## 1. Conclusion

- **larik-rook completed the same work in about half the wall time.** Median over all 18 runs: **15.0 s vs 27.5 s**. It was
  faster on 5 of 6 tasks. opencode was faster on the debugging task (median 21.1 s vs 25.0 s).
- **Both passed 18/18.** These tasks are too easy to separate the tools on quality. The difference is speed and cost, not
  correctness.
- **larik-rook's own overhead is almost nothing.** The model requests take 95–98% of its wall time. Process startup is
  ~18 ms, overhead outside the task is ~25 ms, and undo finalization is ~80 ms. opencode spends **~2.2 s before its first
  model step** (standalone server start, config, file watchers).
- **larik-rook mostly wins by asking the model for less:** fewer tool calls on every task, and on Q&A, test fixing and
  read-heavy tasks ~3–4× fewer input tokens. Its system prompt is much smaller (t1 input: 2.1k vs 20.1k tokens).
- **Memory:** larik-rook peaks at ~24 MB of its own footprint; opencode's main process uses 48 MB, and its process tree
  reaches ~420 MB RSS (vs ≤ 96 MB for larik-rook including `go test` children).
- **Where larik-rook can improve, since model time dominates:** the debugging task (t5) used *more* input tokens and steps
  than opencode (19.3k vs 11.4k tokens, 7 vs 5 requests). The review's top finding — a separate `[harness]` user message after
  every tool round — was tested in §7. It adds no steps, but on t5 it went with slower, wordier
  requests (median 29.3 s on vs 18.9 s off). With only 3 runs per arm, this needs confirming before changing a default.

## 2. Setup

| | larik-rook | opencode |
| --- | --- | --- |
| Command | `bin/larik-rook --provider openai --model gpt-6-luna -p …` | `opencode run --standalone --model openai/gpt-6-luna#medium --format json --auto --archived …` |
| Effort | `reasoning_effort: medium` (temporary config swap, restored byte-for-byte) | `#medium` variant in the model string |
| Extra context | Its own defaults (sandbox `project`, subagents on, `~/.larik-rook/skills`) | `OPENCODE_DISABLE_CLAUDE_CODE=1`, `OPENCODE_DISABLE_AUTOUPDATE=1` |

- **Fixture:** a small 6-package Go CLI (`scripts/bench/testdata/fixture`). Each run gets a fresh copy with its own `git init`.
- **Tasks:** t1 explain a function, t2 fix a failing test, t3 add a CLI flag plus a test, t4 rename a field repo-wide,
  t5 fix a panic from its stack trace, t6 write an architecture summary.
- **Checks:** each task has an automated check, with hidden tests for t5. `bench.py selftest` confirms every check fails
  on the untouched fixture and passes on a reference fix.
- **Runs:** 3 per task per tool, alternating which tool goes first, run one at a time with a 30 s cooldown and a 10 min cap.
  Same machine.

## 3. Results

Medians over 3 runs, except Wall, which shows median / min / max.

| Task | Tool | Pass | Wall s | Model reqs | Tool calls | In tok | Out tok | Peak RSS MB | Footprint MB |
| --- | --- | ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| t1 Q&A | larik-rook | 3/3 | **5.6** / 5.3 / 5.9 | 2 | 1 | 2,128 | 196 | 49 | 24 |
| t1 Q&A | opencode | 3/3 | 10.8 / 7.3 / 11.5 | 3 | 3 | 20,142 | 209 | 417 | 48 |
| t2 fix test | larik-rook | 3/3 | **12.6** / 9.9 / 13.5 | 4 | 3 | 6,381 | 244 | 95 | 24 |
| t2 fix test | opencode | 3/3 | 27.4 / 20.0 / 27.7 | 6 | 7 | 21,007 | 517 | 425 | 48 |
| t3 feature | larik-rook | 3/3 | **31.5** / 26.4 / 33.0 | 7 | 6 | 12,937 | 1,162 | 96 | 25 |
| t3 feature | opencode | 3/3 | 35.8 / 34.1 / 36.5 | 8 | 10 | 11,867 | 816 | 435 | 48 |
| t4 rename | larik-rook | 3/3 | **16.9** / 14.6 / 24.3 | 7 | 5 | 13,092 | 409 | 94 | 24 |
| t4 rename | opencode | 3/3 | 26.5 / 21.8 / 31.2 | 6 | 8 | 12,180 | 696 | 408 | 48 |
| t5 debug | larik-rook | 3/3 | 25.0 / 22.7 / 31.2 | 7 | 6 | 19,259 | 579 | 95 | 24 |
| t5 debug | opencode | 3/3 | **21.1** / 16.4 / 64.2 | 5 | 8 | 11,376 | 442 | 430 | 48 |
| t6 read-heavy | larik-rook | 3/3 | **14.0** / 13.3 / 15.5 | 3 | 3 | 5,627 | 513 | 50 | 24 |
| t6 read-heavy | opencode | 3/3 | 39.2 / 32.5 / 61.0 | 5 | 13 | 22,584 | 677 | 426 | 48 |
| **All** | larik-rook | **18/18** | **15.0** / 5.3 / 33.0 | | | | | | |
| **All** | opencode | **18/18** | 27.5 / 7.3 / 64.2 | | | | | | |

Startup, measured with 10 cold invocations: `larik-rook --help` median **18 ms**, `opencode --version` median **39 ms**. Neither
includes opencode's server boot, which is part of the ~2.2 s before its first model step.

### Where the time goes

**larik-rook**, from its `timings.json`, medians in ms:

| Task | Model requests | Tool execution | Undo finalization | Outside the task |
| --- | ---: | ---: | ---: | ---: |
| t1 | 5,433 | 38 | 79 | 26 |
| t2 | 11,248 | 1,243 | 83 | 25 |
| t3 | 30,052 | 1,341 | 81 | 26 |
| t4 | 15,767 | 1,051 | 81 | 25 |
| t5 | 23,716 | 1,161 | 84 | 25 |
| t6 | 13,754 | 121 | 67 | 25 |

Tool time is mostly `go test` and `go build`. Harness overhead is about 0.1 s per task; the rest is waiting on the model.

**opencode**, from its JSON event timestamps:
- **Before the first step:** ~2.2–2.5 s in typical runs.
- **Between steps:** the gaps (tools plus waiting for the next model response) add 5–17 s per task. The events don't
  separate model wait from harness work, so this can't be split further.
- **Two slow runs:** t5 run 3 (64.2 s) and t6 run 3 (61.0 s). Both waited 36.7 s and 15.9 s before their first model step,
  which looks like slow provider responses rather than a harness problem. Without them, opencode's t5 is still faster than
  larik-rook's (median of the other two runs: 18.8 s).

## 4. Why the numbers differ

1. **Prompt size.** opencode's base prompt and tool schemas cost ~18k extra input tokens per request, even with your Claude
   files disabled. On short tasks this dominates. On longer tasks (t3–t5) the gap closes, because the conversation history
   outweighs the fixed prompt.
2. **Number of steps.** opencode makes more tool calls on every task (on t6, 13 vs 3: it reads files one by one). larik-rook
   reads in batches through bash or read-only subagents. Every extra step costs a full round trip to the model.
3. **Fixed startup.** opencode spends ~2.2 s per run before its first model step. In the TUI this is paid once; in scripts
   and CI it is paid every run.
4. **t5 is the exception.** larik-rook took 7 steps where opencode took 5, and carried more context (19.3k vs 11.4k input
   tokens). The per-step `[harness]` turn-meter message (review finding 1) is the leading suspect, but this run didn't isolate
   it. See §5.

## 5. Recommended larik-rook work, ranked by impact

Since larik-rook's harness overhead is already near zero, the remaining wall-time gains come from fewer model steps and
smaller requests.

1. **The `[harness]` status message (review finding 1): tested in §7, partly supported.** It doesn't add steps, but on t5
   it went with slower, wordier requests. Next: a 10-run t5-only A/B. If that holds, fold the meter into the tool result
   instead of a separate user message, or default `status_line` to off for `-p`.
2. **Make stream-idle and request timeouts retryable before any output (review finding 2).** No run in this benchmark hit
   them, but a long silent reasoning phase can still fail a whole run. Opencode's 36.7 s first step shows such waits
   happen on this backend.
3. **Lower the default reasoning effort, or add presets.** The default is still `high`; this benchmark used `medium`. All
   tasks passed at medium, so a cheaper default (or a `fast` preset) would likely make out-of-the-box runs faster.
4. **Subagent output cap on the ChatGPT route (review finding 3).** Not visible in this benchmark, since t6 finished in 3
   requests. It matters on larger read-heavy tasks.
5. **Everything else in the review (findings 4–12)** costs ≤ 0.1 s per task here and should wait until a larger-workspace
   benchmark shows a need.

## 6. Limits of this run

- **Small sample.** 3 runs per cell, one machine, one model, one day. Treat differences under ~25% as noise, especially
  on t3 and t5.
- **Easy tasks.** All 36 runs passed, so this says nothing about quality on hard tasks. A harder suite (multi-file
  refactors, ambiguous bugs) is the next step for a quality comparison.
- **opencode's effort is unverified.** `#medium` follows opencode's documented `provider/model#variant` syntax, but the
  debug logs don't show the effort that was sent. Neither tool reported reasoning tokens on this route.
- **Standalone mode.** opencode ran with `--standalone` (a private server per run) so its state stayed isolated. Its default
  background service would likely remove part of the ~2.2 s startup on repeated runs.
- **TTFT isn't comparable**, so it's left out above. opencode streams a short preamble before using tools, while
  larik-rook's first text is usually the final answer. The raw values are in the JSON.
- **RSS counts the whole process tree**, including `go` children. The footprint column is the main process alone.

## 7. Follow-up: `status_line` on vs off (larik-rook only)

Review finding 1 suspected that the separate `[harness]` user message after every tool round makes the reasoning model
redo its thinking, costing extra steps. Test setup:
- 18 runs: t3–t5, 3 runs per arm, the same binary (`1363dc3`), arms alternated, `reasoning_effort: medium`.
- The switch was confirmed in the transcripts: with it on, the `[harness]` message appeared once per model request;
  with it off, it never appeared.
- Data: [status-line-ab.json](status-line-ab.json).

| Task | Arm | Pass | Wall s (median / min / max) | Model reqs (each run) | In tok (median) | Out tok (median) |
| --- | --- | ---: | --- | --- | ---: | ---: |
| t3 feature | on | 3/3 | 33.1 / 26.2 / 38.5 | 7, 5, 8 | 17,108 | 1,174 |
| t3 feature | off | 3/3 | 31.0 / 27.8 / 33.2 | 8, 7, 6 | 12,654 | 1,180 |
| t4 rename | on | 3/3 | 13.6 / 7.7 / 46.3* | 3, 5, 6 | 11,476 | 315 |
| t4 rename | off | 3/3 | 14.6 / 13.6 / 15.2 | 5, 4, 5 | 9,920 | 349 |
| t5 debug | on | 3/3 | 29.3 / 22.7 / 31.6 | 6, 5, 4 | 14,006 | 826 |
| t5 debug | off | 3/3 | **18.9** / 18.4 / 19.7 | 5, 4, 5 | 11,486 | 557 |

\* 32.5 s of that run was waiting for the provider's first bytes: provider latency, not harness work.

**Reading:**
- **No extra steps.** The median was 5 model requests in both arms, so the "re-derives reasoning every step" theory
  isn't supported in its strong form.
- **t5 is the one consistent gap.** Every run with it off (18.4–19.7 s) beat every run with it on (22.7–31.6 s), and
  produced ~30% fewer output tokens, with about the same request count. This fits slower, longer reasoning per request
  when the extra user message is present, but 3 runs per arm can't rule out chance.
- **t3 and t4 show no meaningful difference.** The medians are within ~7%, which is noise at this sample size.
- **Cost:** with it on, input tokens are higher (the meter text is carried in every later request), but the medians over all
  9 runs are nearly equal (11,527 vs 11,486).

**Verdict: inconclusive, leaning toward a real but task-specific cost.** Before changing defaults, run 10 per arm on t5.
If the gap holds, fold the meter into the last tool result instead of sending it as a separate user message, or default
`status_line` to off for `-p` runs.

## Reproduce

```bash
go build -o bin/larik-rook ./cmd/larik-rook
python3 scripts/bench/bench.py selftest
python3 scripts/bench/bench.py run            # 36 real-model runs, ~35 min, uses plan quota
python3 scripts/bench/bench.py run --mode status-ab --tasks t3,t4,t5   # §7, larik-rook only
python3 scripts/bench/bench.py summarize scripts/bench/results/<stamp>
```

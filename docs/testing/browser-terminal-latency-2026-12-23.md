# macOS browser / terminal latency investigation — 2026-12-23

## Outcome

**The reported severe/intermittent slowdown is not yet reproduced in the full Desktop app.** A controlled native
fixture measured extra input-to-display latency with a busy browser page, but did not establish a safe production
fix. The proposed native geometry cache was removed after measurement showed the UI already skips unchanged
placements. A separate Metal synchronization experiment also showed no consistent latency benefit and was not
shipped. The remaining runtime changes reuse the browser's loading-status getter within one toolbar render and avoid a
duplicate composer-width recalculation (see the TUI follow-up below). Neither is claimed to fix the slowdown.

The source baseline was `266de0a`. Measurements used an Apple M3 (8 cores, 24 GB), macOS 27.0.1 (26A434),
Go 1.27.3, and a display reporting 60 Hz. Existing user applications were left running, so these are diagnostic
measurements, not statistically controlled performance claims.

## Method and isolation

A temporary copy of MyGo's `internal/inputlatency` harness was adapted to show the **same terminal plugin used by
Desktop** beside a WebKit view. The terminal ran a noninteractive `/bin/sh` fixture printing 400 rows followed by
`/bin/cat`; it did not source the user's interactive shell configuration. Its width stayed at 400 DIPs, whether or
not the browser was shown. Browser content was supplied with `LoadHTML`, used an ephemeral session, and fetched no
network resources. The fixture had a distinct application name. It did not start Larik Desktop, attach to existing
panes, or use the normal Larik configuration or browser session. The terminal library was explicitly pinned to its
already-cached local path, without downloading anything.

Cases:

- **None:** terminal with a placeholder in the browser's space.
- **Blank:** an essentially empty HTML document with a heading, not a Google page.
- **Static:** heading and 150 paragraphs, no JavaScript.
- **Busy:** static content plus CSS animation and a `requestAnimationFrame` loop doing approximately 3 ms of work
  and updating a heading on each callback.
- **Hidden:** the busy page remained loaded, but no WebView element placed it in the UI. This is not a closed page.

Each case ran three times per variant, alternating baseline/variant order between repetitions. Each run injected
8 warmup key events and 45 measured keys, with randomized 60–140 ms spacing. The existing harness traces the next
presented frame following each event and the drawable's actual display timestamp. It is an input-to-next-frame
proxy, **not an optical measurement of the echoed character's pixels**. All measured runs reported 45 events.
The 12 follow-up experiment runs and both sampled runs also explicitly verified the entire injected string in the
terminal's resulting text. No typing or scroll test was performed against a user's existing terminal.

## Initial geometry-cache comparison

Numbers below are medians of the three **run means**, in milliseconds, not pooled percentiles. “Cache” means the
now-removed native geometry cache, not the final working tree. This harness did not include Desktop's toolbar, so
it does not measure the separate loading-getter cleanup.

| Browser fixture | Baseline mean | Geometry-cache mean |
|---|---:|---:|
| None | 29.5 | 44.2 |
| Blank | 34.4 | 32.6 |
| Static | 33.6 | 32.5 |
| Busy | 42.0 | 41.3 |
| Busy, hidden | 28.7 | 28.9 |

**There is no defensible measured win for the cache.** In particular, the large variation even in the no-browser
control cannot be caused by a cache that was never used. Across its six runs the no-browser control's mean ranged
from 27.2 to 47.0 ms. A single before/after pair would have been misleading.

Instrumented native placement ran **once per visible-browser process**, with one geometry application, and zero
times in the no-browser/hidden fixtures. `ui/window.go` already filters unchanged placements before calling the
native backend. That invalidates the earlier hypothesis that ordinary terminal typing repeatedly reapplies the
browser's native geometry. It does not exclude placement costs during actual resizing or overlay changes.

## Presentation experiment and native profiles

The Metal renderer synchronizes frames containing browser holes with Core Animation. A temporary experiment
synchronized changes to the hole/clip layout rather than every frame containing a stationary hole. It remained
outside the production tree.

| Browser fixture | Baseline mean | Experimental mean |
|---|---:|---:|
| Static | 32.9 | 35.1 |
| Busy | 41.9 | 40.5 |

The experiment eliminated the harness's “presented but not shown” frames in these runs, but **did not consistently
reduce input latency**. The busy experimental means were 40.5, 56.9, and 39.9 ms, illustrating the variability.
Those replaced frames are not equivalent to dropped keystrokes. This is insufficient evidence for changing
production synchronization, especially without resize, visibility, clipping, pending-frame failure, stacking,
and backing-scale regression tests.

Two separate 100-event busy-page runs were sampled with `/usr/bin/sample` for three seconds each. Both verified
the terminal input. The baseline's mean was 41.0 ms; the experiment's was 40.4 ms. Profiling can perturb timing,
so these runs were not included in the comparison tables.

- Baseline median keyboard queue time was about **0.04 ms**, and handling about **0.25 ms**, in the 12-run follow-up.
- Baseline median main-thread drawable wait was about **0.03 ms per frame** for the busy fixture, with **0% over
  4 ms**. These measurements do not show a large main-thread wait for Metal drawables.
- Most measured busy-case delay was after presentation, approximately **41 ms to display** in the baseline. That
  includes compositor/display scheduling; it does not prove WebKit or Core Animation alone caused the user's lag.
- The baseline CPU sample spent most main-thread samples waiting in the AppKit event loop. Its event-loop wait
  branch accounted for 1,760 of 1,866 main-thread samples; some other samples were in Core Animation commits.
  This did not show a continuously busy or severely blocked application main thread in this synthetic case.

## Evidence and reproduction

Tracked evidence is under [`data/browser-latency-2026-12-23/`](data/browser-latency-2026-12-23/):

- `results.json`: all 30 initial runs, with stdout, errors, wall time and parent-process child CPU accounting.
- `experiment-results.json`: all 12 follow-up runs, including terminal-input verification.
- `fixture.patch`: the exact terminal/browser adaptation and temporary native placement counters.
- `sync-experiment.patch`: the unshipped synchronization experiment, **for investigation only**.

The original temporary artifacts, including binaries, driver scripts, and native sample reports, are at
`/tmp/larik-browser-bench.i1bKeT/` on the test machine. They are not durable and may be deleted by OS cleanup.
The `/tmp/larik-browser-perf` binary was rebuilt after removal of the redundant cache; no experimental synchronization
change is included.

To reproduce the baseline fixture on macOS from this revision, work in a temporary copy, not the live dependency:

```bash
root="$PWD"
work="$(mktemp -d /tmp/larik-browser-repro.XXXXXX)"
cp -R third_party/mygo "$work/mygo"
cd "$work/mygo"
patch -p1 < "$root/docs/testing/data/browser-latency-2026-12-23/fixture.patch"
go build -o "$work/latency" ./internal/inputlatency
# Set this to the existing local library; do not trigger a download during measurement.
export MYGO_GHOSTTY_VT=/absolute/path/to/libghostty-vt.dylib
LARIK_BENCH_PAGE=busy "$work/latency" -run type -events 45 -warmup 8
```

Use `none`, `blank`, `static`, `busy`, or `hidden` for `LARIK_BENCH_PAGE`. Repeat in alternating order; do not compare
only one process from each variant. To reproduce the experimental variant, apply `sync-experiment.patch` to another
fixture copy and rebuild it. The geometry-cache comparison is retained as historical evidence; that cache is no
longer part of the working tree.

## Next useful reproduction

Capture the **specific URL**, macOS display arrangement/refresh rate, pane layout, whether lag occurs only while
loading or continues afterward, and whether hiding versus closing the page immediately restores responsiveness.
Then sample/profile the full Desktop while that slowdown is occurring, covering both the UI process and WebKit
processes. This fixture deliberately excluded Desktop's session server, remote routing, browser toolbar getters,
layout persistence, menus, and status handling, so it cannot clear those paths of responsibility. The Google
CAPTCHA issue was not tested or changed by this performance investigation.

## Follow-up: Larik's actual TUI input

The original `/bin/cat` fixture was insufficient to establish how typing in Larik's own TUI behaves. A second
fixture ran `/tmp/larik-browser-perf` in the terminal plugin, with an isolated `LARIK_HOME`, isolated `HOME`, and
`env -i`. Its synthetic config used an unauthenticated loopback endpoint (`127.0.0.1:1`); no prompt was submitted
and no model was called. The application was the baseline TUI, before the composer cleanup below. Each test
verified all 53 typed characters (8 warmup plus 45 measured) in the final prompt text, including wrapped lines.

Nine clean runs were collected, three each with no page, the static local page, and the busy local page. Order
was reversed for the middle repetition. No builds or microbenchmarks ran during these nine comparisons. The
fixture explicitly terminated its own TUI child after each process; it did not attach to or terminate an existing
user session. An initial exploratory batch overlapped benchmark work, left child processes running, and had
incomplete screen samples, so it was discarded rather than mixed into the results. Those fixture children were
cleaned up before collecting this batch.

| Actual TUI fixture | Median run mean | Range of run means | Median run p90 |
|---|---:|---:|---:|
| No browser | 44.1 ms | 43.7–44.9 ms | 50.5 ms |
| Static browser | 53.2 ms | 35.9–55.1 ms | 63.8 ms |
| Busy browser | 41.5 ms | 41.1–41.8 ms | 46.9 ms |

All nine clean runs returned success, verified the prompt text, and reported 45 measured events. The wide static
variation and the busy-page results do **not** establish a consistent browser-induced typing regression. Do not
interpret the busy page's lower number as making typing faster: the harness associates input with the next
terminal frame, which can precede asynchronous TUI/PTY output. The string check verifies eventual delivery, not
the exact frame where each character appeared. A character-correlated or optical trace is needed for true
key-to-echo latency. The no-browser path had approximately 11.8 ms from handling to presentation versus about
1.6 ms for static and 0.5 ms for busy; that difference includes frame scheduling and is not model computation time.

A separate busy-page run was sampled for two seconds in the UI process and two in the actual TUI process.
The TUI sample was predominantly waiting, rather than spending its time in input processing or Markdown rendering.
Sample reports remain in the temporary artifact directory, not in the tracked data. This does not rule out stalls
with long real histories, active model streaming, file completion, remote sessions, or the particular website
reported by the user.

### Isolated composer benchmark and small cleanup

`BenchmarkComposerTyping` now measures the actual `model.Update` + `model.View` path at 100×30 terminal cells,
with 0 or 2,000 synthetic history lines and 80- or 4,096-character drafts. It alternates backspace/insertion to
keep draft length bounded and never calls a provider. The reference microbenchmark ran before any native fixture;
the cleanup benchmark overlapped the discarded exploratory batch, so wall-clock differences are not used as
evidence of a speedup. Allocation reductions are reproducible structural savings, not end-to-end latency claims.

| History lines | Draft chars | Before time/key | Cleanup time/key | Before bytes/key | Cleanup bytes/key |
|---:|---:|---:|---:|---:|---:|
| 0 | 80 | 0.214 ms | 0.222 ms | 46,230 | 45,617 |
| 0 | 4,096 | 1.735 ms | 1.764 ms | 423,708 | 377,585 |
| 2,000 | 80 | 0.281 ms | 0.287 ms | 83,607 | 83,320 |
| 2,000 | 4,096 | 1.789 ms | 1.798 ms | 442,093 | 396,511 |

Numbers are medians of three benchmark runs (300 ms per case). The typing model itself was sub-millisecond for
short drafts. Its CPU profile was dominated by text measurement, Lip Gloss, textarea and viewport rendering,
not repeated Markdown history rendering. This profile does not include Bubble Tea's renderer, PTY scheduling,
or Desktop composition.

`layout()` previously called `textarea.SetWidth` after every update even when the width had not changed. Bubbles
recalculates dynamic height there, despite already recalculating it on input changes. The cleanup remembers the
last requested composer width and reapplies it only on a width change. This saves roughly 46 KB per key (10–11%)
for the large drafts in this benchmark; it did not yield a demonstrated wall-time speedup. Regression coverage
compares cached sizing with the old repeated-sizing path for Unicode, multiline paste, cursor movement, deletion,
focus changes, draft replacement/reset, and multiple terminal widths.

Saved follow-up evidence: `tui-results.json`, `tui-composer-before.txt`, `tui-composer-after.txt`, and
`tui-fixture.patch` in the data directory linked above. Apply the TUI patch **after** `fixture.patch` to a temporary
MyGo copy. It expects `/tmp/larik-browser-perf` to exist and these environment variables:

- `LARIK_BENCH_TUI_HOME`: a fresh directory containing the synthetic `config.json` described above.
- `LARIK_BENCH_USER_HOME`: a fresh empty home directory.
- `LARIK_BENCH_SCREEN`: optional output path for the synthetic terminal text.
- `LARIK_BENCH_PAGE` and `MYGO_GHOSTTY_VT`: as in the initial fixture.

The temporary driver `tui-run.py` demonstrates explicit child cleanup; do not run the fixture repeatedly without
terminating its own TUI child. The native application exits before the terminal plugin's delayed child-kill
fallback can finish. This is a fixture-lifecycle limitation, not evidence of a Desktop pane-close bug.

Reproduce the model checks without opening a GUI:

```bash
go test ./internal/tui -run TestComposerLayoutMatchesRepeatedWidthCalculation
go test ./internal/tui -run '^$' -bench BenchmarkComposerTyping -benchmem -benchtime=300ms -count=3
```

The next useful report is whether lag happens with **ordinary short text in a fresh chat**, only with `@`/slash
completion, with a long pasted draft/history, or while a model is streaming. That determines which input path to
profile next; the current evidence is insufficient to change Bubble Tea's frame rate or native synchronization.

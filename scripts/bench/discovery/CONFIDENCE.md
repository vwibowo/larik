# Expanded live confidence test: Bash vs optional native discovery

## Decision

**Keep Bash as the default. Do not replace it or claim a general 20%+ improvement.** The data support further development of an optional, structured native discovery tool, not production rollout of the line-parsing benchmark prototype.

This follow-up is intentionally broader than the original 18-task pilot. It contains **72 actual Rook agent tasks**: six task types, six paired repetitions per task, two arms. The experimental arm is the same Bash workflow plus optional `find_files`. The model selects its own tools; it is never forced to use the finder.

### Main findings

- Cumulative time reduced by **21.4%**; conditional fixed-task bootstrap 95% interval: **12.7%–29.3%**.
- Input+output tokens reduced by **3.3%**; interval: **−3.9% to +10.3%**. Token savings are not established; a modest regression is compatible with these observations.
- Strict answer checks: **34/36 Bash-only**, **36/36 experimental**. The two Bash mismatches found the correct files but omitted the `wide/` prefix. The scoped task's “relative path” wording is ambiguous enough that this is **not strong evidence of a substantive answer-quality advantage**. Accepting scope-relative paths yields 36/36 for both arms.
- Finder executed in **12/36** experimental runs. In three wide-directory runs it explicitly reported an incomplete scan; the agent then fell back to Bash and returned the complete answer.
- All **72 final workspace content/path/type fingerprints matched** their pre-task fingerprints. This is not proof of no writes during execution or outside the workspace.
- The proposed robust 20% time/token improvement criterion is **not established**: the time interval's lower bound is below 20%, and the token interval crosses zero. Real-repository generalization also remains untested.

## Aggregate results

All attempts are included in timing/usage, including the two strict-format mismatches. Cached tokens are a subset of input, not added again.

| Metric | Existing Bash | Bash + optional finder |
|---|---:|---:|
| Tasks | 36 | 36 |
| Strict passes | 34 | 36 |
| Cumulative seconds | 186.96 | 146.92 |
| Median seconds | 4.83 | 4.26 |
| Input + output tokens | 73,574 | 71,136 |
| Input tokens | 69,104 | 67,900 |
| Cached tokens | 0 | 0 |
| Output tokens | 4,470 | 3,236 |
| Provider Send calls | 88 | 81 |
| Bash execution attempts | 48 | 33 |
| Finder execution attempts | 0 | 12 |
| Runs executing finder | 0 | 12 |
| Incomplete finder results | 0 | 3 |
| Bash validation-error responses | 4 | 0 |
| Tool-result text bytes | 4,524 | 4,664 |
| Catalog-estimated USD | 0.009145 | 0.008408 |

Bash attempts are counted at the existing execution boundary; invalid arguments can produce a validation error before an execution attempt. Native attempts have a separate hook execution counter and matched all 12 model-requested finder calls. Four Bash validation-error results occurred in the baseline (such as timeout values outside the allowed seconds range); none occurred in the experimental arm. This is observed model/tool behavior, not evidence that native discovery inherently prevents Bash argument errors.

Tool-result bytes **increased slightly** in the experimental arm. The large response-volume reductions against recursive directory listings from the earlier microbenchmark do not translate into a similar advantage against real agents already using compact Bash commands.

## Per-task results

Six runs per arm for every row. Time/token changes use cumulative totals, not ratios of medians. Positive change means reduction; negative means more tokens. Strict passes retain workspace-root path expectations.

| Task | Bash median seconds | Experimental median seconds | Time reduction | Token reduction | Finder executions | Strict passes A / B |
|---|---:|---:|---:|---:|---:|---:|
| absent-filename | 6.11 | 2.65 | 53.8% | 27.6% | 4 | 6/6 / 6/6 |
| content-search | 3.86 | 3.31 | 7.3% | 0.2% | 0 | 6/6 / 6/6 |
| discover-and-read | 6.45 | 4.99 | 19.5% | -7.6% | 5 | 6/6 / 6/6 |
| filename-inventory | 5.71 | 5.22 | 5.0% | 2.7% | 0 | 6/6 / 6/6 |
| known-path-read | 3.00 | 2.63 | 16.8% | 0.1% | 0 | 6/6 / 6/6 |
| listing-limit-recovery | 4.69 | 4.39 | 16.2% | -4.4% | 3 | 4/6 / 6/6 |

### Interpretation

- **Absent-file search is still the strongest case:** ~54% cumulative time reduction and ~28% token reduction. Finder was used in four of six experimental runs. Baseline sometimes made repeated searches.
- **Discover and read:** ~19% time reduction, but ~8% more tokens. Finder was used in five of six runs; it did not eliminate a model request because the file still needed to be read.
- **Filename inventory and both controls:** no finder executions. There are still time differences between arms, showing model/service/strategy variation and possible effects of merely exposing an extra schema. Do not attribute these differences to native filesystem execution.
- **Wide directory:** finder used in three of six runs. Each returned `complete:false`, `stop_reason:"underlying_listing_limit"`; the agent followed with Bash. All experimental answers were complete. The other three runs used Bash directly, so they do not test native-limit recovery.
- **Known-path read and content search controls** do not provide convincing evidence of a specialized filename-tool benefit. Their experimental schema/context overhead offers no guaranteed token improvement.

## The strict grading issue

The wide task said:

> Search only the wide directory. Return a sorted JSON array of every relative .go file path whose basename contains the case-sensitive substring partition. Ensure the result is complete; no explanation.

Expected workspace-relative paths were `wide/partition000.go`, `wide/partition080.go`, `wide/partition160.go`. Two Bash answers returned the same three sorted basenames without `wide/`. The evaluator consistently marks those as strict mismatches, but relative-to-search-scope is a plausible interpretation of the wording. Future versions should explicitly say **“relative to the workspace root, including the wide/ prefix.”** The prompt was not changed midway, no failures were discarded, and the original strict outcomes are retained.

Two sensitivity checks:

- Accept scope-relative paths for that task only: **36/36 answers pass in both arms**; timing/usage are unchanged.
- Exclude both strict-mismatched A/B pairs: **22.6% time reduction, 3.8% token reduction** across 34 pairs. This is post-hoc and changes task weights; it is a robustness check, not the primary result.

## Method and uncertainty

- Actual `agent.New(...).Submit(...)` loop; original Bash execution path. Benchmark-only Go overlay adds the optional finder schema/dispatch hook, without modifying production source files.
- Same model **gpt-6-luna**, OpenAI Responses, **medium** effort, ChatGPT plan quota. Catalog dollar figures are estimates, not charges or quota conversions. No API-key billing fallback.
- Six task types: filename inventory, discover/read with extension decoy, absent filename, known-path read, content-only search, and a wide-directory completeness task.
- Common fixtures: 800 background Go files in eight packages, 16 session filenames, one additional Go constant file, a non-Go extension decoy and a generated-file decoy. Content control adds an owner marker to an existing file. Wide-directory fixture adds 240 files in one directory with three matching partition names. Fixtures are synthetic, not compilable applications or real repositories.
- Fresh sessions and fixture copies per run. Same standard prompt template; no skills, AGENTS.md, MCP, subagents or snapshots. Actual provider/model usage is accumulated by Agent. Bash uses inherited configured environment/confinement; this does not establish complete isolation.
- Pair sequence shuffled reproducibly with seed **20261222**. Arms remain adjacent within each matched task/repetition. Every task has **three A-first and three B-first pairs**. First-arm labels alternate by task/repetition; they are balanced but not independently randomized. Only the pair chronology is shuffled.
- Eight-turn limit, 120-second task timeout, configurable retries disabled, 25-minute batch deadline; completed without task/provider errors. The live run took approximately six minutes including setup/inter-task work.
- Before/after content/path/type/symlink-target fingerprints are outside the task timing. This reads fixtures and warms filesystem cache for both arms. Permissions, mtimes, write-then-restore changes and outside-workspace writes are not detected.
- Raw tool-result texts, commands, replies, executed finder counts, fingerprint outcomes, and per-run usage are retained in `confidence-results.json`. Temporary sessions/workspaces are removed. Tool-result texts are not complete provider transcripts or transport traces.

### Bootstrap

Primary intervals use **10,000 paired bootstrap resamples**, sampling repetitions within each fixed task **and first-arm order stratum**, preserving the three/three balance and task weights. A/B observations remain paired. The statistic is the percentage reduction in summed time or tokens, not the average of per-run percentage changes. The resampling seed is 20261222.

The intervals describe repetition uncertainty **conditional on these six synthetic tasks, this model and this environment**. They do not include uncertainty from selecting tasks, repositories, languages, models or future service conditions. Six pairs per task is small, and serial service/cache effects may violate exchangeability. More bootstrap draws do not create more experimental evidence.

Sensitivity without order stratification yields a time interval of **12.3%–29.5%** and token interval of **−5.2% to +11.0%**, consistent with the primary interpretation. Only this follow-up is analyzed here; the original pilot is not pooled into the expanded suite.

## What we can decide now

1. **Do not replace Bash or add fzf/ranger/fd dependencies on this evidence.** Existing compact Bash workflows are competitive and frequently selected even when native discovery is available.
2. **A native discovery tool remains a reasonable optional feature**, especially for concise absence/completeness reporting and read-only modes. Its production design must use structured internal directory entries, preserve Workspace protections, and handle arbitrary filenames and limits. The current line-parsing prototype is not safe to promote as-is.
3. **Do not enable it by default based on a guaranteed performance claim.** Average time is promising but the preselected robust 20% threshold is not met; token benefit is uncertain and task-specific regressions exist.
4. Before default adoption, benchmark the structured implementation on representative real repositories and actual code-edit tasks. Clarify root-relative grading, retain all outcomes, and compare both answer correctness and functional test results. This is a separate scope—not an automatic extension of the current quota run.

## Validation and reproduction

Passed Go race tests, `go vet`, and Python statistical-summary unit tests. The summary independently revalidates every saved raw answer and required array order, verifies complete paired coverage and balanced ordering, and distinguishes finder JSON from other tool outputs. This run lacks per-result tool-name fields added afterward; the summarizer uses the actual sequential Agent call/result order, checks equal counts, and parses finder JSON. Future runs record tool names directly.

```bash
go test -race ./scripts/bench/discovery ./internal/subagents
go vet ./scripts/bench/discovery
python3 -m unittest discover -s scripts/bench/discovery -p test_confidence_summary.py
python3 scripts/bench/discovery/build_live.py /tmp/rook-live-confidence
# Uses additional ChatGPT quota; do not rerun just to read the report.
/tmp/rook-live-confidence -live -suite confidence -seed 20261222 -reps 6 \
  -model gpt-6-luna -out /tmp/rook-confidence-results.json
python3 scripts/bench/discovery/summarize_confidence.py \
  /tmp/rook-confidence-results.json --out /tmp/rook-confidence-summary.json
```

Saved artifacts: `confidence-results.json`, `confidence-summary.json`, and this report. Production behavior and normal config were not changed; ordinary credential refresh retains its existing behavior.

# Live agent A/B: existing Bash workflow vs optional native discovery

## Outcome

**Promising pilot, not sufficient evidence for a default rollout.** Both arms answered all 9 assigned tasks correctly. Offering `find_files` reduced cumulative elapsed time by **32.8%** and cumulative input+output tokens by **14.2%** in this run. Most of the gain came from absent-file tasks. There are only three repetitions per task, and the new tool was used in only five of nine experimental runs.

The model still selected Bash for all filename-inventory runs even when native discovery was available. That task was also slightly faster in the experimental arm, illustrating that inference/service variability affects latency independently of tool use. Do not attribute the entire elapsed-time difference to native discovery.

## This is an actual agent-level comparison

Both arms run the existing `agent.New(...).Submit(...)` loop against the same real provider/model. Bash calls use the existing `Agent.runCall` / `runBash` execution path, not a simplified shell substitute.

- **A — bash-only:** normal Build-mode Bash tool. The model chooses commands freely.
- **B — bash-plus-find:** the same Bash tool, plus an optional `find_files` tool backed by the benchmark's bounded Workspace listing composition. The model is not forced or prompted to use it.
- No production files are edited. `build_live.py` builds an experimental binary using a temporary **Go source overlay** adding two tool-extension hooks to Agent. Those hooks register the extra schema and dispatch only `find_files`; ordinary Bash execution is unchanged. This is not a registered production implementation.
- Actual model: **gpt-6-luna**, OpenAI Responses, **medium** reasoning effort, ChatGPT sign-in/plan quota. Catalog pricing is an estimate, not a charge or subscription-quota conversion.
- Fresh conversations, session IDs and fixture copies for every task. The current standard `cmd/larik-rook/prompt.md` is used with per-session substitutions. No repository AGENTS.md, skills, MCP, snapshots or subagents are loaded.
- Same task wording in both arms, including available rg/awk and intended read-only scope. Prompts do not contain expected answers. Expected answers exist only in the evaluator and source fixture.
- Three tasks × three repetitions × two arms = **18 completed agent tasks**. Arm order alternates deterministically across task/repetition pairs; it is not randomized and first-position exposure is not perfectly balanced with three repetitions. Tasks run sequentially, with no deliberate cooldown or cache reset.
- Eight-turn limit per task, 120-second task deadline, 90-second request deadline; configurable agent retries disabled. Full pilot wall-time guard is 12 minutes between tasks. Provider auth refresh behavior remains unchanged.
- Existing configured Bash environment/confinement is retained for both arms. Build mode and read-only instructions do **not** enforce complete read-only behavior or filesystem isolation. No before/after filesystem fingerprint was taken. Retained commands can be audited; fixtures are synthetic and contain no secrets. Ordinary auth refresh may update the auth store; config is not rewritten.

## Aggregate measurements

Each arm has nine correct final answers.

| Metric | Existing Bash | Bash + optional finder |
|---|---:|---:|
| Cumulative task seconds | 62.44 | 41.97 |
| Median task seconds | 6.55 | 5.01 |
| Input tokens (includes cached) | 20,367 | 17,793 |
| Cached tokens (subset of input) | 2,372 | 0 |
| Output tokens | 1,521 | 982 |
| Total input + output tokens | 21,888 | 18,775 |
| Provider Send calls | 24 | 21 |
| Bash execution attempts | 15 | 7 |
| Model-requested finder calls | 0 | 5 |
| Tool-result text bytes | 1,910 | 1,554 |
| Catalog-estimated USD | 0.002584 | 0.002270 |

Input tokens already include cached tokens; do not add cached tokens again. Token totals are provider usage accumulated by the real Agent. Cost uses the catalog's input/cache/output rates, not actual plan billing. The entire pilot's catalog estimate was approximately $0.00485, while actual ChatGPT quota usage is not expressed as dollars here.

## Per-task results

Medians use three runs. Token columns are cumulative input+output over those three runs, not averages.

| Task | Bash median seconds | Finder-arm median seconds | Bash tokens | Finder-arm tokens | Finder used |
|---|---:|---:|---:|---:|---:|
| filename-inventory | 5.49 | 5.23 | 5,325 | 5,735 | 0/3 |
| discover-and-read | 6.67 | 5.53 | 7,696 | 8,058 | 3/3 |
| absent-filename | 6.55 | 2.76 | 8,867 | 4,982 | 2/3 |

- **Inventory:** enumerate 16 matching `.go` filenames among 800 source files, excluding one generated decoy. Both arms use Bash in all three runs. Additional finder schema increases input context; inventory tokens are higher in the experimental arm.
- **Discover and read:** locate a `.go` filename, reject a similarly named `.txt` decoy, read its constant and return the path/value. The experimental arm uses one finder call plus one Bash read; baseline uses two Bash calls. Both take three model requests per run. Finder metadata/schema overhead means this task does not reduce total tokens in this pilot.
- **Absent filename:** establish that no matching `.go` basename exists. Baseline uses one Bash call in two runs and four Bash calls in one run; the experimental arm uses the finder in two runs and Bash in one. The four-call baseline run accounts for much of the aggregate request/token difference. This is observed strategy variation, not proof that Bash intrinsically requires repeated searches.

### Every run

| Task | Repetition | Arm | Seconds | Input tokens | Output tokens | Model requests | Bash attempts | Finder requests | Correct |
|---|---:|---|---:|---:|---:|---:|---:|---:|---|
| filename-inventory | 1 | bash-only | 7.03 | 1579 | 190 | 2 | 1 | 0 | yes |
| filename-inventory | 1 | bash-plus-find | 5.30 | 1725 | 182 | 2 | 1 | 0 | yes |
| discover-and-read | 1 | bash-plus-find | 8.20 | 2599 | 87 | 3 | 1 | 1 | yes |
| discover-and-read | 1 | bash-only | 8.21 | 2465 | 138 | 3 | 2 | 0 | yes |
| absent-filename | 1 | bash-only | 6.02 | 1474 | 125 | 2 | 1 | 0 | yes |
| absent-filename | 1 | bash-plus-find | 2.76 | 1597 | 39 | 2 | 0 | 1 | yes |
| filename-inventory | 2 | bash-plus-find | 5.23 | 1734 | 191 | 2 | 1 | 0 | yes |
| filename-inventory | 2 | bash-only | 5.49 | 1587 | 198 | 2 | 1 | 0 | yes |
| discover-and-read | 2 | bash-only | 6.67 | 2462 | 136 | 3 | 2 | 0 | yes |
| discover-and-read | 2 | bash-plus-find | 4.20 | 2599 | 87 | 3 | 1 | 1 | yes |
| absent-filename | 2 | bash-plus-find | 3.18 | 1619 | 89 | 2 | 1 | 0 | yes |
| absent-filename | 2 | bash-only | 11.96 | 5306 | 337 | 5 | 4 | 0 | yes |
| filename-inventory | 3 | bash-only | 5.17 | 1588 | 183 | 2 | 1 | 0 | yes |
| filename-inventory | 3 | bash-plus-find | 5.01 | 1723 | 180 | 2 | 1 | 0 | yes |
| discover-and-read | 3 | bash-plus-find | 5.53 | 2599 | 87 | 3 | 1 | 1 | yes |
| discover-and-read | 3 | bash-only | 5.33 | 2393 | 102 | 3 | 2 | 0 | yes |
| absent-filename | 3 | bash-only | 6.55 | 1513 | 112 | 2 | 1 | 0 | yes |
| absent-filename | 3 | bash-plus-find | 2.55 | 1598 | 40 | 2 | 0 | 1 | yes |

## Validation and accounting caveats

- All saved raw replies were independently revalidated after completion against exact fixture answers, preserving required array order. Every inventory is sorted. Initial in-process canonicalization ignored array order; this was fixed in source and a regression test added. It did not change this run's classifications because all actual replies were sorted.
- `model_requests` counts calls to the provider's `Send`; it is not a transport-level HTTP counter. Agent retries were disabled, but ordinary provider authentication behavior remains possible.
- `bash_calls` is Agent's count immediately before attempting execution. `find_calls` counts model-requested native calls. Successful completed tasks processed their tool batches, but the native hook has no independent execution counter; do not treat these as identical success metrics in error cases.
- Tool-result byte counts are text passed to `ToolResult`, not request schemas, complete contexts, HTTP bytes or total filesystem I/O. Finder schema overhead is included in actual model input usage.
- Neither arm experienced a reported task/provider error. Raw Bash tool outputs and complete transcripts were not retained; `agent-results.json` saves final replies, usage and model-issued command arguments. Full temporary workspaces/sessions are removed on exit. Command logs alone cannot establish every shell exit status.
- This is a local discovery-focused pilot, not general coding performance, code-edit correctness or semantic navigation. Three repetitions cannot establish reliable tail latency, statistical significance or a repeatable 20% improvement across real repositories.
- The native function still parses line-oriented listing text and inherits listing limits. Newline/marker filenames remain unsupported; it must not be promoted as-is. Its Workspace protections are not equivalent to unrestricted Bash; the performance fixture does not test adversarial access.

## Recommendation after this test

Keep the existing Bash workflow as the default and fallback. The pilot supports a limited, optional native discovery experiment, particularly for clear no-match responses, **not replacing Bash**.

Before rollout:

1. Implement structured internal directory enumeration with safe arbitrary-filename handling and explicit completeness metadata; retain current Workspace protections.
2. Re-run matched tasks on larger real repositories and mixed coding tasks with more repetitions and balanced/randomized ordering. Include cases where one rg command already solves discovery efficiently.
3. Separate native-tool effects from model latency/strategy variance; record executed native calls, shell outcomes and workspace immutability checks.
4. Require repeatable end-to-end improvement without correctness/security regression. This pilot's aggregate time reduction exceeds 20%, but its small scope and uneven task gains do **not** establish the proposed adoption criterion.

## Reproduce (uses model quota)

```bash
go test -race ./scripts/bench/discovery ./internal/subagents
python3 scripts/bench/discovery/build_live.py /tmp/rook-live-bench
/tmp/rook-live-bench -live -reps 3 -model gpt-6-luna -out /tmp/rook-agent-results.json
```

Requires current ChatGPT sign-in, the selected model, Go, Bash and rg. Does not fall back to API-key billing. Run from repository root. `-reps` must be 1–3 for this bounded pilot. The Go overlay exists only during compilation; a normal production build has no experimental hooks. JSON results are saved after each completed task and before any error stop.

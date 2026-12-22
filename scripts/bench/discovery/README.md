# Rook discovery comparison

## Decision

**Do not replace native file tools with Bash by default.** This tool-level experiment supports improving discovery coverage and reducing returned content, not a blanket command-speed optimization. Keep native reads and scoped search. Pilot bounded recursive filename discovery, then benchmark actual agent tasks before production adoption.

`rg` is a useful existing Build-mode fallback for broad searches, particularly where ignore rules matter. `fzf` showed no consistent incremental benefit for exact filename filtering. `fd` and `ranger` were unavailable and were not installed. `gopls` was installed but was not benchmarked: LSP startup, persistent-client behavior and semantic accuracy require a separate experiment. No improved native implementation was benchmarked.

## Environment and method

- Apple M3, macOS 27.0.1, darwin/arm64, Go 1.27.1.
- ripgrep 15.2.0, fzf 0.74.4.
- 30 measured runs per variant after one warmup; execution order rotates within each task. Warm filesystem cache, one local machine. Median is the middle average for even samples; p95 uses nearest rank.
- Native operations call the actual `subagents.Workspace.Execute`. External operations call the actual unrestricted `agent.RunBash` wrapper, including `bash -lc`, output capture, artifact writing and status footer. Neither path includes model latency or provider requests. Workspace creation is excluded, matching reuse across calls.
- Fixtures are fresh temporary Git-marked workspaces, deleted on exit. No API calls, configuration edits, package installations or production changes. Bash login startup still inherits the user's shell environment; this is representative of this machine, not a hermetic environment. Ripgrep config/global/parent ignore rules and fzf default options are disabled for the measured commands.
- Small: 100 ~2 KiB Go-text files in one package. Large: 800 files in eight packages. Ignored-tree: 100 source files plus 600 generated files, with `generated/` in `.gitignore`. There are no secrets, links or binaries.
- Search query is literal, case-sensitive and single-line. Exactly one source-file needle exists, at line 42; absent-query tasks have no matches. Scoped searches target the source package containing the needle. Discovery finds filenames containing the exact substring `session`. Reads request lines 20–39 of a known small file.
- The fixture Go text is for file tools only; it is not a compilable Go workspace and cannot evaluate LSP.

## Interpretation and fairness

1. `complete` means all measured runs met the fixture task's answer check. `incomplete` means the native scan stopped at a limit; this is not a crash and is **not** evidence of a faster complete search. The code returns a truncation warning, so the agent could recover by narrowing its next search.
2. The native search has a 300-file bound, unlike the external command here. Large broad/absent rows compare **coverage at the current product defaults**, not equal-work search engines. The absent task requires full fixture coverage; a truncated no-match scan cannot establish absence.
3. Ignored-tree discovery expects only nonignored source paths. Native listing also returns generated paths because it does not apply `.gitignore`. Its `ignore-policy-mismatch` status is intentional: it is **not** a failure of its documented listing contract. Ignored-tree timings compare different traversal policies; the roughly 3x broad-search advantage must not be presented as a pure engine speedup.
4. Native discovery is an automated recursive traversal using existing `list_files` calls. Those calls run back-to-back in this harness, without model round trips. A real agent may batch differently. Byte counts include all native listings versus only matching external paths; they show the opportunity for a dedicated discovery tool, not measured token savings.
5. Bash returns a status footer and has different truncation behavior. None of the successful fixture outputs hit the 12,000-byte display cap. Bytes/calls in the JSON are from the last sample, not averages; timing includes correctness-independent execution only.
6. Native tools reject protected paths, symlinks, hard links, oversized/non-UTF-8/binary files and enforce rooted reads. The shell runner here is unrestricted and **not security-equivalent**. Do not replace Plan/worker file reads with shell commands on the strength of these results. Ripgrep ignore rules are convenience filters, not access controls.
7. There are no end-to-end agent, token, cost or answer-quality measurements; no cold-cache trials, multi-host testing, large-file reads or ambiguous-symbol tasks. This does **not** establish the proposed 20% end-to-end adoption threshold.

## Results

Times in milliseconds. Incorrect/incomplete/policy-mismatch rows must not be counted as successful speed wins.

| Corpus | Task | Variant | Median | p95 | Task checks passed | Returned bytes | Tool calls | Status |
|---|---|---|---:|---:|---:|---:|---:|---|
| small | search-broad | native | 4.78 | 5.84 | 30/30 | 44 | 1 | complete |
| small | search-broad | bash-rg | 9.82 | 11.09 | 30/30 | 59 | 1 | complete |
| small | search-scoped | native | 4.76 | 5.05 | 30/30 | 44 | 1 | complete |
| small | search-scoped | bash-rg | 9.01 | 10.59 | 30/30 | 57 | 1 | complete |
| small | search-absent | native | 4.82 | 5.10 | 30/30 | 42 | 1 | complete |
| small | search-absent | bash-rg | 8.72 | 10.40 | 30/30 | 14 | 1 | complete |
| small | read-20-lines | native | 0.08 | 0.13 | 30/30 | 1160 | 1 | complete |
| small | read-20-lines | bash-awk | 4.89 | 5.15 | 30/30 | 1174 | 1 | complete |
| small | discover-session | native-recursive-list | 0.29 | 0.34 | 30/30 | 1213 | 2 | complete |
| small | discover-session | bash-rg-files | 8.14 | 9.30 | 30/30 | 56 | 1 | complete |
| small | discover-session | bash-rg-fzf | 8.69 | 9.93 | 30/30 | 56 | 1 | complete |
| large | search-broad | native | 14.77 | 15.26 | 0/30 | 42 | 1 | incomplete |
| large | search-broad | bash-rg | 14.90 | 16.21 | 30/30 | 59 | 1 | complete |
| large | search-scoped | native | 4.83 | 5.00 | 30/30 | 44 | 1 | complete |
| large | search-scoped | bash-rg | 9.32 | 10.52 | 30/30 | 57 | 1 | complete |
| large | search-absent | native | 14.72 | 15.07 | 0/30 | 42 | 1 | incomplete |
| large | search-absent | bash-rg | 14.79 | 16.12 | 30/30 | 14 | 1 | complete |
| large | read-20-lines | native | 0.08 | 0.10 | 30/30 | 1160 | 1 | complete |
| large | read-20-lines | bash-awk | 4.97 | 5.47 | 30/30 | 1174 | 1 | complete |
| large | discover-session | native-recursive-list | 1.78 | 2.06 | 30/30 | 9704 | 9 | complete |
| large | discover-session | bash-rg-files | 8.13 | 9.44 | 30/30 | 350 | 1 | complete |
| large | discover-session | bash-rg-fzf | 8.74 | 10.20 | 30/30 | 350 | 1 | complete |
| ignored-tree | search-broad | native | 29.38 | 29.88 | 0/30 | 42 | 1 | incomplete |
| ignored-tree | search-broad | bash-rg | 10.17 | 11.10 | 30/30 | 59 | 1 | complete |
| ignored-tree | search-scoped | native | 4.92 | 5.07 | 30/30 | 44 | 1 | complete |
| ignored-tree | search-scoped | bash-rg | 9.54 | 11.56 | 30/30 | 57 | 1 | complete |
| ignored-tree | search-absent | native | 29.37 | 29.80 | 0/30 | 42 | 1 | incomplete |
| ignored-tree | search-absent | bash-rg | 9.69 | 11.12 | 30/30 | 14 | 1 | complete |
| ignored-tree | read-20-lines | native | 0.08 | 0.11 | 30/30 | 1160 | 1 | complete |
| ignored-tree | read-20-lines | bash-awk | 5.02 | 5.43 | 30/30 | 1174 | 1 | complete |
| ignored-tree | discover-session | native-recursive-list | 1.81 | 2.15 | 0/30 | 8513 | 9 | ignore-policy-mismatch |
| ignored-tree | discover-session | bash-rg-files | 9.20 | 9.47 | 30/30 | 56 | 1 | complete |
| ignored-tree | discover-session | bash-rg-fzf | 8.90 | 10.17 | 30/30 | 56 | 1 | complete |

## What the evidence supports

- Native scoped searches take roughly 4.8–4.9 ms versus 9–10 ms via Bash + rg. Native small-file reads take ~0.08 ms versus ~5 ms via Bash + awk. Preserve these fast paths.
- Large broad native search takes ~15 ms but truncates; rg completes in ~15 ms. Better coverage is the significant benefit here, not raw speed.
- Large filename discovery returns 9,704 bytes across nine native tool calls versus 350 bytes in one rg call. Native calls total only ~1.8 ms versus ~8 ms for Bash. A purpose-built native filename tool could potentially combine native execution speed with compact results; that remains unmeasured.
- Adding fzf to rg filename discovery was usually slightly slower and sometimes slightly faster. These small differences do not justify an added dependency for exact matching. Fuzzy-name tasks were not tested.

## Proposed implementation plan (not implemented)

1. **Prototype bounded native filename discovery.** Return matching relative paths directly, explicit truncation/scan metadata, cancellation, scope and extension filters. Preserve protected-path rules and safe rooted opens; never authorize subsequent reads solely because a filename was listed. Benchmark against recursive listing and `rg --files`.
2. **Make traversal policy explicit.** Decide whether ignore handling is opt-in or default; preserve an explicit way to inspect otherwise ignored ordinary source files. Add fixtures for nested/negated ignore rules, hidden files, deep/wide trees, races, links, protected paths and cancellation. Do not silently raise all limits or treat ignore files as a security boundary.
3. **Improve bounded-search recovery.** Preserve native scoped search; expose structured completeness/stop reasons and test a guided narrowing strategy. Existing Build Bash may use `rg` as a fallback when available. No shell fallback for Plan/workers that bypasses current protections.
4. **Run an isolated end-to-end A/B.** Same provider/model, effort, tasks and output budgets; repeated runs in separate sessions. Measure correct answers, tool calls, input/output tokens, time and cost. Pilot threshold: repeatable ~20% reduction in time or tokens without correctness/security regression. This step uses API quota and needs a chosen provider/model.
5. **Evaluate persistent LSP separately.** Use a compilable Go fixture with ambiguous same-named symbols. Measure definitions/references correctness, cold initialization/indexing, warm query latency and resource use. Consider project trust before launching language servers, which may invoke language tooling.

No recommendation to add ranger as an autonomous navigation interface. No measured conclusion about fd's performance.

## Reproduce

From the repository root:

```bash
go test ./scripts/bench/discovery ./internal/subagents
go build -o /tmp/rook-discovery-bench ./scripts/bench/discovery
/tmp/rook-discovery-bench -reps 30 -out /tmp/rook-discovery-results.json
```

Requires Bash and rg; fzf is optional. Build the executable before running to exclude compilation. `results.json` contains the recorded snapshot and environment metadata. Reruns can differ with filesystem enumeration order (especially bounded scans), host load and shell startup. The Markdown is a report of this snapshot, not regenerated automatically by the benchmark.

## Follow-up recommendation benchmark

See [PROTOTYPE.md](PROTOTYPE.md) for the bounded batching prototype, repeated measurements, limitations and next production-design steps.

## Live agent comparison

See [AGENT_COMPARISON.md](AGENT_COMPARISON.md) for the actual Rook Agent A/B against the existing Bash workflow, including live usage, correctness and interpretation limits.

## Expanded confidence test

See [CONFIDENCE.md](CONFIDENCE.md) for the 72-task balanced follow-up, paired uncertainty intervals, grading sensitivity, fallback evidence and decision.

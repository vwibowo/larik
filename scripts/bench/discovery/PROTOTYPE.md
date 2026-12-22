# Bounded native discovery prototype: recommendation benchmark

## Conclusion

**A compact native discovery interface is worth a production design and an agent-level A/B. It is not yet validated for production adoption.**

The benchmark-only prototype reduces interface-visible response bytes by roughly 90–96% on these filename tasks and models one outer tool call rather than many visible listings. It preserves the existing Workspace read path. It does not remove internal listings, and it does not establish model token, task-time or cost savings. For the 8,000-file fixture, Bash + rg has better raw execution latency.

No production tool registration, runtime prompt, permission policy, user configuration or dependencies were changed. The earlier report remains a separate baseline snapshot.

## Experiment

- Two independent runs, each with one warmup and 30 measured repetitions per variant/task. 48 rows per run: four corpora × four tasks × three variants. **All 2,880 measured task checks passed.**
- Corpora: 100 files; 800 files; 8,000 files in 80 packages; 100 source + 6,000 generated files. Each package has 100 entries. Fixtures use ordinary, nonprotected UTF-8 filenames without links, secrets or binaries.
- Tasks: discover all names containing `session` with `.go` extension; same task explicitly excluding `generated/`; scope to one package; absent filename query.
- All variants apply the same explicit scope, substring, extension and generated-directory selection on these fixtures. rg uses `--no-ignore --hidden` and excludes `.git`; this is **not a gitignore benchmark**. No full ignore parser was implemented.
- This machine: Apple M3, macOS 27.0.1, Go 1.27.1; rg 15.2.0. Warm-cache synthetic tool-level trials only. Order rotates among variants each repetition.

### What the variants actually measure

- **native-list-composition:** the benchmark automatically traverses using existing `Workspace.Execute(list_files)` and counts every listing response as interface-visible. No model requests occur. This is not an independent agent baseline.
- **native-batched-prototype:** exactly the same traversal function, wrapped as one hypothetical outer call, returning JSON with matching paths, completeness, stop reason and internal listing count. Intermediate listings remain internal. It is a Go function in the benchmark, not a registered Rook tool.
- **bash-rg-files:** actual `agent.RunBash`, including Bash login startup, output artifact/capture and status footer; rg returns matching paths.

Both native variants use the same algorithm and even the same output-sizing work. Small differences between their timing estimates must not be interpreted as a new faster search algorithm. The central measured difference is modeled interface output volume. The one outer call is hypothetical; the internal operations still execute. Real agents may batch existing calls in other ways.

## Representative results

Timing columns give median milliseconds in run 1 / run 2. Bytes and calls are last-sample interface observations from run 1, not timing averages or measured model turns. All displayed rows passed 30/30 checks in both runs.

| Corpus / task | Variant | Median ms: run 1 / run 2 | Returned bytes | Modeled outer calls | Internal listings |
|---|---|---:|---:|---:|---:|
| small / all-files | native-list-composition | 0.28 / 0.26 | 1,314 | 2 | 2 |
| small / all-files | native-batched-prototype | 0.21 / 0.20 | 99 | 1 | 2 |
| small / all-files | bash-rg-files | 8.99 / 8.50 | 64 | 1 | 0 |
| large / all-files | native-list-composition | 1.55 / 1.64 | 10,512 | 9 | 9 |
| large / all-files | native-batched-prototype | 1.35 / 1.38 | 449 | 1 | 9 |
| large / all-files | bash-rg-files | 8.27 / 8.47 | 414 | 1 | 0 |
| wide / all-files | native-list-composition | 17.26 / 17.68 | 105,120 | 81 | 81 |
| wide / all-files | native-batched-prototype | 16.60 / 16.91 | 4,050 | 1 | 81 |
| wide / all-files | bash-rg-files | 12.70 / 12.80 | 4,014 | 1 | 0 |
| generated-heavy / all-files | native-list-composition | 15.51 / 15.77 | 80,165 | 63 | 63 |
| generated-heavy / all-files | native-batched-prototype | 14.51 / 14.76 | 4,300 | 1 | 63 |
| generated-heavy / all-files | bash-rg-files | 11.51 / 11.53 | 4,264 | 1 | 0 |
| generated-heavy / exclude-generated | native-list-composition | 0.26 / 0.26 | 1,325 | 2 | 2 |
| generated-heavy / exclude-generated | native-batched-prototype | 0.20 / 0.21 | 99 | 1 | 2 |
| generated-heavy / exclude-generated | bash-rg-files | 9.06 / 8.22 | 64 | 1 | 0 |

Complete timing/p95/correctness data, including scoped and absent queries, is in `prototype-results.json` and `prototype-repeat-results.json`.

## Correctness and safety checks

`go test -race ./scripts/bench/discovery ./internal/subagents` passed. Added tests cover:

- Scope, substring and extension filters; empty results; explicit directory exclusion.
- Match, listing, depth and output limits, with incomplete status and stop reasons.
- Serialized partial-output byte bound and retained match/listing counts.
- Underlying listing truncation is propagated, not silently treated as complete.
- Cancellation, missing/invalid/escaping scopes, protected names and directory symlinks.
- Ordinary spaces in directory/file names.

The default prototype bounds are 1,000 internal listing calls, 200 matches, depth 16 and a conservative 12,000-byte JSON output budget. Each internal listing retains existing limits; there is no pagination. Consequently, a directory containing more than the existing listing limit makes this prototype incomplete even when few matches exist. The 8,000-file fixture spreads files among packages; it does not prove a single 8,000-entry directory works.

### Not production-ready

1. **Line-oriented listing transport:** filenames containing newlines or tool-marker strings cannot be represented reliably. These are unsupported by the prototype. A production implementation needs structured internal directory entries, not parsing human-readable `list_files` text.
2. **Not security-equivalent to rg:** Workspace excludes protected paths and links; rg flags are not an equivalent access-control policy. Those differences are absent from performance fixtures and must not be extrapolated to arbitrary repositories. The shell comparison is unrestricted. No shell fallback should be introduced into Plan/workers to bypass protection.
3. **No new safe-open implementation:** the prototype deliberately reuses existing Workspace operations. It does not prove a future optimized internal iterator preserves race/link protections. Filename discovery also does not authorize subsequent content reads.
4. **No real model turns:** the reduction from many listing responses to one result is a tool-boundary model. Bytes are response text/JSON/footer sizes, not tokens, complete traffic, memory use or filesystem I/O. The prototype still processes all listing bytes internally.
5. **No semantic navigation or full ignore handling:** fd, ranger, fuzzy matching and LSP are not evaluated here. Explicit exclusion is not gitignore semantics.
6. **Local warm-cache benchmark:** startup configuration and host load can affect results. Bash uses the actual local login environment. No cold-cache, multiple-host, adversarial race or end-to-end agent trials were performed. An incomplete result remains a valid bounded-tool outcome, not a correctness error, provided completeness is surfaced; these successful benchmark rows all require complete results.

## Next decision / implementation plan

1. Design a **structured, bounded internal directory iterator** inside the existing Workspace boundary, with match/scope/extension filters and explicit stop metadata. Keep arbitrary filenames intact and preserve protection checks. Do not expose shell to read-only workers.
2. Repeat this benchmark against that implementation, adding wide-single-directory, unusual filename, deep-tree, cancellation, exclusion and race fixtures. Preserve the current native reading/scoped-search fast paths.
3. Choose and test ignore policy separately; explicit directory exclusions already demonstrate the traversal-cost opportunity without pretending to implement Git ignore semantics.
4. Run a separately authorized **agent-level A/B** using a selected provider/model and isolated configuration. Measure answer correctness, real tool calls, tokens, duration and cost over repeated tasks. Only then assess the proposed ~20% end-to-end adoption threshold.

This evidence supports building the structured prototype next, not enabling this line-parsing benchmark function in production.

## Reproduce

```bash
go test -race ./scripts/bench/discovery ./internal/subagents
go build -o /tmp/rook-discovery-bench ./scripts/bench/discovery
/tmp/rook-discovery-bench -prototype -reps 30 -out /tmp/rook-prototype-results.json
```

Requires Go, Bash and rg. No API quota is used. Temporary fixtures are deleted on exit; the explicitly selected JSON output is retained.

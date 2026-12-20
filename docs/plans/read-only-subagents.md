# Native read-only parallel subagents

Status: implemented, opt-in and Off by default. Editing workers/worktrees and delegated external-agent orchestration are
not part of this first slice. No personal configuration or credentials were changed and no paid inference was performed.

## Architecture

The coordinator conditionally advertises a `subagents` tool. Each batch accepts uniquely named focused tasks, runs at most
`max_parallel` workers, joins all work, then returns ordered structured results. The main loop remains sequential around
that batch; it never runs a workspace-editing tool at the same time as its workers.

- `internal/config/subagents.go`: defaults, strict range validation and `/config` metadata; settings apply between tasks.
- `internal/provider/fork.go`: independent native adapter settings copied from the active provider/model. SDK clients and
  their protected transports are reused safely; mutable request extras/output limits are copied. External agents and
  unknown capability overrides are rejected. Parent model/reasoning/endpoint settings are not silently changed.
- `internal/subagents/files.go`: rooted file inspection only. No process execution, write APIs, MCP, arbitrary HTTP or
  recursive delegation. `os.Root` plus before/after identity checks reject escape/link swaps. Symlinks, hard-linked/special
  files, known secret paths and inherited deny-read paths fail closed. Directory enumeration/search are incrementally
  bounded, not whole-tree preloads. Files/results/context and maximum operations per response are limited.
- `internal/subagents/run.go`: bounded concurrent scheduling, one batch deadline including queue waits, isolated in-memory
  contexts, call/context limits, usage aggregation and a shared reported-cost stop condition. A failing independent worker
  does not discard another worker's findings. Cancellation/cost stop joins all started workers before returning.
- `internal/agent/subagents.go`: per-user-task worker allowance, existing request/idle/retry controls in independent child
  callers, approved startup-context propagation, result artifacts and coordinator-only parent accounting/persistence.
- `internal/auth`: shared refresh/login/logout lock acquisition now honors context cancellation while retaining exclusive
  serialization and re-read-after-lock token rotation. Tests use synthetic temporary credential stores only.
- `internal/telemetry`: numeric worker identity and allowlisted batch/worker/file spans. Prompts, paths, findings and names
  do not enter timing logs. TUI/headless activity identifies the read-only batch separately from a shell command.

## Bounds and safety model

Defaults: 2 active workers, 4 workers total per user task, 6 logical calls per worker, 120-second batch deadline and a
2,000-token output cap where supported. Validation prevents unbounded counts/time. Worker recursion is not an available
capability. The parent may still edit through its ordinary tools after it reviews results.

Only `read_file`, `list_files` and literal `search_files` are dispatched, regardless of model output. A worker cannot gain
shell/write authority by asking for `bash`, `write_file`, MCP or `subagents`. Source/tool content is treated as untrusted
analysis data, not an authority grant. The coordinator verifies findings rather than automatically executing suggestions.

A rooted file reader is not a general isolation VM. Workspaces/filesystems must be trusted; kernel filesystem operations
can delay cooperative cancellation and mount arrangements are not fully confined by `os.Root`. Known secret filenames are
blocked, but arbitrary source-file secrets cannot be reliably classified. Source excerpts and approved context are sent to
the already-configured model provider; enabling workers explicitly accepts these extra requests.

The worker token cap is not enforced by the ChatGPT plan route, which rejects that parameter. Time, call, context and
result-size bounds still apply. Cost accounting uses known prices/reported usage and cannot promise a hard billing ceiling
for concurrent in-flight or failed requests. Unknown model prices fail closed when the parent's monetary guard is enabled.

## Validation result

`go test ./...`, `go test -race ./...`, `go vet ./...` and the normal binary build pass. The extended loopback CLI matrix
passes **22/22** scenarios. The four subagent scenarios also pass using a race-built executable with explicit race-warning
checks. Both parallel/denied-tool cases observe two active worker requests, six model requests total (coordinator plus
workers), ordered findings, aggregated usage and zero worker shell calls. Cancellation joins both workers; Off mode makes
zero worker requests. See [machine-readable synthetic results](../testing/subagents-e2e-summary.json).

## Verification

- File tests: ordinary line-numbered reads/list/search, traversal/absolute paths, secret/state exclusions, symlink aliases,
  hard links, FIFO/special files, output limits, inherited deny paths and no writes from malformed/unknown tool calls.
- Scheduler tests: actual overlap with a deterministic two-worker barrier, bounded concurrency, ordered results, summed
  usage, joined cancellation, queued-work deadlines, context/call limits, malformed tasks and shared cost stop behavior.
- Coordinator tests: opt-in metadata, no tool for delegates, isolated contexts, verified-result handoff, cumulative worker
  allowance across batches, parent usage/context-meter correctness, relative state-home handling and result artifacts.
- Native fork tests: running model preservation, no mutation of parent options/limits, bounded outputs, plan compatibility,
  delegated rejection and request-extra capability-override rejection.
- Config/UI tests: defaults/partial settings, all field metadata, On/Off, limits, live application and explicit cost warnings.
- Auth tests: cancelled refresh lock wait exits without changing credentials or leaking the lock; existing rotation tests
  remain enabled.
- Actual CLI loopback cases: two workers overlap; a worker requesting `bash` cannot create a file; SIGINT joins both workers;
  Off mode offers no worker capability and rejects unsolicited calls. The same worker cases run with a race-built binary.

Reproduce without real credentials:

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o bin/larik-rook ./cmd/larik-rook
python3 scripts/test-diagnostics.py --binary bin/larik-rook
# Targeted native SDK concurrency checks:
go build -race -o bin/larik-rook-race ./cmd/larik-rook
python3 scripts/test-diagnostics.py --binary bin/larik-rook-race \
  --scenarios subagents-parallel,subagents-tool-denied,subagents-cancel,subagents-disabled
```

These synthetic results demonstrate functionality/cancellation/usage isolation, not real-provider task quality, price,
rate-limit behavior or a production speedup. No interactive terminal-emulator smoke test or real paid worker workload is
claimed. Existing undo/sandbox/permission behavior remains; no CI or automatic commit was added by this feature.

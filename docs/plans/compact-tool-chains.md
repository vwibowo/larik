# Compact TUI messages and grouped tool chains

Status: compact baseline implemented; see implementation notes below.

## Goal

Make Larik Rook's transcript easier to scan, with compact message spacing and grouped, summarized tool activity inspired by Codex and Claude Code. Preserve the assistant's explanation, keep running/error states visible, and make underlying commands and results inspectable. This is a presentation change, not an LLM-generated summarization feature.

## Baseline before implementation

- `internal/tui/tui.go` stores a flat list of `block` values. `renderBlock` renders each tool as a description plus up to three command lines; a separate output block shows the last eight result lines. Repeated tool calls therefore occupy substantial vertical space.
- `update` handles `toolStartMsg` and `toolEndMsg` independently, without an explicit call ID. `agent.Events` and `provider.Observer` expose string-only start/end callbacks.
- `refresh` caches rendered blocks and follows the bottom unless the reader has scrolled up. Streaming assistant text is kept separately until flushed.
- Arrow keys already edit input or browse prompt history; Page Up/Down scroll the transcript. New inspection controls must not steal these interactions or approval shortcuts.

## Proposed experience

Default, completed chain:

```text
› Find the source of the startup failure

  ▸ Explored startup flow · 4 tool calls

The failure comes from an unchecked configuration value …
```

Expanded chain (illustrative labels, only where metadata supports them):

```text
  ▾ Explored startup flow · 4 tool calls
    ✓ Read       internal/tui/tui.go
    ✓ Search     toolStartMsg · 6 matches
    ✓ Command    go test ./internal/tui · completed
    ✓ Read       internal/agent/agent.go
```

Active or failed chain:

```text
  ▾ Tools · 3 completed · 1 running
    … Command    go test ./internal/tui

  ▾ Tools · 3 completed · 1 failed
    ✗ Command    go test ./internal/tui · exit 1
      TestViewFollowsOutputUnlessScrolledUp failed
```

These examples are target layouts, not promises that existing events contain tool names, match counts, or exit codes. Use neutral `Tool`/`Command` labels and `finished` when authoritative metadata is unavailable. Never infer successful execution merely from an end callback.

### Layout and grouping rules

1. Keep user prompts and assistant prose as primary content. Reduce redundant blank lines, not Markdown structure inside assistant answers or code blocks.
2. Group consecutive tool calls within the same turn and narrative segment. Assistant prose, a new user turn, session changes, and significant notices/retries break a group. Never group across turns or reorder events.
3. Collapse completed groups by default to one summary row. Keep an active group header plus its running call visible; completed children stay hidden unless expanded. Keep failed/interrupted calls and a short diagnostic visible even when the rest is collapsed.
4. Expanded groups show one row per call; selecting a call opens its command/input and bounded output detail. Preserve existing output limits and truncation notices; do not introduce unlimited transcript retention.
5. Use deterministic summaries: description first, supported tool metadata second, sanitized command fallback last. Summaries are display-only and never alter provider context or stored conversation content.
6. Show useful operation categories only when known (read/search/edit/command/subagents). For heterogeneous or unknown chains, use `Tools · N calls` instead of inventing a narrative label. Include durations only when reliably measured.
7. Sanitize terminal controls, clip by display width, and handle multiline commands, Unicode, empty results, and very narrow terminals. Do not expose extra arguments or secret-bearing fields simply to enrich a summary.

### Inspection controls

- Add a tool-activity inspector, preferably reusing the existing picker/detail-pane patterns: navigate groups and calls, expand/collapse, inspect details, then return to the unchanged input draft.
- Provide a discoverable shortcut and help entry; finalize the key after checking current status-pane, picker, suggestion, and permission bindings. Do not assume transcript rows are already focusable.
- Offer an explicit expand/collapse-all action. Session-local expansion state is sufficient initially; persistent configuration and mouse hit targets are out of scope for the first version.
- Permissions always take precedence over inspection. Expansion and live updates must preserve the reader's scroll anchor; follow output only when already following the bottom.

## Implementation plan

### 1. Define a correlated tool lifecycle

- Introduce a small structured tool-event contract shared by agent/provider adapters and the TUI: call ID, optional parent ID, operation/name, description, safe display input, state, bounded result, optional execution outcome, and timing.
- Preserve IDs from delegated providers where available; generate IDs at native execution boundaries. Thread the same ID through start/end. Keep unknown outcomes explicit, especially for adapters with incomplete metadata.
- Audit native bash, subagent execution, and delegated adapters before migrating `agent.Events` and `provider.Observer`. Use compatibility wrappers during migration if necessary; do not correlate overlapping calls by arrival order.
- Distinguish cancellation, permission denial, execution failure, and normal completion only when the source reports them. Provider heartbeat/activity is not tool lifecycle data.

### 2. Build the display model and deterministic summaries

- Add tool-call and tool-group presentation types, likely in `internal/tui/tool_activity.go`, plus small pure summary helpers in `internal/tui/tool_summary.go`.
- Track stable group/call identities, lifecycle state, expansion state, and a render revision. Preserve chronological interleaving and boundary rules while assistant text streams.
- Generate short group summaries from operation counts and available descriptions. No extra provider calls, result-prose classification, or shell execution for summarization.
- Handle duplicate completion events, missing starts, and unfinished calls when a turn ends without losing transcript content or leaving permanent spinners.

### 3. Integrate compact rendering

- Update `update`, `renderBlock`, `flush`, and `refresh` in `internal/tui/tui.go` to project grouped tool activity instead of independent tool/output blocks.
- Keep ordinary assistant Markdown rendering intact; centralize inter-message spacing and tool indentation.
- Cache by width and content/expansion revision, invalidating only affected groups. Avoid rerendering completed history for every text delta or spinner tick.
- Preserve viewport position across expansion, resize, and asynchronous results using stable display anchors, not just the old numeric line offset.
- Verify how session resume/replay reconstructs tool activity. Where historical metadata is missing, render a neutral fallback without changing persisted transcripts.

### 4. Add inspection and help

- Implement group/call navigation and a bounded detail view using established TUI patterns.
- Show description, command or safe input, known outcome, available timing, and retained result. Clearly label clipped or unavailable content.
- Preserve input focus/draft, approval priority, cancellation, prompt history, and existing scroll controls.

### 5. Test and validate

- Unit tests: summary fallback, width-aware clipping, sanitization, grouping boundaries, lifecycle correlation, parallel calls, unknown outcomes, failures, interruption, and late/duplicate events.
- Rendering tests: collapsed/expanded/running/failed groups; long commands; empty output; Unicode; narrow terminals; adjacent Markdown and streaming text.
- Interaction tests: inspector open/close, expansion, permission takeover, session switching/resume, preserved input draft, scrolled-up updates, and collapse/expand anchoring.
- Extend existing TUI layout/follow-output tests and streaming/coalescing tests. Benchmark long histories, repeated unchanged refreshes, and large streams against `internal/tui/performance_test.go` before/after.
- Run affected package tests, then `go test ./...`. Manually exercise native and delegated providers, cancellation, resize, and a long tool-heavy turn.

## Acceptance criteria

- A completed successful ten-call chain occupies one summary row by default rather than command/output blocks per call.
- Running work is identifiable; failed/interrupted work cannot disappear into an apparently successful summary. Missing outcome metadata remains visibly neutral.
- Every retained command/result is inspectable without sending another model request.
- Tool activity never crosses user-turn or assistant-narrative boundaries and remains correctly correlated under overlap.
- Scrolling up stops auto-follow; expansion and resize do not unexpectedly jump the reader to the bottom.
- Input, permissions, Markdown answers, session operations, and bounded streaming retain existing behavior.
- Long-history refresh benchmarks show no material regression; completed groups use cached rendering.

## Scope and rollout

Implement in reviewable slices: correlated lifecycle and tests; grouping/summaries; compact rendering; inspection/scroll anchoring; regression/performance validation. Keep provider behavior and stored conversation semantics unchanged. Defer persistent density settings, AI-written summaries, full subagent task trees, and clickable transcript rows until the compact baseline is validated.

## Implementation notes

- Added correlated `provider.ToolEvent` metadata for native bash, aggregate subagents, Claude Code, and ACP; kept legacy callbacks compatible. Native shell outcomes use process results rather than parsing output text.
- Added compact grouped rendering, category counts, lifecycle/unknown-outcome handling, bounded/sanitized retained details, revision invalidation, and block-based scroll anchoring.
- Added Ctrl+O and `/tools`: group selection with `[`/`]`, scrollable details, Enter expansion, and `a` toggle-all. Permissions close the inspector and retain priority.
- Session replay remains message-only because historical items do not carry this display lifecycle. Per-worker trees, persistent density settings, click targets, and richer historical reconstruction remain deferred.
- ID-less lifecycle reports are explicitly displayed as uncorrelated events with unknown outcomes; they are never matched by arrival order. A missing terminal event on a normal turn end also remains unknown.
- Automated coverage includes native success/nonzero/cancellation, delegated call IDs, out-of-order/duplicate/orphan events, grouping boundaries, sanitization/width limits, inspector/draft/permission behavior, and scroll anchoring.

### Validation

- `go test ./...`: passed.
- `go test -race ./internal/tui ./internal/agent ./internal/provider`: passed.
- `git diff --check`: passed.
- Apple M3, `go test ./internal/tui -run '^$' -bench 'Benchmark(StreamRefresh|CompactToolRefresh)' -benchmem -benchtime=150ms`: unchanged refreshes allocate nothing; the 1,000-group cached refresh measured about 1.4 ns/op. Changed-stream cases measured approximately 0.51 / 3.19 / 11.79 ms for 4 / 64 / 256 KiB, versus 0.51 / 3.20 / 11.83 ms in an isolated HEAD baseline. These short samples show no material regression, not a precise speedup claim.
- Credential-free PTY terminal smoke testing passed at 80, 40, and 24 columns, covering expansion, preserved drafts, permission priority, live-result scroll anchoring, cancellation, and clean exit. See [smoke-test results](../testing/compact-tool-chains-smoke.md). Live/paid providers and a human GUI-terminal check were not exercised.

### Terminal polish follow-up

- Singular call/event counts, a first-useful-line failure diagnostic, and adaptive inspector help keep narrow layouts compact and usable.
- Added `scripts/test-tui-smoke.py` and a safe scripted-provider fixture under `internal/tui/testdata/terminal-smoke` for repeatable testing without personal config or credentials.
- The follow-up passed the full test suite and TUI race checks. Screen snapshots and raw trace were written to `/tmp/rook-tui-smoke` during validation.

### Screenshot-feedback polish

- Removed duplicated call/operation totals: command-only headers use `Ran N commands` (or `Running`), while fully known mixed chains list their operation counts once. Narrow headers prioritize outcomes over the breakdown.
- Removed repeated categories from child rows and bounded preview labels to 48 display columns at word boundaries; full labels remain inspectable.
- Added one blank line at tool/prose boundaries, including streaming, and a priority-aware `Ctrl+O details` footer hint with a short `Ctrl+O` form.
- Extended tests for summary fallback, retained full descriptions, boundary spacing, warnings/width constraints, and scroll anchoring; reran the full suite, TUI race checks, targeted vet, and PTY smoke test.

### Clickable message actions

- Added committed-message hit testing, release-only clicks (no drag activation), background highlighting, and clickable action menus. Ctrl+G/F6 or `/messages` supplies the keyboard path without stealing normal prompt-history navigation.
- Added read-only full-text Review, OSC52 copy commands with an explicit support limitation and 1 MiB limit, and a native-selection fallback in Review. Tool-group Review is a stable snapshot; the existing tool inspector remains live.
- Added tool-group expand/collapse, retained commands/output copy, and safe Edit & resend (load only, blocked during work, confirmation before replacing a draft, safe Keep default).
- Permission requests dismiss message UI, cancellation remains available, selection pauses auto-follow, and session switches clear selection references. Closing actions does not arm double-Esc rewind.
- Extended the PTY smoke runner with message/action-row clicks, drag rejection, Review and clipboard payload checks, input-draft confirmation, and Review/permission takeover. Added narrow-layout, Unicode/scroll hit testing, clipboard limit, resize, lifecycle, and keyboard regressions.

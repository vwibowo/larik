# Compact tool-chain terminal smoke test

Result: **passed** on macOS using the real Bubble Tea application in a PTY, a
local scripted provider, and pyte 0.8.2 for inspecting rendered screens. No API
credentials, model requests, real tool commands, or personal application config
are used. This tests terminal behavior, not live-provider compatibility or latency.

## Reproduce

From the repository root (Go and Python 3.9+ required):

```sh
python3 -m venv /tmp/rook-tui-smoke-venv
/tmp/rook-tui-smoke-venv/bin/python -m pip install pyte==0.8.2
/tmp/rook-tui-smoke-venv/bin/python scripts/test-tui-smoke.py \
  --artifacts /tmp/rook-tui-smoke
```

The runner builds `internal/tui/testdata/terminal-smoke` into a temporary directory,
starts it on a pseudo-terminal, sends real key sequences, resizes the terminal,
and records 19 screen snapshots, `report.json`, and `terminal.raw` in the artifact
directory. The fixture uses a temporary session and deletes it on clean exit.
The synthetic permission prompt does not authorize any real execution.

## Verified behavior

| Scenario | Result |
| --- | --- |
| Twelve completed calls | One collapsed row, with 8 reads, 3 searches, and 1 command |
| Ctrl+O while input contains a draft | Inspector opens; draft remains intact after Esc |
| Retained command and output inspection | Synthetic input and output are visible |
| Enter expansion and `a` toggle-all | Transcript switches between collapsed and expanded rows |
| 80-, 40-, and 24-column layouts | Inspector fits the screen; expansion and exit controls remain visible |
| Failed call | Failure count, call label, and one useful diagnostic remain visible |
| Incoming approval during inspection | Inspector closes and the approval picker takes precedence |
| `[` / `]` group selection | Correct group's retained details are shown |
| Page Up during incoming tool results | Reading position stays stable as background calls finish |
| Expansion below the reading anchor | Previously visible content stays in place |
| Ctrl+C from the inspector | Work stops; the pending call is marked interrupted |
| Page Down after cancellation | Bottom/follow mode is restored |
| Click assistant message | Highlights it and opens a clickable action menu |
| Drag across message | Does not activate actions |
| Review | Read-only full text, native selection enabled, no model request |
| Copy message | Emitted OSC52 payload matches the full retained message |
| Tool-group actions | Copy commands excludes output; correct group's details open |
| Edit & resend with unsent input | Confirmation protects draft; Keep current draft is the default |
| Ctrl+G selection | Keyboard selection/actions preserve the draft |
| Approval during message Review | Review closes and approval takes priority |
| `/clear` after a conversation | Old messages/tool groups disappear; a new-chat notice is shown |
| First prompt after `/clear` | Scripted provider receives one fresh user message, not the old chat |
| Ctrl+D at idle | Application exits cleanly |

Representative compact transcript:

```text
› chain
  Inspecting the synthetic project.

  ▸ Tools · 8 reads, 3 searches, 1 command

  Inspection complete: all twelve fixture operations finished.

› failure

  ▸ Ran 1 command · 1 failed
    ✗ Trigger a harmless intentional failure to…
      FAIL: synthetic fixture test
```

At 40 columns the inspector uses two help rows, rather than clipping away the
exit and expansion controls:

```text
[/] group · Enter expand · a all
↑↓/PgUp/PgDn scroll · Esc back
```

## Changes from the first smoke run

- Corrected singular summary grammar (`1 call` / `1 event`).
- Kept failure previews to the first nonblank diagnostic line, without consuming
  space on a separate line-count annotation. Full retained output stays inspectable.
- Made inspector help width-aware and changed `Enter expand` to `Enter collapse`
  when the selected group is already expanded.
- Added Go regression tests for those details and narrow input borders.

## Screenshot-feedback polish

- Command-only groups use `Ran 4 commands · 1 failed`, without repeating the total as a separate call count. Active groups use `Running`; unknown outcomes stay explicitly neutral.
- Mixed groups list operation counts once. Narrow headers fall back to total calls so failure/running indicators remain visible.
- Transcript labels omit the repeated category and cap previews at 48 display columns, shortening at word boundaries. The inspector keeps the full description, command, and retained output.
- One blank line separates tool activity from surrounding prose, including streamed answers, without doubling existing user-message spacing.
- The footer advertises `Ctrl+O details`, compacted to `Ctrl+O` when space is tight. Warnings, shell authority, and context keep higher priority.
- Full tests, TUI race checks, targeted vet, and the PTY smoke test passed after these changes. The smoke test also checks shortcut visibility at 40 columns and full descriptions in the inspector after preview truncation.

The screen harness also explicitly handles CSI scroll-up/scroll-down and clamps
tab movement after shrinking the screen: pyte 0.8.2 does not handle those renderer
behaviors itself. A harness self-check covers them so emulator artifacts are not
misidentified as application bugs.

## Other validation and limitations

- `go test ./...`: passed after polish.
- `go test -race ./internal/tui`: passed after polish.
- `git diff --check`: passed.
- Earlier native and delegated provider integration tests and targeted race checks
  remain part of the compact-tool-chain baseline.
- User-supplied screenshot feedback informed the summary/spacing polish. No dedicated live-provider compatibility suite was run.
- Historical session replay remains message-only; this pass does not add tool
  detail persistence or nested per-worker task trees.

## Message-action implementation coverage

The PTY runner now sends SGR mouse press/release and drag sequences, clicks action
rows, inspects Review, decodes emitted OSC52 payloads, protects a real input draft,
and verifies that an incoming approval takes over Review. It records four additional
screens: `13-click-message-actions`, `14-review-read-only`, `15-tool-group-actions`,
and `16-protect-unsent-draft`. It validates the clipboard protocol output, **not**
that a host OS clipboard accepted the request.

Go tests additionally cover soft-wrapped Unicode hit testing, scrolled coordinates,
resize-invalidated presses, menu/review layouts at narrow widths, keyboard navigation,
copy-size limits, full retained command/output separation, cancellation, live-edit
guards, session-reference cleanup, paused auto-follow, and Esc/rewind isolation.
Tool Review is a snapshot at opening; View tool details remains the live inspector.

## Fresh chat command

The runner ends by invoking `/clear`, recording `17-clear-new-chat`, sending a
fresh prompt, and recording `18-clear-fresh-context`. The synthetic provider
checks that the request contains only the new user message. Production session
creation is additionally covered by CLI-layer tests: distinct persisted session
IDs, zeroed context/usage, unchanged old transcript, old-session resume listing,
new writer lock/old lock release, pending-message isolation, preserved runtime
settings (including Plan mode), and failure atomicity. Local ACP/Claude Code
fixture tests verify that rebinding starts fresh conversations while retaining
the selected model and old remote-session records.

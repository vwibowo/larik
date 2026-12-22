# Real-task timing capture: preflight

Status: **waiting for an authenticated real-task run**. No live provider run was performed and there is no production
latency diagnosis yet.

## Observed

- The current configured/default provider is OpenAI, using the official HTTPS endpoint.
- None of the inspected model, authentication, reasoning or performance keys was explicitly present in the saved config;
  built-in defaults apply to those keys. The provider/model that actually runs must still be confirmed from the new session.
- `debug_timings` therefore defaults to Off.
- No `sessions/*/timings.json` reports were found under the current state directory during this preflight.
- `OPENAI_API_KEY`, the selected key variable, is not available in this command environment.
- Stored credential files were not inspected or copied. Saved configuration and runtime code were not modified.
- This environment restricts writes to the workspace/session/temporary/cache locations, so an ordinary run that creates a
  session under the user's normal state directory must be made from the user's terminal, not assumed to work here.

A saved ChatGPT sign-in or API key may exist outside this environment; this preflight makes no assertion about its contents
or validity. It intentionally does not work around credential or filesystem restrictions. Synthetic benchmark reports from
the earlier review are not substitutes for the missing real-task trace.

## Required next action

From a normal terminal in the project:

```sh
./bin/larik-rook config
```

1. Open **Performance & diagnostics**.
2. Set **Record task timings** to **On**, then **Review & save**.
3. Run the same task that previously felt slow, using the same provider/model and fresh/resumed-session choice. Do not
   change reasoning effort or compaction at the same time: establish an attributable baseline first.
4. Note whether the slow period was before first text, during a command, or after final text/while finalizing undo.
5. Preserve that task's `sessions/<session-id>/timings.json` before another recorded task replaces it. The root is
   `~/.larik-rook` unless `LARIK_ROOK_HOME` selects another directory.

Provide only the timing report path, provider/model, whether the session was fresh/resumed, and the stage where it stalled.
**Do not share API keys, auth.json, environment secrets, raw command output or the transcript.**

## Analysis when the report is available

- Verify task wall time and final outcome, and check for omitted events.
- Inspect provider attempts, first byte/event/text, retry waits, tools/approval waits, compaction, snapshots and persistence.
- Treat phase spans as inclusive/overlapping; do not sum them into wall time or call client-side attempt time pure server time.
- Inspect UI timing only if captured in the TUI; a headless run cannot diagnose terminal-emulator latency.
- Choose the next optimization from the dominant measured path. No model/quality changes or shell parallelism are justified
  by this preflight alone.

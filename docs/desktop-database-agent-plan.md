# Plan: agents share a Database pane with the user

Status: implemented. Open questions below remain open.

## Goal

Today an agent's `pane N query` runs off to the side (`internal/desktop/plugins/database/control.go`). The rows come
back to the agent, but the pane does not change, and the agent cannot see what the user ran. This plan adds two pane
actions so the agent and the user work in the same pane:

```sh
larik desktop control pane 14 draft --sql 'SELECT …' [--profile P] [--execute]
larik desktop control pane 14 results [--result active|query|data] [--limit N] [--timeout S]
```

- `draft` puts SQL in the pane's editor. With `--execute`, it also runs the SQL there, but only if it is a read query.
- `results` returns what the pane shows: the SQL behind the result, its columns and rows, and any notice or error.
  It can also wait for a running query to finish.

Together they allow: the agent proposes a query → the user reviews it, edits it, and runs it → the agent reads the
result. They also allow the reverse: the user runs a query → asks the agent "why these rows?" → the agent reads them.
This follows *complete for the human*: the work is visible in the pane, and there is no new model tool or prompt text.

## Safety rules (unchanged promises)

1. **Agent access per profile.** Both actions fail unless the pane's connection (or `--profile`) has **Agent access**.
   A pane on another connection reveals nothing to the agent, not its editor text and not its results.
2. **Agents stay read-only.** `--execute` runs only if `database.IsReadQuery(sql, driver)` passes, a single statement,
   and only through `Manager.Query(…, agent=true)`, which is the same read-only path `pane N query` uses. For any other
   SQL, the draft is placed in the editor and the response says `"executed": false, "needsUser": true`. The user then
   presses Run themselves, and the destructive-statement confirmation and Trust setting apply as they do today. An
   agent can therefore never cause a write, even on an editable connection.
3. **Bounds.** Results are capped at 500 rows and 1 MiB of values, the same as `query`. `--sql` is capped at 64 KiB.
   The cap holds for whatever the user loaded, so a 500-row grid with large values is truncated with
   `"truncated": true`.
4. **The user's work is not lost.** `draft` replaces the editor text with `Buffer.Set`, which is one undo step in
   MyGo beta.16 (`ui/editor/buffer.go:380`), so ⌘Z brings the user's text back. `draft` fails without changing
   anything while:
   - a query is running (`QueryLoad.Busy`),
   - a destructive confirmation is waiting (`ConfirmSQL != ""`),
   - the connection form is open (`Editing`),
   - or `--profile` would switch connections while grid edits are staged (`Edits.Count() > 0`).
5. **Focus.** `draft` does not take keyboard focus or raise the window. It opens the editor (`EditorCollapsed = false`)
   and selects the Query results tab, so the user sees the change.
6. Returned rows are untrusted data. The skill and docs already say so; the new actions are added to that sentence.

## Changes

### `internal/desktop/plugins/database/` (pane plugin)

- `plugin.go`: add `"draft"` and `"results"` to `Actions`. The lane stays `ControlWorker`.
- `state.go`: add `SQL string` to `ResultView`. This is the statement that produced the result. Today `Query` is
  cleared for non-read statements, so a result cannot say where it came from. Set it in `Runtime.RunSQL` on success,
  and leave it empty for table data, which uses `Source`, `Schema`, `Table`, `Filter` and `Sort`.
- New `agent.go`:
  - `func Draft(r Runtime, req DraftRequest) (DraftResult, error)`: runs on the UI thread. It checks rule 4, sets the
    buffer, opens the editor, and, for `--execute` on a read query, calls a new `Runtime.RunAgentQuery(sql)`.
    `RunAgentQuery` is `RunSQL` with `Manager().Query(ctx, profile, sql, DefaultRows, true)`. The result shows in the
    pane and goes into recent queries, just like a run by the user.
  - `func Snapshot(d *State, which string, limit int) (ResultSnapshot, error)`: runs on the UI thread. It copies the
    chosen `ResultView` into a plain struct (deep-copied rows, cut to `limit` and to `data.MaxBytes`), so encoding can
    happen off the UI thread.
  - `ResultSnapshot` JSON: `profile, driver, result ("query"|"data"), draft (editor text), sql, source, schema, table,
    offset, filters, sort, columns, rows, truncated, rowCount (when known), selectedRows, notice, error, running,
    elapsedMs`. Staged grid edits are not merged in. Rows are what the database returned, plus
    `"stagedEdits": N` when edits are staged.
- `data/`: export the existing 1 MiB cut as `data.Bound(result Result, limit int) Result`, so `Snapshot` and `bounded()`
  use one rule. Add `Manager.AgentAllowed(name) bool`, which wraps `profile(name, true)`.

### `internal/desktop/control_agent.go` (host)

- In `handleControlRead`, before the generic `databasepane.Control` call, handle `database.draft` and
  `database.results` inside the existing `win.Update` closure, where the pane is already resolved and authorized:
  - `draft`: call `AgentAllowed`. If `--profile` is given and differs from the pane's, call
    `a.databaseSwitchProfile`. Then call `databasepane.Draft(a.databaseRuntime(p), …)` and `a.changed()`.
  - `results`: call `AgentAllowed(d.Profile)`, then `databasepane.Snapshot`.
- `results --timeout S` (at most 240 s, as `pane N wait` allows): when the snapshot says `running`, repeat it on the UI
  thread every 150 ms until the query finishes or time runs out. Then add `"timedOut": true`. Polling a snapshot keeps
  `Runtime` free of new callbacks. A wait can be added later if polling ever shows up in a profile.
- `control.go`: add `Result string` and `Execute bool` to `controlRequest`.

### `cmd/larik/desktop.go` (CLI)

- Flags: `--execute` (bool, `draft` only) and `--result` (`active|query|data`, `results` only). `--run` is already the
  terminal's string flag, so it is not reused.
- Allow `--timeout` for `pane.results` as well as `pane.wait` and `events`.
- Reject `--execute` and `--result` on other actions, in the same style as the existing `--run` and `--until` checks.

### Skill and docs

- `internal/desktop/skill/skill.go`: one line each for `draft` and `results` under the Database examples, plus a note:
  "draft --execute runs read queries only; for anything else the user runs it".
- `docs/desktop-control.md` § Database and Files: the two commands, their JSON, and the safety rules above.
- `docs/desktop.md`: one sentence saying an agent can fill the SQL editor and read the pane's results on connections
  with Agent access.

## Tests (no network, `LARIK_HOME` in a temp dir, SQLite profile as in `TestControlFilesRootAndDatabaseBound`)

`internal/desktop/plugins/database/agent_test.go`:

- `Draft` sets the buffer as one undo step: ⌘Z restores the old text.
- `Draft` refuses during a running query, a pending confirmation, the open form, and a profile switch with staged edits.
- `--execute` on `SELECT` runs through the read-only path: the result shows in `Results[QueryResult]`, `SQL` is set,
  and history is updated. On `DELETE FROM t` it does not run, returns `needsUser`, and leaves the draft in place. On a
  multi-statement script it does not run.
- `Snapshot` cuts to `limit` and to 1 MiB, sets `truncated`, and deep-copies rows, so changing the state afterwards
  does not change the snapshot.

`internal/desktop/control_agent_test.go`:

- Both actions fail on a profile without Agent access, and on a pane that is not a Database pane.
- `results` on a pane whose user switched to a non-agent connection returns an error and no rows.
- `results --timeout` returns once the query finishes, and returns `timedOut` against a query that keeps running.

`cmd/larik`: flag validation for `--execute`, `--result`, and `--timeout` on `results`.

`TestDesktopStaysOutOfTheAgent` must still pass: all of this lives under `internal/desktop/...`.

## Order of work

1. `data.Bound` and `AgentAllowed`, with tests (no behavior change).
2. `ResultView.SQL` and `Snapshot`, then the `results` action without `--timeout`. This alone answers "can the agent
   read what I ran".
3. `Draft` without `--execute`.
4. `--execute` (read-only) and `results --timeout`.
5. CLI flags, skill text, docs, then `gofmt`, `go vet ./...`, `go test ./...`, and `graphify update .`.
6. Manual check in an isolated Desktop (`LARIK_DESKTOP_DIR`, with `LARIK_DESKTOP_CONTROL` unset): an agent in a
   terminal pane drafts, the user runs, and the agent reads.

## Open questions

- ~~Should `draft` without `--profile` on a pane with no connection pick the only agent-access profile, or fail?~~
  Decided: it connects the pane to the only agent-access connection, and names them when there are several.
  `pane open database --profile P` opens a new pane already connected.
- Should a draft placed by an agent be marked in the pane (for example "Drafted by `<agent>`" in the editor footer
  until the user edits it)? Proposed: yes, as a small follow-up. It makes clear where the text came from.
- Should `events` emit `pane.database.result` when a query finishes, so an agent can be told instead of calling
  `results --timeout`? Proposed: later, if agents end up polling.

# Larik Desktop control for agents

`larik desktop control` is the common CLI for a Larik agent, another coding agent, or a script to use the visible Larik Desktop window. It returns JSON. Agent harnesses can wrap these commands in their own skill or plugin; no harness-specific protocol is required.

Start Desktop with `larik desktop`, then run:

```sh
larik desktop control --agent my-agent workspace list
```

The first command for an agent name asks for consent in the Desktop window. After approval, the CLI stores a random credential in Larik's private user data directory and sends it over the owner-only local socket. Later commands reuse it without putting it in process arguments. Denial leaves no grant. Revoke it with `larik desktop control --agent my-agent access revoke`; Desktop asks for confirmation and invalidates the credential. A missing credential for an existing grant requires revocation before requesting access again. The grant controls this Desktop interface; it does not replace the calling agent's own permission checks. All processes under the same OS account can access that account's files, so this grant is a consent control, not isolation between mutually hostile same-user processes.

Use `--agent` with a stable lowercase name for each integration. If omitted, the name is `larik`. The grant needs the window to be open. The retired classic Desktop API and tools are not used.

## Pane commands

`workspace list` returns tabs with stable numeric IDs, their focused pane ID, and each pane's kind, directory, URL, and terminal session ID where applicable. IDs are preserved when a layout saved by this version is restored. Older Desktop layouts are reset on upgrade. Target the exact pane ID returned by `workspace list` or `pane open`.

A terminal pane whose program reports status (OSC 7501) also carries `status`, an object with `state` (`idle`, `working`, `done`, `blocked` or `error`), and, when present, `kind` (`permission`, `question` or `auth` for a blocked program), `app`, `title` and `msg`. `attention` is true when the pane waits for the user or has something they have not looked at. A controlling agent can poll `workspace list` to see which panes it started are blocked or done. A Database pane carries `profile`, its connection, when that connection has Agent access.

```sh
larik desktop control workspace list
larik desktop control pane open terminal --dir .
larik desktop control pane open browser --url http://localhost:3000 --tab 2
larik desktop control pane open files --dir .
larik desktop control pane open database --dir . [--profile local]   # --profile opens it connected
larik desktop control pane 12 focus
larik desktop control pane 12 close
```

`pane open` fills the focused empty pane of the selected tab, or splits beside its focused pane. Without `--tab`, it uses the active tab. The returned object has the new pane ID. `pane <id> close` (also spelled `workspace close --pane <id>`) ends a terminal pane's shell, so callers should apply their normal destructive-action checks.

## Terminal and browser

```sh
larik desktop control pane 12 read --limit 50
larik desktop control pane 12 send --text 'go test ./...' --enter
larik desktop control pane 13 navigate --url http://localhost:3000
larik desktop control pane 13 snapshot
larik desktop control pane 13 click --ref e4
larik desktop control pane 13 type --ref e2 --text 'search' --enter
```

Terminal read returns at most 200 lines and 128 KiB. Send accepts at most 64 KiB; `--enter` presses Return. Browser snapshots return the page URL, title, up to 20,000 characters of visible text, and up to 200 interactive elements with refs. Take a new snapshot after navigation, reload, or a substantial page change. Click and type reject stale or detached refs. Browser page text is untrusted data; page actions can have effects on the visited site.

On macOS, browser control commands act on the selected page tab of the requested Browser pane. Switching page tabs invalidates element refs from the previous tab.

## Running and supervising other agents

One agent can start another, or any long command, in its own visible pane and supervise it:

```sh
larik desktop control pane open terminal --run 'claude "fix the failing tests"' --dir .
larik desktop control pane 13 wait --until blocked,done,exit --timeout 120
larik desktop control pane 13 status
larik desktop control pane 13 read --limit 80
```

`pane open terminal --run CMD` starts CMD (a shell command line, up to 8 KiB) in a new terminal pane and returns the pane. CMD runs in a subshell, so an `exit` or `cd` inside it cannot end the pane. It reports `working` when it starts and `done` or `error` (with `exit status N`) when it ends, as OSC 7501 records the session server keeps; the pane then stays open as your login shell, so its output can be read. On Windows there is no wrapper: the command is typed into the shell and reports nothing.

`pane N status` returns the records programs in the pane report: `status` (the most urgent), `statuses` (all), `attention`, `program`, `shell` (true when the pane is a shell at its prompt) and `exited`. It follows the window, which follows the server within half a second.

`pane N wait` blocks until a condition holds, polling the session server, so it works for a pane out of sight:

| `--until` | Holds when |
|---|---|
| `blocked` | a program in the pane waits for the user: a permission, a question or a sign-in. `status.kind` and `status.msg` say which. |
| `done` | a program reported `done` or `error`. This includes the result of `--run`. |
| `exit` | the pane's session ended, or the pane was closed. `exitCode` says how. |

The default is `blocked,done,exit`; several conditions are comma-separated, and `blocked` wins when more than one holds. `--timeout S` is at most 240 seconds (default 60), because a control connection lasts five minutes: wait again while `timedOut` is true. `--new` ignores a `done` or `error` result that was already there when the wait began, which matters in a pane that has run something before. The response has `matched` (empty on a timeout), `timedOut`, `exited`, `waitedMs`, `status` and `statuses`.

Only a program that reports status can be `blocked`. Larik does; other agents do when they speak OSC 7501. Any program started with `--run` still gives `done` or `error` when it ends. Waiting for `blocked` or `done` needs a session server from this version: with an older one that is still running, quit Desktop with Quit and End All Sessions and start it again.

### Having a worker report back

With `--report-to`, Desktop tells the supervising agent when the worker needs it or ends, so the supervisor does not have to poll:

```sh
larik desktop control pane open terminal --run 'larik -p "review the diff"' --report-to self
```

`--report-to` takes a pane ID, or `self` for the pane of the terminal the command runs in (its `LARIK_DESKTOP_SESSION`). Desktop types one line into that pane's input and presses Return, so the supervisor reads it as its next message:

```
[Larik Desktop] pane 13 (larik) finished. Read it with: larik desktop control pane 13 read --limit 60
```

The events are a program waiting for the user (`is waiting for you (permission|question|auth)`), finishing or failing a turn, and a `--run` command exiting (`exited normally`, `exited with status N`, `failed`). Several that arrive together share one line.

Typing into another program is only safe where Desktop knows what it is doing, so it is strict about when:

- The supervisor's pane must **report its status** (OSC 7501; Larik does). Otherwise `pane open` fails and nothing is created. A supervisor that doesn't report must use `wait`.
- The line is typed only while the supervisor is **idle or has finished or failed a turn**: never while it works, and never while it waits at a permission prompt, where a letter or a digit would answer it.
- The supervisor's pane must have had **no input for 5 seconds**, so the line does not land in text a person is typing. A half-written prompt left idle for longer can still be joined by the line; keep the supervising pane to the agent.
- The line is built from fixed words, the pane number, the program's name if it is one short token, and the enumerated state. Nothing else a worker reports (its message, title or output) is typed, so a worker cannot put its own words in the supervisor's prompt.

Reports are held in the window: they are lost when Desktop quits, and only panes opened with `--report-to` send them. The supervisor still has `wait` and `status` for anything it needs to check.

`--run` and `send` type a command line into a shell, so they are as powerful as running that command yourself: keep your own permission checks on them. Larik's own permission rules judge the command line after `--run` or `--text` as if it were typed in its bash tool.

## Events

`events` streams what changes in Desktop's panes, one JSON object per line, until you stop it. Use it to react without polling `workspace list` or `wait`:

```sh
larik desktop control events                 # from now on, until interrupted
larik desktop control events --pane 13       # only pane 13's events
larik desktop control events --since 42      # the events after seq 42, then follow
larik desktop control events --once          # the next batch, then exit
```

Each event has `seq`, `time`, and `type`, and, where they apply, `tab`, `pane`, `kind` (the pane kind), `status` (as in `workspace list`), `program`, `attention`, and `reason`. The types are:

| Type | When |
| --- | --- |
| `pane.opened` | A pane appeared. |
| `pane.kind` | An empty pane became a terminal, browser, Files, or Database pane. |
| `pane.status` | The status the pane's programs report changed. `idle` means none is reported any more. |
| `pane.program` | The program in the foreground of a terminal changed. It is empty when the shell is back at its prompt. |
| `pane.attention` | The pane started or stopped needing the user. |
| `pane.closed` | A pane closed. `reason` is `user`, `exit` (its program ended), or `control`. |
| `focus` | Another pane came to the front. |
| `gap` | Events after `--since` were dropped before you asked. Read `workspace list` to catch up. |

Desktop keeps the last 1024 events. `seq` numbers start again when Desktop restarts. Each request waits up to 30 seconds for an event (`--timeout`, at most 60), and the CLI asks again right away, so `events` without `--once` runs until it is interrupted. Desktop finds changes when it hears from the session server, about twice a second, so an event can arrive up to half a second after the change. `events` needs the same grant as the other commands.

## Task board

The task boards of the Workspaces ([docs/desktop.md](desktop.md#workspace-an-ai-team-with-a-task-board)) take commands too. Desktop tells each worker agent these commands in its prompt, with `--agent team`; any other agent can use them under its own name.

```sh
larik desktop control task workspaces                 # the Workspaces: id, name, dir, and how many tasks
larik desktop control task list [--role engineer] [--workspace 2]     # every task, or one Workspace's, briefly
larik desktop control task 12 show                    # one task in full, with its history
larik desktop control task roles                      # the team's roles: handle, name, agent, model, command
larik desktop control task add --role engineer --title "Upgrade React" --text "to v19; fix what breaks" --dir ~/Code/app
larik desktop control task done --text "upgraded; tests pass"     # in a worker: ends its own task ($LARIK_TASK_ID)
larik desktop control task fail --text "needs a newer Node"
larik desktop control task 12 approve --text "ready"   # review
larik desktop control task 12 reopen --text "add a test for the new API"
larik desktop control task 12 retry|cancel|remove
larik desktop control task claim --role qa             # take the next queued QA task yourself
```

`task add` puts the task in the queue: Desktop starts it, as the role's command in its own session, when a worker is free and its repository is not busy. `--dir` defaults to the folder the command runs in, and a relative one is relative to it. The task goes on the board of the Workspace given with `--workspace`. Without it, a worker's task goes to the Workspace of its own task (`$LARIK_TASK_WORKSPACE`). Otherwise it goes to the Workspace whose folder holds `--dir`, the deepest one if several do, or to a new Workspace for that folder, which then shows in the sidebar. Its project's `.larik/workspace.json` decides its team. Tasks are JSON objects with `id`, `title`, `role`, `state` (`open`, `starting`, `running`, `needs-you`, `review`, `done`, `failed` or `canceled`), `workspace`, `dir`, and, where they apply, `branch`, `base`, `reviewOf`, `attempts`, `rounds`, `note` and `summary` (the branch's commits and diff size).

`task list` includes a derived `queue` object for queued (`open`) tasks, in both the full list and a single-task response. It is omitted once a task starts or leaves the queue. `queue.code` is for programs; `queue.message` is human-readable. Limit reasons include `used` and `limit`; repository reasons include `blockingTask`. For example:

```json
{"id":12,"state":"open","queue":{"code":"repository-busy","message":"Repository busy — task #7 still holds it","blockingTask":7}}
```

The usual codes are `paused`, `session-server`, `worker-limit`, `project-limit`, `role-limit`, and `repository-busy`. `pending` means the board or server connection changed since the last published dispatch round; `ready` means no admission blocker was found. Only the first blocker is reported, not every possible obstacle. Reasons refresh with dispatch (normally within two seconds), use the same admission checks as scheduling, and are not stored in `board.json` or task history. They describe **automatic dispatch**: an external claimant does not need Desktop's session server, but still obeys the other limits.

`task done` and `task fail` without an ID end the caller's own task, from `$LARIK_TASK_ID`. A worker's task also ends when its agent exits, so reporting is optional, but `--text` puts a summary on the board. `task fail` is terminal until a manual `retry`; unexpected process failures may retry automatically. `reopen` needs `--text` and fails without changing the task if appending the feedback and heading would exceed the 16 KiB instruction limit. `claim` is for an agent that runs on its own and pulls work, rather than one Desktop starts: it marks the task running under the caller's agent name, with no session or branch of Desktop's, and the claimer reports `done` or `fail` with the task's ID. Claims obey global Pause, global/project worker ceilings, role limits, and repository ownership. The repository must be clean; a dirty candidate moves to `needs-you`. A successful claim reserves its repository even though Desktop does not create a branch for it. It returns `{"claimed": false}` when no eligible task is available, including when a limit or another task blocks the queued work. These commands work while the Desktop window is open, like the rest of this interface; the board itself keeps running while the window is closed.

## Database and Files

```sh
larik desktop control pane 14 profiles
larik desktop control pane 14 schema --profile local
larik desktop control pane 14 rows --profile local --schema main --table users --limit 50
larik desktop control pane 14 query --profile local --sql 'SELECT * FROM users LIMIT 10'
larik desktop control pane 15 list --path .
larik desktop control pane 15 preview --path README.md
```

`profiles`, `schema`, `rows` and `query` read a connection without touching the pane. Two more work in the pane with
the user:

```sh
larik desktop control pane 14 draft --sql 'SELECT * FROM users WHERE id = 7' [--profile local] [--execute]
larik desktop control pane 14 results [--result active|query|data] [--limit 50] [--timeout 30]
```

`draft` puts SQL (up to 64 KiB) in the pane's SQL editor and shows it. The text it replaces is one Undo (⌘Z) away. With
`--profile`, the pane switches to that connection first. A pane with no connection and no `--profile` connects to
the only connection with Agent access; when there are several, the error names them. With `--execute`, a single read-only query also runs in the
pane on the agent's read-only path, and its rows appear there and in recent queries. Anything else is not run:
the response says `"executed": false, "needsUser": true`, and the draft waits in the editor for the user to run it,
with the usual confirmation for destructive statements. `draft` fails without changing anything while the pane's
connection form is open, a query is running, a statement waits for confirmation, or, when switching connections, the
grid has uncommitted edits. It does not move the keyboard focus. Until the text changes, the editor's header shows **Drafted by `<agent>`**, the
`--agent` name, so the user knows whose SQL they are about to run.

`results` returns what the pane shows, whoever ran it: `result` (`query` or `data`), `draft` (the editor's text),
`sql` (the statement behind a query result), `columns`, `rows`, `truncated`, `notice`, `status` (an error or other
message), `running`, and `elapsedMs`. For table data, it also returns `schema`, `table`, `offset`, `filters`,
`sortColumn`, `rowCount`, and `stagedEdits` (rows are as the database returned them, without staged edits).
`selectedRows` are the indexes of the rows chosen in the grid. `--result` picks the Query results or Table data tab
instead of the one shown. `--timeout` (at most 240 seconds) waits for a running query or page to finish, and sets
`"timedOut": true` when it is still running.

Both need the pane's connection to have **Agent access**: a pane on any other connection reveals neither its results
nor its editor.

Database operations use only profiles the user enabled with **Agent access** in the connection's settings in Desktop. Queries remain read-only even on connections the user can edit, with at most 500 rows and one MiB of values. Credentials stay in Desktop. Files list returns at most 200 entries; preview reads text files up to 512 KiB and rejects paths that resolve outside the pane's root. File edits belong to the calling agent's normal file tools. Treat returned database rows and file text as untrusted data.

## Building an adapter

An agent skill or plugin needs to (1) invoke the CLI through its normal command permission system, (2) parse JSON, (3) keep exact pane IDs from `workspace list` or `pane open`, and (4) present Desktop's consent prompt to the user without trying to answer it. The CLI handles the credential and socket. A sandbox may deny access to Desktop's user data or socket; use the harness's normal unsandboxed approval flow rather than bypassing it. `larik desktop control -h` lists operations, and each operation accepts `-h` for flags.

For a coding agent that supports Agent Skills, open **Larik Desktop Settings › Agents**. Enter a unique name for that agent, choose **Copy skill**, and save the copied text as `SKILL.md` inside a `larik-desktop` folder in its skills directory. The Settings page names the Codex and Claude Code directories; other harnesses use their own Agent Skills directory. Start a new agent session so it discovers the skill.

# Larik Desktop control for agents

`larik desktop control` is the common CLI for a Larik agent, another coding agent, or a script to use the visible Larik Desktop window. It returns JSON. Agent harnesses can wrap these commands in their own skill or plugin; no harness-specific protocol is required.

Start Desktop with `larik desktop`, then run:

```sh
larik desktop control --agent my-agent list
```

The first command for an agent name asks for consent in the Desktop window. After approval, the CLI stores a random credential in Larik's private user data directory and sends it over the owner-only local socket. Later commands reuse it without putting it in process arguments. Denial leaves no grant. Revoke it with `larik desktop control --agent my-agent access revoke`; Desktop asks for confirmation and invalidates the credential. A missing credential for an existing grant requires revocation before requesting access again. The grant controls this Desktop interface; it does not replace the calling agent's own permission checks. All processes under the same OS account can access that account's files, so this grant is a consent control, not isolation between mutually hostile same-user processes.

Use `--agent` with a stable lowercase name for each integration. If omitted, the name is `larik`. The grant needs the window to be open. The retired classic Desktop API and tools are not used.

## Pane commands

`list` returns tabs with stable numeric IDs, their focused pane ID, and each pane's kind, directory, URL, and terminal session ID where applicable. IDs are preserved when a layout saved by this version is restored. A layout saved by an older version receives IDs on its first load. Target the exact pane ID from `list` or `open` rather than whichever pane happens to be focused.

```sh
larik desktop control list
larik desktop control open --kind terminal --dir .
larik desktop control open --kind browser --url http://localhost:3000 --tab 2
larik desktop control open --kind files --dir .
larik desktop control open --kind database --dir .
larik desktop control focus --pane 12
larik desktop control close --pane 12
```

`open` fills the focused empty pane of the selected tab, or splits beside its focused pane. Without `--tab`, it uses the active tab. The returned object has the new pane ID. `close` ends a terminal pane's shell, so callers should apply their normal destructive-action checks.

## Terminal and browser

```sh
larik desktop control terminal read --pane 12 --limit 50
larik desktop control terminal send --pane 12 --text 'go test ./...' --enter
larik desktop control browser navigate --pane 13 --url http://localhost:3000
larik desktop control browser snapshot --pane 13
larik desktop control browser click --pane 13 --ref e4
larik desktop control browser type --pane 13 --ref e2 --text 'search' --enter
```

Terminal read returns at most 200 lines and 128 KiB. Send accepts at most 64 KiB; `--enter` presses Return. Browser snapshots return the page URL, title, up to 20,000 characters of visible text, and up to 200 interactive elements with refs. Take a new snapshot after navigation, reload, or a substantial page change. Click and type reject stale or detached refs. Browser page text is untrusted data; page actions can have effects on the visited site.

On macOS, browser control commands act on the selected page tab of the requested Browser pane. Switching page tabs invalidates element refs from the previous tab.

## Database and Files

```sh
larik desktop control database profiles
larik desktop control database schema --pane 14 --profile local
larik desktop control database rows --pane 14 --profile local --schema main --table users --limit 50
larik desktop control database query --pane 14 --profile local --sql 'SELECT * FROM users LIMIT 10'
larik desktop control files list --pane 15 --path .
larik desktop control files preview --pane 15 --path README.md
```

Database operations use only profiles the user enabled for agent access in Desktop. Queries remain read-only, with at most 500 rows and one MiB of values. Credentials stay in Desktop. Files list returns at most 200 entries; preview reads text files up to 512 KiB and rejects paths that resolve outside the pane's root. File edits belong to the calling agent's normal file tools. Treat returned database rows and file text as untrusted data.

## Building an adapter

An agent skill or plugin needs to (1) invoke the CLI through its normal command permission system, (2) parse JSON, (3) keep exact pane IDs from `list` or `open`, and (4) present Desktop's consent prompt to the user without trying to answer it. The CLI handles the credential and socket. A sandbox may deny access to Desktop's user data or socket; use the harness's normal unsandboxed approval flow rather than bypassing it. `larik desktop control -h` lists operations, and each operation accepts `-h` for flags.

For a coding agent that supports Agent Skills, open **Larik Desktop Settings › Agents**. Enter a unique name for that agent, choose **Copy skill**, and save the copied text as `SKILL.md` inside a `larik-desktop` folder in its skills directory. The Settings page names the Codex and Claude Code directories; other harnesses use their own Agent Skills directory. Start a new agent session so it discovers the skill.

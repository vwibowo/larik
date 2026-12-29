# Changelog

## v4.4.0

Released December 29, 2026.

### Added

- **Trace pane for another machine.** In Larik Desktop, **View › Open Session Trace** on a pane connected to another
  machine starts the inspector there over ssh and shows that machine's sessions, at the newest traced session in the
  pane's folder. The inspector stops when Desktop quits. The other machine needs larik 4.4 or later; a Linux machine
  shows a note instead.
- **`larik trace --allow-host IP`** also accepts requests addressed to that IP address, for reaching the inspector
  through a forwarded or proxied connection. The access token is still required.

### Fixed

- Two inspectors on different ports no longer overwrite each other's sign-in cookie: the cookie is named after the port.

## v4.3.0

Released December 28, 2026.

### Added

- **Session traces and the trace inspector.** Run with `--trace` (or `--trace=meta`), set `"debug_trace": {"level": "full"}` in `config.json`, or use `/trace full` in the TUI, and larik records what each task did in `sessions/<id>/trace.jsonl`: every model call (what was new in the request, the reply, tool calls, usage, latency), failed attempts with the API's status and error body, retries, tool calls with their command, output and state, permissions, compaction, transcript recoveries, notices and timings. Subagent workers are recorded inside their `subagents` call, and `larik mcp call` adds its calls inside the command that ran them. API keys, header values and secret-looking environment values are redacted before anything is written; a `meta` trace keeps only structure, sizes and timings, so it can be shared. `larik trace [ID]` serves the traces to your browser on this machine only, through an address that carries a private token: a waterfall of steps and calls with failures and recovered retries marked, details with Raw JSON and full command output, search and filters, live following of a running task, and a Summary view (totals, prompt size against the context window, where the time went, slowest calls, failures). `/trace` in the TUI opens it at the running session. See the README's "Session traces".
- **Trace pane in Larik Desktop.** **View › Open Session Trace** opens the inspector beside the focused pane, at the newest traced session started in its folder. It comes back after a restart.
- **Per-model reasoning effort.** A custom provider's model can set `reasoning_effort`, sent instead of the global one; `"off"` sends no reasoning setting, for local servers that reject the field.

```json
"debug_trace": {"level": "full"},
"custom_providers": {
  "local": {"api_base": "http://127.0.0.1:8080/v1",
            "models": [{"id": "qwen3-coder", "context_window": 131072, "reasoning_effort": "off"}]}
}
```

## v4.2.0

Released December 28, 2026.

### Added

- **Custom providers.** The `custom_providers` key of `config.json` adds OpenAI-compatible gateways and local servers
  (llama.cpp, Ollama, vLLM), or Responses and Anthropic Messages endpoints, with their own models. Each model can set
  its `context_window`, `max_output_tokens`, `vision` and prices, which follow it across `/model`. Custom providers are
  listed by `--provider`, `/provider`, `/model`, `larik models` and `larik providers`. A provider without `api_key_env`
  sends no key; header values may use `${NAME}` references. See [Custom providers](README.md#configjson).

### Fixed

- `larik models` reads `config.json`, so it lists custom providers and reports an invalid config.

## v4.0.0

Released December 28, 2026.

Larik 4 replaces the earlier Larik agent with larik-rook's and keeps Larik Desktop. See [Upgrading](README.md#upgrading).

### Changed

- **The agent is new.** `larik` is now a Go port of microsoft/FreeHand: one `bash` tool, a short runtime prompt, a transcript the model may edit, and a meter after every turn. Its flags, commands, settings and sessions differ from the earlier agent's, and earlier sessions do not open in it.
- Settings and sessions live in `~/.config/larik` (`$LARIK_HOME` overrides it). An earlier agent's `config.json` there is renamed `config.json.old-larik` on first start.
- A project's folder for skills is `.larik/skills`.
- After a restart, Larik Desktop brings back interrupted larik conversations through the OSC 7577 record larik reports, the same way it does for other programs.
- The Database pane's results grid is more compact, with 24-pixel rows and tighter cell padding, so it shows about twice as many rows.
- Code editors in the Database and Files panes give their completion list, hover card, find bar and go to line bar a solid background, so the text under them no longer shows through.

### Added

- `larik desktop` and `larik version` in the new agent; the `larik-desktop` skill built in.
- Task Board roles can be played by larik.
- The Database pane can change data. The SQL editor runs any statement, scripts run in one transaction, and destructive statements ask first. Table rows can be edited, added, and deleted in the grid and Details panel; changes are staged, shown as SQL on request, and committed together with a check that no one else changed the rows. Each connection has **Read-only connection** and **Agent access** switches; agents still only read. A running query can be cancelled, Settings › Database sets a query time limit, read-only query results load up to 500 rows, and the pane remembers recent queries, sort, and filter. Table data can be filtered by several conditions (comparisons, contains, starts with, in list, NULL tests), shows a row count with a page jump, copies rows as `INSERT` or `UPDATE` statements, and takes pasted spreadsheet cells. Closing the window or quitting with uncommitted table changes asks first.

### Removed

- `larik serve`, `bench`, `trace`, `schedule`, `web`, `sessions --all`, the TUI's `/db` (use `larik desktop open --database`), the GitHub review action, and the website.
- Windows support.

### Fixed

- `scripts/install.sh` builds from the repository root.
- With the sandbox on, the model's commands can no longer read the cookies and site data of Larik Desktop's browser panes, or of other apps' built-in WebKit browsers.
- Database pane: starting a query while table rows were loading left **Loading rows…** showing for good; a refresh during a query could leave the object list empty.
- Database pane: MySQL and SQL Server dates, times, decimals, and money showed as hex, and SQL Server GUIDs as raw bytes.
- Database pane: a semicolon inside a string literal or comment no longer rejects a query; SQL Server's read-only check no longer treats `#temp` table names as comments, and refuses more command words.
- Database pane: paging, sorting, and filtering no longer reread every table's columns, which made large schemas slow and could time out. Schemas with more than 500 objects say so, and PostgreSQL materialized views are listed.
- Database pane: editing a connection in its form no longer drops agent access set for it; renaming a connection whose saved password could not be read no longer loses it; MySQL connections saved without a TLS mode prefer TLS; large floating-point numbers no longer show as `1e+06`.

## v3.6.0

Released December 16, 2026.

### Added

- In Larik Desktop, the empty pane can show your own launcher buttons: a terminal that runs a command, or a browser at a URL. Add them under Settings, Workspace, Launchers, or per project in `.larik/launchers.json`. Keys `1` to `9` open them, and nothing runs until you click or press a key.

### Changed

- In Larik Desktop, the title bar now runs the window's full width, and the sidebar is a card beside the panes instead of a full-height column. Its divider looks like the pane dividers, a short grip that shows on hover, and a double click on it restores the default width.
- The Larik composer, `/config` fields and the setup wizard hold their cursor still while the terminal or pane is unfocused, instead of blinking in the background. The TUI now always asks the terminal for focus reports.

## v3.5.0

Released December 15, 2026.

### Added

- The footer shows the session's tool add-ons, such as `tools lsp,mcp` or `tools none`, and the status-line JSON has a `tool_addons` field.
- `default_tools` picks the add-ons new sessions start with (`raw_output`, `lsp`, `mcp`, `notebook`, `memory`, `web`, `skills`). It is personal-only, so a shared project file cannot set it, and `--tools` still overrides it. Resumed sessions keep their own add-ons.
- `/config` has a toggle list for default add-ons: Enter or Space turns one on or off and saves at once. `/config default_tools` with no value opens it.
- `/tasks show <id>` shows a background task's result, or says it is still running.
- `/lsp` prints each language server's log path.

### Changed

- `/worktrees remove` never removes the session's own worktree or one a task is using, even with `--force`. Without `--force` it refuses worktrees with uncommitted or unmerged work, checks named worktrees before removing any, and `remove all` removes only safe ones and says what it kept. It also works from inside a worktree.
- `/mcp` marks servers that need sign-in with `!`. `/db` and `/tasks` descriptions say what they do.
- Larik now depends on upstream MyGo v0.11.1 instead of a patched fork, and every Go dependency is at its latest version.

### Removed

- In Larik Desktop, pages that open a popup no longer open it as a browser tab, and `window.close()` no longer closes a tab. Sidebar labels no longer ellipsize.

## v3.4.0

Released December 15, 2026.

### Added

- `/approval` shows the shell approval level, what each level does and whether a project pins it, and `/approval strict|relaxed|model` sets and saves it.
- The composer's top border shows the shell approval level in Build mode, such as `shell: relaxed`.

## v3.3.0

Released December 15, 2026.

### Added

- Larik Desktop shows which agent needs you. A pane whose program waits for you gets an amber ring and a header dot saying what it waits for, such as "needs your permission to use bash". A pane that finishes, fails or rings out of sight gets an unread dot. Tabs and sidebar rows show dots and counts, and the Dock icon counts the panes that need you. This follows the OSC 7501 program status that Larik already reports, and a bell or an OSC 9/777 notification marks the pane too.
- **Jump to Latest Unread** (⇧⌘U, Ctrl+Shift+U elsewhere) goes to the pane that most recently asked for you, preferring one that waits.
- Settings › Agents › Notify when an agent needs you chooses when a system notification joins the marks: when Larik is in the background (default), whenever the pane is out of sight, or never.
- One agent can start and supervise another through `larik desktop control`. `pane open terminal --run CMD` starts a command in its own pane and reports when it starts and how it ends; `pane N status` and `pane N wait --until blocked,done,exit` read and wait for what programs in the pane report; `workspace list` includes each pane's `status` and `attention`.
- `--report-to PANE|self` on `pane open terminal --run` types one line into the supervising agent's input when the worker needs it or ends, so it does not have to poll. Desktop types only into a pane that reports its status, only while it is idle or has finished a turn, never at a permission prompt, and only fixed words and the pane number: nothing a worker wrote reaches the prompt.
- `shell_approval` setting (Settings › Shell approval) and an `approval_reason` field on the bash tool, so the model can ask for approval itself when a command is risky.

### Changed

- Build mode no longer asks before every command it does not recognize. With the new default, `shell_approval: "relaxed"`, scripts and project commands such as `python3 x.py`, `bash run.sh` and `./tool` run without a prompt, while destructive or remote commands still ask: `rm -rf`, `git push` and `reset --hard`, publishing, global installs, `ssh`, `kill`, uploads, `gh` and cloud writes, database clients, privilege escalation, `curl … | sh`, credentials, and writes outside the project. Set `"shell_approval": "strict"` for the old behavior, or `"model"` to leave risk to the model above a small safety floor. Deny rules, Plan and Chat are unchanged, and a shared project file can only choose `strict`.
- A command wrapped in `bash -c`, a here-document, or `larik desktop control … --run|--text` is judged by what it runs, and a skill's inline `` !`command` `` is always judged strictly.

### Fixed

- A data race between reading a session's foreground process and closing its terminal, which could fail tests and, rarely, act on a closed descriptor.

## v3.2.0

Released December 14, 2026.

### Added

- Tool cards and "Thought for …" lines in the terminal UI expand on click, and `ctrl+o` expands or collapses all of them along with thinking.
- In a git repository, the files a command changes show as diffs with line numbers and how many lines were added and removed.
- Each turn ends with how long it took and when it finished. Resumed sessions show the same cards, diffs and footers. Sessions saved before this version have no saved diffs.

### Changed

- The conversation has a new look: `>` before your prompts, `●` before tool calls, and `Update(path)` for changed files.

### Removed

- The "Message appearance" setting (`appearance`, and the older `verbose`). There is one appearance now; settings files that still have these keys load as before.

## v3.1.0

Released December 14, 2026.

### Added

- MCP is reached from Bash with `larik mcp list|describe|call|resources|read`, so MCP servers no longer add tools to the model's request. Inside a session the command uses the session's warm connections, and `larik mcp call SERVER TOOL` is judged by the same `mcp__SERVER__TOOL` permission rules.
- Trusted folders: a repository's `AGENTS.md`/`CLAUDE.md` and project skills reach the model only after `/trust on`, or `--trust-project` for one headless run.
- Bash calls carry a short display-only `description`, shown as the call's title.
- Progress updates: during a long run of tool calls with no text, the model is asked for a one-line status (`progress_updates`, on by default).

### Changed

- The conversation folds each run of successful commands into one card ("Ran 6 commands", with what each was for). Failures, diffs, background commands and tasks keep their own cards; `appearance: verbose` shows every call.
- Build mode stops re-asking for commands you already approved. "Don't ask again" now covers similar commands (`sed -n 81,160p` after `sed -n 1,80p`, `tree | head` after `tree`), and a rule covers only the command it names within a chain.
- More reads run without a prompt in Build and Plan: printing `sed` and `awk` programs, `find`, `tree`, `diff`, `sort`, `cut`, `jq`, `git grep|blame`, `go doc|list|env` and others. `grep -i`, `grep -w` and `rg -o` no longer ask; `find -exec`, `sort -o`, `go env -w` and credential paths still do. `sed -i` with a printing script is a project edit.
- Subagent rows show each task's calls and permission prompts, labelled by kind and prompt.

### Removed

- The `delegation` policy, `role_options` and `/agents`, which had no effect since tasks moved to research and build kinds. Existing settings still load, and saving `/routing` drops the keys.
- The `run_code` script runner and its leftover code, and the unused `tool_search` setting.

## v3.0.0

Released December 14, 2026.

### Changed

- Startup errors for obsolete execution settings now identify the configuration file and key to remove.

- Replaced the agent runtime with four default tools and Build, Plan, Chat, and Yolo modes. Bash uses syntax inspection, model-selected deadlines, default output compression, and durable session approvals.
- Added editable active context with immutable history, validated replay, recent-history retention, and 85% automatic compaction.
- Added default parallel task supervision with dirty-parent worktree snapshots and reviewed integration without automatic commits.
- Made MCP connections lazy, added `larik web search/fetch`, removed execution profiles and automatic approval classifiers, and temporarily disabled `larik serve`.


## v2.0.1

Released December 14, 2026.

### Changed

- Auto mode uses a tool's description and schema to judge specialized calls, while treating tool metadata as untrusted data. The runtime prompt defers approval to Larik's permission flow when the user's request already authorizes an action.
- The permission prompt omits broad persistent Bash rules for high-risk commands, so one approval cannot silently authorize unrelated commands from the same family.

## v2.0.0

Released December 14, 2026.

### Added

- FreeHand is now Larik's only agent runtime. New and resumed legacy sessions use the short prompt and six core tools. Optional raw output, language servers, MCP, notebook editing, memory, subagents, web, and skills are selected per session.
- Session tool selections persist across resume and fork. A fork can choose a different set while retaining its copied transcript history.
- The main agent can read captured Bash output through the opt-in `raw_output` tool without rerunning commands.
- `larik bench` compares FreeHand sessions and can select the optional `raw_output` and `skills` tools in fixtures.

### Changed

- Removed the standard profile and OS sandbox integrations. Bash runs with the user's account access and continues to use Larik permissions, hooks, and eligible `/undo` checkpoints.
- Specialized session tools use fixed deferred schemas through `tool_search` and `call_tool`; MCP settings remain available to configure servers.
- The TUI no longer offers a dedicated model task-list tool or display. Subagent execution settings now apply to subagents.
- Existing standard-session transcripts resume without rewriting or losing their recorded messages and tool results.

### Compatibility

- This is a major release because the standard profile and sandbox configuration have been removed. Existing session history remains readable. New HTTP clients select tools with a `tools` array instead of a `profile` field.

## v1.1.0

Released December 13, 2026.

### Added

- Desktop Settings now has an opacity control from 30% to 100% for the entire Desktop window, including pane content. The choice persists across restarts; the Settings window remains fully opaque.
- With window blur enabled, reducing Desktop opacity extends the system blur behind the panes on macOS and Windows.

### Fixed

- Light appearance with window blur off now uses a soft gray canvas, white pane cards, and visible borders instead of dark and gray backgrounds.

## v1.0.0

Released December 13, 2026.

### Added

- Drag a Desktop pane by its header handle to dock it beside another pane or swap their positions. Pane state and running terminal sessions move with it, and the arrangement returns after restart.
- Desktop Settings has expanded pane options and searchable, customizable keyboard shortcuts.

### Changed

- Desktop now uses built-in Terminal, Browser, Files, and Database pane plugins, with the Desktop host managing tabs, splits, and agent grants. Empty panes use the Larik Desktop mark in the header, sidebar, and tabs.
- The JSON control CLI now uses `larik desktop control workspace list|focus|close`, `pane open <kind>`, and `pane <id> <action>`. The older command forms have been removed.

### Compatibility

- On first launch from pre-plugin Desktop state, Desktop stops the old session server, ending its running terminal programs, then starts a fresh layout, preferences, and Database profiles. Old files and OS credentials remain available for manual recovery.

### Fixed

- The empty macOS title-bar toolbar no longer leaves a large band above Desktop content in full screen.

## v0.42.0

Released December 9, 2026.

### Added

- Larik Desktop resumes interrupted Larik conversations in their terminal panes after a computer restart. Terminal panes reopen shells in their saved directories; running processes and terminal scrollback cannot survive a restart.

### Fixed

- Rebuilding or reinstalling Larik no longer ends live Desktop terminal sessions when the app reopens.
- On macOS, a background service now owns Desktop terminal sessions so quitting the app does not end their shells and running programs.

## v0.41.0

Released December 7, 2026.

### Added

- On macOS, each Desktop Browser pane can hold multiple page tabs. Use ⌘T to open one, ⌘W to close one, and ⇧⌘T to reopen the last closed page tab. Page tabs and the selected page return when the app reopens.
- Links that request a new window open a page tab in the same pane. Automatic popups ask for permission first.

### Changed

- Desktop's sidebar has a clearer resize grip and refined spacing. On macOS, installed Desktop app bundles include the terminal emulation library needed by the launcher and session server.

### Fixed

- Browser redirects follow the system webview and the address bar shows the destination after navigation.

## v0.40.0

Released December 4, 2026.

### Added

- Desktop has a Finder-style sidebar listing tabs and their panes, with search, matching program tiles, direct pane navigation, a saved adjustable width, and a sidebar material when Window Blur is enabled.

### Changed

- Desktop highlights the active pane and moves keyboard focus to the pane's useful input target. Switching to a connected Database pane opens and focuses its SQL editor.

## v0.39.0

Released December 2, 2026.

### Added

- Database table data now has cross-page column sorting, a single-column equality or `IS NULL` filter, a More menu for table and row actions, and a clearable recent-query list for the current Desktop session.

### Changed

- Database panes collapse an empty SQL editor while browsing table data, including restored layouts. Results have clearer labels, a quieter action toolbar, larger grid text, visible pagination controls, and query feedback beside the editor.

### Fixed

- Holding a character key in a macOS Desktop terminal now repeats it instead of invoking the accent picker.
- Database browsing now uses primary-key order where available so paging has a stable default order.

## v0.38.0

Released December 2, 2026.

### Added

- A shared `larik desktop control` JSON interface for agent and script access to terminal, browser, Files, and agent-enabled Database panes, with revocable Desktop grants. Larik includes a bundled skill; other agents can use the public integration guide.
- Desktop Settings now has an Agents guide with skill-directory examples and a copyable skill template for other coding agents.

### Changed

- Larik Desktop now uses a streamlined tab and pane app. Terminal sessions run in a local server and can survive closing the window; pane layouts and choices return when the app reopens.
- The new Database pane imports missing connection names from the classic Desktop configuration on first launch, leaving the classic file in place. `larik desktop cleanup-classic` reports obsolete classic components and can remove verified Larik-managed items with `--apply`.

### Compatibility

- The classic Desktop app, its browser and database agent tools, and its host and remote-session workflows have been retired. Use `larik desktop control` for pane access. Classic layouts and browser data remain on disk; they are not imported into the new app.

## v0.37.1

Released November 26, 2026.

### Fixed

- Desktop Browser panes on macOS now open explicit `http://` URLs, including public sites without HTTPS.

### Changed

- Desktop pane implementations now live in separate domain packages behind a shared registry. Saved layouts continue restoring available panes when an unknown or disabled pane kind is present.
- Refined the Desktop titlebar highlight and removed the New label from pane controls.

## v0.37.0

Released November 11, 2026.

### Added

- **Files pane roots and transfers.** Choose and pin a Files pane root across restarts; drag files between panes to move them or hold Option to copy, with folder-root drop targets and conflict choices.

### Changed

- Desktop notices now appear in the notification dropdown under the bell instead of as an in-window toast.
- Window controls can fill or center the OS window.


## v0.36.0

Released November 10, 2026.

### Added

- **Database query workflows.** Run SQL with Cmd+Enter, refresh database objects with Cmd+R, filter the schema browser by schema, and use the editor context menu to run the selected SQL or full buffer. **Run Analyze** displays query plans and runtime details where supported.

### Changed

- Database pane loading indicators now appear beside the pane title, while the shared status strip is reserved for failures. Loading context remains visible in the pane content.
## v0.35.0

Released November 10, 2026.

### Added

- **PostgreSQL SSL mode.** Configure `disable`, `allow`, `prefer`, `require`, `verify-ca`, or `verify-full` from the connection form; `prefer` is the default.
- **MySQL/MariaDB TLS mode.** Configure TLS from the connection form; new connections default to `required`. Existing DSN environment-variable profiles remain supported.
- **Direct password entry.** Enter passwords for PostgreSQL, MySQL/MariaDB, and SQL Server connections in the form. Larik stores them in the operating system credential store, not the settings file. Leave the field blank while editing to keep the saved password, or remove it explicitly. Environment-variable credentials remain supported.

### Compatibility

- Existing environment-backed connections continue to load. If the system credential store is unavailable, environment-variable credentials remain an option.

## v0.34.0

Released November 10, 2026.

### Changed

- Desktop browser panes now provide improved navigation, focus tracking, and visible status feedback across Browser, Files, and Database panes.
- Browser automation is available through `desktop_page_*` tools when Larik runs in a Larik Desktop terminal tab. These tools operate on Desktop's native browser panes.
- Standalone CLI, TUI, headless, and server sessions no longer register `browser_*` tools or start Chrome. The terminal `/browser` controls, browser viewer, and compare and replay commands have been removed.

### Compatibility

- Existing `browser` configuration fields are ignored, so older config files continue to load. Shared trace and snapshot support remains available to Desktop.
- Browser automation now requires Larik Desktop; standalone browser sessions and the chromedp dependency have been removed.

## v0.33.0

Released November 9, 2026.

### Added

- PostgreSQL Desktop connections now use host, port, database, username, and password environment-variable fields. **Test Connection** verifies access before saving; passwords remain outside Larik settings.
- Desktop windows now have titlebar workspace tabs, each with its own pane layout. Create, rename, reorder, switch, move panes, and close workspaces from the titlebar, menus, command palette, or `larik desktop workspace`. Running panes continue when switching; saved workspaces return after restart.
- Hosted shell and command panes can be detached from the File menu, command palette, or pane menu while their programs keep running. **Detached Terminals** in the sidebar reattaches them after a Desktop restart and retains exited screens until **End Terminal**; supported remote hosts work the same way.
- Browser panes can bookmark pages with an address-bar star. A shared **Browser Bookmarks** sidebar section opens or focuses saved pages across Desktop windows and restores them after restart.
- A TablePlus-inspired read-only Database Manager in Larik Desktop, with saved global connections in the sidebar, a schema browser, SQL editor, result table, and row inspector. Desktop-only agent tools can inspect an open pane after per-connection opt-in.
- Desktop Database Manager now supports SQL Server and MySQL/MariaDB connections with environment-backed credentials, dialect-aware browsing, and SQL completions.
- Files panes can preview PDFs and apply bulk actions to selected files.

### Changed

- Desktop workspace tabs now use a shared titlebar rail with an outlined active tab, pane icons, and quieter inactive tabs. Narrow windows keep the active tab readable by hiding the workspace summary.
- Zoomed Desktop panes now use a compact **Show All Panes** toolbar icon, and hosted terminal pane headers have a clickable detach icon.
- Database Manager now gives results more room, searches tables, and keeps Data, Query, and Agent results separately. Double-clicking a row or pressing Enter opens its details; a single click selects it for copying. Its compact editor and active result tab restore with the pane.
- The Database schema browser now marks tables, views, and functions with distinct symbols. Selecting a function opens its read-only definition editor; PostgreSQL, MySQL/MariaDB, and SQL Server functions appear alongside tables and views.
- Database object context menus now open table rows, inspect structure, copy object names, SELECT starters, or creation scripts, and export the selected loaded page as CSV. Function menus open and copy their definitions.
- The Database SQL editor now highlights queries and completes read-only SQL terms, tables, and columns from the open schema. The pane uses a denser, theme-aware grid and query toolbar.
- The Database table browser now follows the Files explorer layout, with collapsible schemas and a compact search row.
- Database header icons now toggle the table browser on the left and row details on the right.
- Background opacity now lives in Appearance and applies to terminal, Files, and Database panes; existing terminal opacity values carry over.
- The Database connection form is now width-constrained and scrollable, with labeled fields, a database type switch, and clear agent access controls.
- Database results now support selectable cells and rows, TSV copying, CSV export of loaded rows, adjustable Data page size, compact arrow paging, and selectable inspector values.
- Desktop reliability improvements cover session recovery, remote connections, worktrees, and rendering performance.

## v0.32.0

Released November 5, 2026.

### Added

- **One navigation model in Desktop.** Every open session, terminal, browser page, Files view, and chooser has a visible pane. New panes tile automatically, and Desktop opens another OS window when the grid would make panes too small. Window layouts and their focused panes return on restart.
- **Cross-window navigation.** The toolbar numbers open windows; the Window menu and command palette offer next and previous window commands. On macOS, Command+Backquote and Shift+Command+Backquote switch between them.

### Fixed

- Background Desktop opens keep the current pane and window focused. Closing an inactive window no longer changes the command target, and pane IDs remain usable after overflow moves a pane to another window.
- Restoring saved windows no longer redistributes their panes into extra windows.

### Compatibility notes

- Desktop state format is now version 4. The host and CLI retain `tab` identifiers and `--tab` flags for compatibility, while the interface uses panes and windows.
- Running non-hosted and remote terminal panes stay in their current window when a new pane would be too small; they cannot yet move to another window automatically.

## v0.31.0

Released November 5, 2026.

### Added

- Desktop Settings › Terminal now controls terminal background opacity without fading text or browser and Files panes; the solid default is preserved for existing installations.

### Fixed

- In macOS Desktop terminals, Command+Left and Command+Right send Control+A and Control+E, moving within zsh's editable command line even when Home and End are unbound.
- Holding a letter in Larik Desktop repeats it instead of opening the macOS accent picker, while input-method composition remains available in terminals and text fields. Option follows Ghostty's layout-aware Alt default in terminal tabs.

### Performance

- Rapidly queued terminal input is sent to the Desktop host in bounded batches, reducing per-character writes while preserving input order.

### Compatibility notes

- On macOS, held characters repeat throughout Larik Desktop instead of opening the accent picker; input-method composition remains available.

## v0.30.0

Released November 5, 2026.

### Added

- **Reliable remote Desktop sessions.** An interrupted SSH forward reconnects automatically while keeping the same remote tabs and pane positions. The sidebar explains connection failures and offers immediate reconnection.
- **Remote project tools.** Files tabs browse, search, preview, and manage files on the remote host; Changes supports remote staging, hunks, commits, and worktree actions. A remote folder can be selected when opening a tab.
- **Remote development servers.** Ports shown under remote sessions open through loopback SSH forwarding in a Desktop browser tab, with HTTP and WebSocket support.
- **Agent continuity.** Claude Code, Codex CLI, OpenCode, and Gemini CLI status hooks record native session identities and offer an explicit resume action after an agent exits. Desktop integration adds status controls and agent-facing Desktop tools.
- **Browser testing and recovery.** Desktop page controls gain waits, form actions, scrolling, and console errors. Recently closed tabs, focus history, and named project layouts make work easier to recover. The Desktop CLI can arrange panes, open Files tabs, inspect notifications, and save or open layouts.

### Fixed

- Browser tab metadata follows single-page app navigation triggered through Desktop page controls.

### Compatibility notes

- Remote Files, Git, and port actions require an updated Larik host; older remote hosts continue to serve their existing session and terminal functions.

## v0.29.0

Released November 4, 2026.

### Added

- **A fuller desktop Settings window.** Searchable categories cover Window, Appearance, Terminal, Agent defaults, Agent behavior, Tools, Keyboard, and Advanced. Descriptive rows expose common agent defaults alongside desktop preferences, show a focused project's effective overrides, and explain that changes apply to new sessions. Specialized provider, routing, permission, MCP, hook, sandbox, and `/config` editors remain reachable.
- **Files tabs.** Explore the focused local session's folder in a split pane, search names, show hidden or Git-ignored items separately, and preview text with line numbers and syntax color or common images. Narrow panes switch between tree and preview. Files tabs return with the window.
- **Finder-style file menus.** Right-click files and folders to open, reveal, copy paths, rename, duplicate, or move them to the system Trash. Folder menus can create files and folders. Trash requires confirmation; previews remain read-only.

### Changed

- **Compact Files layout.** The explorer puts its folder name, search, refresh, and visibility menu beside a resizable tree. File previews use a compact header with accessible actions and an optional Wrap lines control.

### Compatibility notes

- Files browsing currently works for local folders. An SSH session's folder shows a remote-unavailable state.

## v0.28.0

Released November 4, 2026.

### Added

- **Browser tabs.** **New Browser Tab** (`cmd+alt+n`, in the File menu, the palette and every **New** menu) opens a web page beside your sessions, in the OS's own web view. It splits, zooms and moves like any pane, with back, forward, reload, an address bar (`cmd+l`) and **Open in your browser**. Sign-ins stay in a browser session of larik's own, and tabs come back from their address when the window opens again.
- **Ports open beside their session.** A port under a session's row opens in a browser tab next to that session's pane, or shows the tab already on it; `cmd`-click opens your browser instead.
- **Browser tabs in the sidebar**, under Terminals, by page title with the host or a spinner while loading; right-click reloads, copies the address or opens it in your browser.
- **Pages ask first.** A page wanting the camera, microphone, location or notifications gets a bar to **Allow** or **Don't Allow** it, remembered per site. Downloads go to Downloads, with a progress bar, **Show in Finder** and a note in the bell. `cmd+f` finds in the page.
- **larik can use the page you see.** larik in a desktop tab gets `desktop_page_navigate`, `history`, `snapshot`, `click`, `type`, `eval` and `screenshot`, for the browser tab beside it rather than a headless Chrome: check a dev server, fill a form, see the layout. Navigating asks per domain, like `browser_navigate`. Scripts get the same with `larik desktop page`, and `larik desktop open --url` opens a browser tab.
- **A New menu.** The toolbar's **New** menu, and a **+** on each split pane's header, offer a Larik session, a worktree session, a terminal or a browser tab, in that pane.
- **A New Tab page.** `cmd+t`, and `cmd+d` in a split, open a page that asks what to open: a Larik session, a worktree session, a terminal or a browser tab, in the folder it shows (**Change…** picks another). Choose with the arrows and Enter, a letter or a click. The window with no tab open offers the same. **New Larik Session** in the File menu and the palette still starts larik at once.
- **Plan review beside the session.** While the focused session waits on a plan, a pane beside its terminal shows the plan as Markdown, with **Approve and accept edits**, **Approve, ask each edit** and **Request changes**.
- **A Settings window.** `cmd+,` opens the window's own preferences, sidebar and text size, with **Open advanced settings…** for `larik /config`.
- **Terminal tabs report status.** A program in a terminal tab that reports OSC 7501 sets the tab's state, title and message, in the sidebar and the tab bar; closing a live terminal tab asks first.
- **Tile panes by dragging.** Drag a tab, a sidebar session or a split pane by its header over a pane: the half at the nearest edge splits off, the middle takes its place, with the target tinted while you drag. The Window menu, the palette and the split button's menu equalize panes (`ctrl+cmd+=`) or lay them out in columns, rows, a grid, or main and stack. `ctrl+cmd` and an arrow moves the focused pane, swapping with its neighbour or going to the window's edge, and **Undo Pane Layout** (`ctrl+cmd+z`) takes back the last drops, moves and layouts.
- **Sessions on another machine.** **File › Connect to Server…** shows a server's projects and sessions in the sidebar, under its name beside **This Mac**, over SSH. Its tabs run on the server, stay there when you disconnect and come back when you connect again. The server needs larik on the `PATH` of a non-interactive shell, or `LARIK_DESKTOP_REMOTE` says how to run it there; `larik desktop host ensure` starts its host.
- **Answer from the notification.** A session waiting on a permission or a plan review gets its answers as buttons on the system notification (**Allow**, **Always**, **Deny**, or the plan's), typed into its tab while the window stays behind.
- **Appearance and keys in Settings.** Choose **System**, **Light** or **Dark** and an accent colour, and give any menu command a key of your own, or none.
- **Select several sessions.** `cmd`-click, `shift`-click and `shift+up`/`down` select several sessions in the sidebar; their menu opens, pins, archives or trashes them together. `escape` deselects and `cmd+delete` trashes.
- **The sidebar's footer** shows larik's version, and a newer release when one is out, with what's new and the update command. The traffic lights sit in the middle of the toolbar.

### Compatibility notes

- System notifications get their answer buttons from the Larik app, so run `larik desktop --install` again for them.
- Connecting to a server needs larik 0.28.0 or newer there, since the window and the server's host now speak version 2 of the host protocol. An older larik says so when you connect.
- `cmd+t` and `cmd+d` now open the New Tab page rather than a Larik session. To have them start larik as before, turn off **New tabs ask what to open** in Settings (`cmd+,`).
- To let pages in browser tabs ask for the camera, microphone or location, run `larik desktop --install` again: macOS needs the Larik app to say why it asks, and an app installed before this release doesn't. Until then those requests are refused, with a note saying so.
- Browser tabs run in the window, not the tabs' host, so they close with it and reopen from their address.
- larik's clicks and typing in a browser tab go through the page's script, so a page that only takes what a person does may ignore them.
- The window has been used on macOS. The Linux and Windows builds pass the tests but haven't been tried in a real window yet.

## v0.27.0

Released November 3, 2026.

### Added

- **Tabs that outlive the window.** Closing the window or quitting leaves each tab's program running in a host process of its own, and opening the window again shows them where they were, mid-turn. **Quit and End Tabs** (`cmd+alt+q`) ends them. With the window closed, `larik desktop list`, `read`, `send`, `close` and `wait` still reach them, `larik desktop host list` shows what runs, and `larik desktop host stop --force` ends it all. `LARIK_DESKTOP_HOST=0` keeps tabs in the window, as before.
- **Scripts and agents can drive the window.** `larik desktop open` (with `--worktree`, `--below` and `--run`), `send`, `read`, `wait --state done`, `allow`, `deny`, `focus`, `close`, `notify` and `list`. A tab's larik finds its own tab's id in `$LARIK_DESKTOP_TAB`.
- **Names, archiving and the Trash.** A session's name is now kept beside its transcript, so `/sessions` and `larik --list` show it too, and `/rename` names the session you're in. **Archive** takes Hide from Sidebar's place: it moves a session out of the sidebar into `archive/`, "Show N archived" under the project lists them, and opening one, or `larik --resume <id>`, brings it back. **Move to Trash…** gathers a session's files into one folder for the system's Trash. `larik desktop archive`, `unarchive` and `trash` do the same from scripts.
- **Panes, any number, both ways.** `cmd+d` splits the focused pane beside it and `cmd+shift+d` below it, as often as you like. Every divider drags, `cmd+alt` and an arrow moves between panes, `cmd+shift+enter` zooms one, and the layout comes back next time.
- **Act on the changes.** The changes pane stages, unstages and discards per file, per change, or per line chosen by its number, shows what's staged apart from what isn't, commits from a box, compares a branch **Since main**, and opens a pull request with `gh`.
- **A command palette.** `cmd+shift+p` lists everything the window does, the focused session's actions and the changes pane's first, then every menu command with its key, then the sessions.
- **Answer in place.** A session waiting on a permission or a plan review has **Allow**, **Always** and **Deny** (or **Approve**) under its row, in its notification and in its right-click menu.
- **Terminal tabs.** `cmd+shift+n` opens a tab with your shell, or `larik desktop open --run lazygit` a program, listed under Terminals. What its programs post as notifications rings the tab, and a larik started in one shows its status there.
- **Attention while you work.** A tab whose session needs you or finished takes a ring in its status colour, the toolbar's bell keeps every notification, and `cmd+shift+u` opens the newest unseen one.
- **Worktrees.** `cmd+alt+t` starts a session in a new git worktree of the project, on a branch of its own, and its menu merges the branch back or removes it.
- **More on each row.** A project's section names its branch and how many files changed; a working or waiting session shows what it's doing; and the ports its programs listen on open in the browser. The toolbar names the focused session's model, how full its context is, its cost and its permission mode.

### Compatibility notes

- Session names are no longer the window's alone. Names it kept before move beside their transcripts the first time it opens.
- "Hide from Sidebar" is replaced by Archive. Sessions hidden before stay hidden until you show them.
- The tabs' host isn't available on Windows yet.
- The window has been used on macOS. The Linux and Windows builds pass the tests but haven't been tried in a real window yet.

## v0.26.0

Released November 3, 2026.

### Added

- **Larik in a window with `larik desktop`.** A sidebar lists every project's sessions with what each is doing: working, waiting for you, finished or failed. Each session you open is a tab running `larik` in a real terminal, so everything works as it does in your terminal. `cmd+d` splits, `cmd+shift+g` shows the project's changes beside a session as the agent makes them, and `cmd+j` jumps to the next session waiting for you, which the Dock icon also counts. The window starts in its own process and gives the terminal back, and your tabs, sidebar and text size come back the next time it opens.
- **Find a session by what was said.** `cmd+k` searches every project's sessions by title, project, directory or ID, and then by what was said in their prompts and replies, showing the passage.
- **Keep the sidebar tidy.** Pin sessions above the projects, rename them, hide them, or drag them onto a pane to open them there. Dropping a folder on the sidebar, or `cmd+o`, starts a session in it.
- **A Mac app.** The window uses macOS's sidebar material, a toolbar naming the focused session, your accent colour and the system's sheets. The menu bar lists the window's keys and open tabs, with Settings… on `cmd+,`. `larik desktop --install` adds a Larik app to `~/Applications`, or to your applications menu on Linux, that can show notifications.
- **Run a command when Larik starts.** A built-in command after `larik` runs as if typed, so `larik /config` opens the settings.

### Fixed

- **`/compare` leaves out a spinner's corner.** A spinner's corner could move where none of the comparison's pictures caught it, and show as a change.

### Compatibility notes

- `larik desktop` needs Ghostty's terminal library, which the first run downloads (about 2 MB, checked against its SHA-256) into your cache. Set `MYGO_GHOSTTY_VT` to use your own copy. It needs macOS 13, glibc 2.28 or Windows 10 1809.
- The window has been used on macOS. The Linux and Windows builds pass the tests but haven't been tried in a real window yet.
- A prompt on the command line that starts with a built-in command's name, as `larik "/model openai/gpt-5.5"`, now runs that command instead of going to the model. A prompt that starts with a path still goes to the model.
- On macOS, notifications need the app from `larik desktop --install`. A window started from a terminal can't show them.
- Names you give sessions are kept by the window. The TUI and `larik sessions` still show their titles.

## v0.25.0

Released November 2, 2026.

### Added

- **Compare a whole page with `/compare`.** The first file edit keeps a picture of the browser page, and `/compare` shows it beside the page now with what changed tinted. Nobody has to point at anything, and the panel can stay closed. Agents can do the same with `browser_compare` and `page: true`, to check their own work. Anything animating is left out.
- **See the page at each prompt in `/rewind`.** The list of prompts now comes with numbered pictures of the browser page, so you can tell which version looked right before you go back.
- **See the page after each browser action in `/trace`.** Select a browser call in the trace to see what the page looked like once it finished.

### Compatibility notes

- With a browser page open, the first edit of a turn and the first edit after a comparison can take up to 0.8 seconds longer per open tab.
- `/compare` covers the visible window. Slow or large animation can still show as a change, and edits made through shell commands don't keep a picture.
- These pictures stay in memory for this run. Prompts and traces from earlier runs have none, and they never reach trace files or exports.
- `/compare` and the `/rewind` pictures need inline images. `browser_compare` with `page: true` needs the browser tools on, and new tool options apply from a fresh context.

## v0.24.1

Released November 1, 2026.

### Fixed

- **The browser panel keeps painting when an agent uses another tab.** A screenshot or tab switch in another tab could stop the panel's tab from updating, with input timing out, until you reattached. The panel now brings its tab back.
- **Rendered pictures report their true size.** `browser_render` could report a size one pixel smaller than the PNG it returned.

## v0.24.0

Released November 1, 2026.

### Added

- **See what fills the context with `/context`.** A map shows how much goes to your prompts, replies, each tool, images and attachments, and lists the largest tool results, so you know what to drop before compaction. The total is the provider's own number; the shares are estimates and show only as percentages.
- **See where the time went with `/timeline`.** A chart shows when the model, tools and each subagent ran, with the slowest calls and what the session cost. It needs no debug mode, and long pauses are cut short.
- **See a click before it lands.** With the browser panel open, a marker shows where an agent is about to click for 400 ms. Press `esc` in the conversation to stop the turn, and the click never happens. If the element moves in that time, the click follows it.
- **Open an image full size.** Click a picture in the conversation to open it in the browser panel, where you can zoom and scroll, or in your system's viewer when the panel isn't available.
- **Replay what an agent did in the browser.** `/replay` opens a filmstrip in the panel, with a picture after each action: drag the slider, use the arrow keys, or press space to play. `/replay gif` exports it for a PR. It stays in memory for this run, up to 200 steps.

### Changed

- **Images in cmux.** Pictures now appear in the conversation in cmux too.

### Fixed

- **The browser panel shows every tab.** Switching to a tab that wasn't the visible one could leave the panel empty with input timing out, because Chrome doesn't paint a background tab.

### Compatibility notes

- Browser actions take a little longer, because each one saves a picture for `/replay`. Those pictures can show anything on the page, and a GIF you export carries them with it.
- Agent clicks take 400 ms longer while the browser panel is open. With the panel closed they don't wait.
- `/timeline` covers the current conversation since Larik started: session files don't keep timings, so earlier runs of a resumed session aren't included. Its cost line covers the whole session.
- `/context` and `/timeline` are in the TUI only.

## v0.23.0

Released November 1, 2026.

### Added

- **Point at part of a page.** Press `alt+s` in the browser panel and drag over what you mean. A cropped picture and the element's details are attached to your next prompt, so "make this bigger" needs no explaining.
- **See what changed.** Press `alt+d` after a change to compare your selection with how it looked when you pointed at it, with the differences tinted.
- **The model can check its own work.** `browser_compare` gives it the same before and after, so it can see whether its change did what you asked.
- **Draw diagrams in the conversation.** `browser_render` turns Mermaid, SVG or HTML into a picture. It runs in a sealed page that reaches no network and shares nothing with the browser, and only Mermaid runs scripts. Where pictures can't show, the model is told to explain in text.
- **Images in the conversation.** Screenshots, comparisons, diagrams and images you attach with `@` or `ctrl+v` appear inline in Ghostty and kitty, outside tmux and cmux. Other terminals keep the text line. Turn it off with `inline_images`.
- **Subagents' images** appear under the subagent's name.
- **Resuming a session** shows its newest 32 images again.

### Compatibility notes

- `browser_render` and `browser_compare` need the browser tools on, and new tools apply from a fresh context.
- A subagent's images aren't saved with your session, so they don't come back on resume.
- `browser_render` draws HTML without running its scripts, so animated or interactive pages won't work.
- The binary is about 1 MB larger, for the embedded Mermaid. Mermaid's dependencies are listed in `THIRD_PARTY_NOTICES.txt`.

## v0.22.1

Released October 31, 2026.

### Fixed

- **Chrome shuts down with Larik.** Exiting Larik now closes Chrome and its renderer and helper processes; hiding the browser pane still leaves it running.

## v0.22.0

Released October 31, 2026.

### Added

- **Review a session's changes with `/diff`.** It lists the files changed turn by turn, with lines added and removed, and opens each as a diff. It reads `/undo`'s snapshots, so it shows only what the agent did, includes files `bash` commands changed in a git repository, and still works after resuming a session.
- **Reject one hunk.** In a file opened from `/diff`, `n` and `p` move between hunks, and pressing `r` twice puts the selected hunk back as it was before the turn. The model is told to re-read the file. Larik refuses during a turn, while a subagent runs, for anything but a file's newest change, or if the file changed after you opened it.
- **A full-screen diff.** Press `d` in an edit's approval prompt to read the whole change, with long lines wrapped. `F4` pages through this session's edits at any time; rebind it as `view_diff`.

### Changed

- **Edits show a real line diff.** Approval prompts and tool cards used to list every old line as removed and every new line as added. They now show only what changed, with a few lines of context, and mark the changed words.
- **Overwrites are compared with the file they replace,** in the approval prompt, the tool card and `F4`, instead of showing the new content as all added.
- **Approval prompts warn when a preview is cut off,** by too many lines or by a clipped long line.

### Compatibility notes

- `/undo` still restores a whole turn, including any hunks you rejected from it. A rejected hunk has no separate undo.
- `/diff` compares file versions up to 2 MB, and lists larger and binary files without a diff.

## v0.21.0

Released October 29, 2026.

### Added

- **The model can ask you a question.** With `ask_user` it stops mid-turn and asks, offering up to four answers with its recommendation first. Pick one by number, or type your own. Esc dismisses the question, and the model carries on with its best judgment and says what it assumed. A question waits for you in every mode, including `yolo` and `auto`; a deny rule for `ask_user` turns it off. Subagents can't ask, and in `larik -p` the model decides for itself. The server's permission answer takes an `answer` field.
- **Background commands.** `bash` with `run_in_background` starts a dev server, watcher or long build and returns a task id at once. The model reads the output so far with `raw_output`. When the command exits, the end of its output and its exit code reach the model, and an idle session starts a turn for it. `task_wait` and `task_stop` work on it as on background subagents. In `larik -p`, commands still running when the model finishes are stopped, so a server can't hang a CI run.
- **`read` returns images and PDFs whole.** PNG, JPEG, GIF and WebP files (up to 5 MB) come back as images. PDFs (up to 32 MB) come back as documents on Anthropic, OpenAI and Gemini; on other providers `read` suggests extracting the text instead. `run_code` scripts now pass up to eight images or documents from their calls on to the model instead of dropping them.
- **`--output-schema` for a checked JSON answer.** `larik -p --output-schema schema.json` tells the model the JSON Schema its final answer must match and checks the answer. On a mismatch the model sees the error and gets two more tries; after that Larik exits non-zero. Stdout carries only the value, ready for `jq`, and `--output json` ends with a `structured_output` event. It works with every provider.
- **Scheduled runs.** `larik schedule add "<cron>" <prompt>` saves a prompt with its directory, model, permission mode and timeout. `larik schedule run` runs each one as `larik -p` when it falls due, with its output logged under `~/.local/share/larik/schedules/`. `list` shows the next and last runs, and `rm` deletes one. Cron takes the usual five fields or `@daily` and the like.
- **Jupyter notebooks.** `read` shows a `.ipynb` as its cells, with each cell's index, id, type, source and text outputs, instead of raw JSON. `notebook_edit` replaces, inserts or deletes one cell by index or id, keeps the rest of the file as it was, and clears a code cell's stale outputs. Permissions treat it as `edit`.

### Compatibility notes

- The new `ask_user` and `notebook_edit` tools and the longer `bash` and `read` definitions add about 1.2 KB to every request. Provider prompt caches warm again once after upgrading.
- `notebook_edit` is an `edit` alias: existing `edit` allow and deny rules, accept-edits mode, and subagent definitions that list `edit` cover it.

## v0.20.3

Released October 28, 2026.

### Changed

- **The browser tools work with any Chromium-based browser.** Larik now finds Microsoft Edge, Brave and Vivaldi as well as Chrome and Chromium, on macOS, Linux and Windows, so Google Chrome is no longer required. Chrome is still preferred when several are installed, and whichever browser runs uses Larik's own profile, never yours.

### Fixed

- **Windows finds Chrome in Program Files.** The startup check looked only on PATH, so it warned that no Chrome was installed when it was.

## v0.20.2

Released October 28, 2026.

### Fixed

- **Code-mode scripts are told up front that they are plain JavaScript.** The `run_code` description now says scripts are not Node.js (no `require`, `import`, `process` or `fs`) and have no browser APIs (`TextEncoder`, `crypto`, `fetch`, `Blob`, timers), and points to `tools.bash` for hashing, byte counts and downloads. Models used to find this out from a failed script.
- **A script that uses a missing browser API gets a hint**, the way one using `require` already did, naming the `tools.bash` command to use instead, such as `shasum -a 256` or `wc -c`.
- **Script hints no longer show `await`** in their examples, matching the description's "Calls are synchronous".

## v0.20.1

Released October 28, 2026.

### Fixed

- **Scripts cut off by a broken JSON string are no longer run.** When a model leaves a double quote unescaped inside a `run_code` script, the script ends early and the rest lands in a stray argument. Larik used to run the fragment and report a syntax error on a line of its own wrapper, such as `Line 2:1 Unexpected token }`. It now refuses the call and asks for the script again with the quotes escaped.
- **Script syntax errors point at the script's own lines**, and say when the script ends unfinished, such as an unclosed bracket or string.

## v0.20.0

Released October 27, 2026.

### Added

- **Compare harness variants with `larik bench --harness`.** Each variant is a directory laid out like `~/.config/larik` (`AGENTS.md`, `skills/`), so a prompt or skill change can be measured before you adopt it. `none` is the empty default and `personal` your own instructions and skills.
- **Bench a model in the job it will have.** `--as worker` runs each task the way that role's subagent runs it (its prompt, tools, turn cap and context setting), and `--context full,minimal` compares the two context settings. Rows a harness can't reach (minimal-context subagents) are marked `unseen`, with a warning.
- **Three harder bench tasks** with a shortcut that hidden tests reject: `fix-without-overfitting`, `fix-at-the-source` and `follow-conventions`. Bench rows size to the longest label.

### Changed

- **Code mode declares `write` and `write_files` directly**, so whole files are written without escaping them inside a script.
- **Direct calls to script-only tools run.** In code mode, a model that calls `read`, `grep`, `edit` or `bash` directly now gets the call run, with the same permission checks, instead of an "unknown tool" round trip. On the NVIDIA NIM Nemotron model this cut malformed calls from 29% to 5% and bench time by 40%.
- **The prompt asks the model to finish what instruction files ask.** A line before `AGENTS.md`/`CLAUDE.md` asks it to go back over them before finishing, such as a changelog entry. The Nemotron model's `follow-conventions` pass rate went from 14/35 to 23/35.
- **Scripts explain their own mistakes.** `run_code` resolves prefixed tool names (`tools.read`, `functions.read`), reports the real syntax error in scripts that use `await`, shows a script's last value after `await`, and adds notes for template literals broken by backticks, backslashes JavaScript drops, Node.js or Python habits (`require`, `import`, `process`) and `.then` on results.
- **Near-miss paths point at the real one.** A result saying a path doesn't exist notes the correct path when the one called is the working directory with a character or two changed.

### Fixed

- **Runaway tool calls stop.** A response whose tool-call arguments turn into thousands of whitespace characters is stopped and asked again once, instead of streaming until the output limit (one run streamed 33 MB over 13 minutes).

## v0.19.1

Released October 25, 2026.

### Fixed

- **Code actions stay within the rule that allowed them.** When only a scoped allow rule such as `edit(src/**)` approved `apply_code_action`, a file the language server adds outside that rule is refused instead of written without asking. Approving the prompt yourself still covers every file the action changes.
- **Worktree subagents work with spaced git config names.** A repository config key whose subsection contains spaces (for example `filter.a b c.clean`) made every git command Larik ran for a worktree fail.

## v0.19.0

Released October 25, 2026.

### Added

- **`/trace` opens in Larik's browser panel** when browser tools are on and the window is wide enough, in a tab of its own that the agent's `browser_*` tools never touch. `/trace external` uses the system browser, `/trace browser` insists on the panel, and `trace.open_in` (also a `/config` row) sets the default in personal settings.
- **Approval waits are visible.** A permission prompt and the live status show "Waiting for your approval" with the time since the request was made, including queued requests and ones from background subagents while the main agent is idle. Permission events carry a `requested_at` timestamp.
- **`claude-code-cli` stall watchdog.** The runtime now uses `stall_timeout` (300 seconds by default). It warns after one minute of silence, pauses while a tool or permission request is outstanding, and stops a stalled CLI without replaying the turn.
- **Oversized conversations can still be compacted.** When the transcript is too large for the summarizing model, Larik summarizes it in parts and says if anything was shortened.
- **Subagent undo.** Edits by an in-place subagent are their own undo unit. `/undo` and `/rewind` refuse, with a reason, while a task is still writing or when restoring would discard another task's changes.
- **`task_id` on background events** and **HTTP 409** when resuming or closing a session that is still closing in `larik serve`.
- **MIT license and third-party notices.** Every release archive includes `LICENSE` and `THIRD_PARTY_NOTICES.txt`.

### Changed

- **Website redesign** with a dark theme, a dot-field hero, and curl/binary install tabs.
- **User-scope memory changes ask for approval** because they affect every project. Auto mode does not approve these on your behalf; explicit trusted allow rules and yolo remain intentional overrides. A tool delete without scope targets only project notes, and invalid scopes are rejected.
- **`claude-code-cli` subagents default to the `tools` execution,** whatever the global default is. An explicit `model_execution` entry still wins; the main agent is unchanged.
- **Budgets also cover compaction, overflow retries and `claude-code-cli` turns,** and that runtime's usage is saved with the session so a resume counts it.
- **Unsandboxed bash (`"sandbox": false`) always asks** when a sandbox is available, and `cat`, `head`, `tail`, `wc` and `du` are no longer safe defaults without one.
- **`edit(...)` permission rules also cover `multi_edit`** and `apply_code_action`, and a code action's other files are checked against deny rules before any is written. `write(...)` rules also cover `browser_screenshot` when it saves to a file.
- **Malformed `Last-Event-ID` or `?after=` values** return HTTP 400 instead of replaying everything.

### Fixed

- **Trace tabs keep their ownership through popup chains**, regardless of Chrome's target ordering. `/trace` falls back to the system browser if panel setup or browser startup fails in automatic mode; forced browser mode reports the failure without opening an external window.
- **Server shutdown has one five-second budget** covering sessions, HTTP and shared cleanup. A tool ignoring cancellation no longer makes the command wait indefinitely; SSE clients disconnect promptly while transcript locks remain held until actual writers finish.
- **Auto-mode checks no longer consume script execution time**, including awaiting a prefetched verdict. The clock resumes before tool execution, and cancellation remains effective during approval waits.
- **Credentials.** `read`, `grep` and `glob` no longer expose Larik's sign-in files, provider keys are removed from unsandboxed bash environments too unless explicitly included in personal `sandbox.env_passthrough`, and the Claude CLI bridge config no longer sits in a sandbox-writable temp directory.
- **Sandbox.** Worktree subagents can no longer rewrite other worktrees' git metadata, git commands Larik runs itself ignore repository hooks and executable config, and a custom `TMPDIR` no longer makes its parent writable.
- **`grep` on a single file** returned no matches to scripts.
- **`larik serve`:** a `wait: true` prompt could return the previous run's answer, and a finished background task could deny another task's pending permission request.
- **Tool results with no matching call** (left by a runtime that answered its own calls) made Anthropic and OpenAI reject every later request; they are now dropped from the request.
- **Cleaner release archives** omit macOS AppleDouble metadata files, including when building Linux archives on a Mac.
- **Reproducible third-party notices** use a fixed sort locale so packaging does not depend on the machine's locale.
- **Browser tests no longer open a real terminal pane** (cmux, tmux, kitty, WezTerm), and the browser test suite probes Chrome once instead of per test.

## v0.18.0

Released October 24, 2026.

### Added

- **A fresh look.** Colors now come from [CharmTone](https://github.com/charmbracelet/tone): violet fading to pink for Larik's own chrome, with the terminal's background showing through everywhere else.
  - Your prompts sit on a faint band with a violet bar beside them; replies start with a `●`.
  - Tool cards show `✓` or `✗` with the tool's name in bold, and a running call's dot pulses.
  - The permission mode is a filled pill in the footer, and the composer's border takes its color.
  - The spinner is a row of blocks the gradient runs along, a highlight sweeps across the activity label, and the token count eases up instead of jumping.
  - The selected row of a picker sits on the same faint band, and panel borders carry the gradient.
- **`animations` setting:** `on` (the default), `reduced` (the spinner turns, nothing else moves) or `off`. Nothing animates while Larik is idle. It's the "Animations" row of `/config`.
- **Copy confirmations as a toast.** "copied …" shows in the top-right corner for two seconds instead of staying in the conversation.
- **Read-only runs as one card.** In the default appearance, consecutive reads, searches and fetches collect into one card (`Read 6 files · searched 3 patterns`) with the calls listed beneath. A file read twice counts once.
- **Scripts as one card.** A `run_code` script's calls show inside its card: a title from its opening comment, the call count and time, a few lines of code, the calls, then its output. What a script prints shows live while it runs, and a permission prompt for a script's call names the script.
- **`log-summary` bench task,** a data-heavy case for comparing tool calls and code execution.

### Changed

- **Code is the default execution.** Code mode declares `todo_write`, `skill`, `memory`, the task tools and `exit_plan_mode` as direct tools; `run_code` describes the core tools in full; and in scripts `read`, `grep` and `glob` return objects. The prompt advises one bash command for bulk data, which took the log-summary task from 110 tool calls to 13.
- **The footer leaves the cost out** until spending nears a session budget, then shows it in amber, and red at the cap. Context usage stays in `/info`.
- **Plan mode tells the model its web tools still work** (each call asks first), and subagents get their own plan-mode note instead of being told to call `exit_plan_mode`, which they don't have.

### Fixed

- **A script's time limit pauses while a call waits on a permission prompt,** so a slow answer no longer times the script out.
- **Slow tool calls through `claude-code-cli`.** The CLI no longer gives up after 60 seconds on a plan approval or a long command; when it drops a call anyway, Larik ends the call and closes its prompt, and `larik serve` expires the pending request.

## v0.17.0

Released October 22, 2026.

### Added

- **Zoom in the browser:** `ctrl+-`, `ctrl+=` and `ctrl+0`. Zooming out gives a narrow panel a site's desktop layout; the level shows in the toolbar.
- **Drop-downs in the browser.** Headless Chrome can't draw a `<select>`'s list, so clicking one showed nothing. Its options now appear on the panel's second row: arrows or typing to find one, `enter` to choose.
- **Link previews:** resting the pointer on a link shows where it goes.
- **Tabs in the browser.** With several open, the toolbar says which is shown and which agent it belongs to. `ctrl+pgup`/`ctrl+pgdn` step through them and keep the one you pick on screen; click the badge or press `alt+p` to follow the agents again.
- **`/browser quit`** shuts Chrome down.
- **Resize the browser panel** by dragging the line between it and the conversation.
- **Word editing in the address field:** `alt+backspace`/`ctrl+w`, `ctrl+u`, `ctrl+k`, and `alt+←`/`alt+→` to jump.
- **Copy from the browser:** `alt+c` (or `ctrl+shift+c` where the terminal passes it on) copies the page's selection, or its address when nothing is selected.

### Changed

- **Hiding the browser keeps Chrome running.** `ctrl+q`, `/browser hide` and closing the pane leave the agent's pages and tabs as they were; `/browser quit` closes Chrome.
- **The address field searches** what isn't an address (`golang generics`, `kittens`) on DuckDuckGo, and opens addresses on this machine and the local network (`192.168.1.5:3000`, `[::1]:8080`, `app.localhost`, `shop.test`) over `http`.
- **The browser panel shows where the keyboard is.** Its title row is bright with the key back to the chat while the browser has the keyboard, and dim with the way in when it doesn't; the composer's border dims while you type in the page.
- **The browser stays on the tab you're using.** While you click or type in a page, an agent working in another tab no longer switches the view until you've stopped for 10 seconds.
- **The panel no longer slows Larik down.** Frames, hovering and page events redraw only the panel, not the whole conversation, and a panel squeezed out by a narrow window stops streaming the page. Frames reuse their memory instead of allocating 15 MB each on Retina screens.

### Fixed

- **Double- and triple-clicks in the browser** now select a word or line and reach `dblclick` handlers.
- **A drag in the page that ends outside it** (selecting text, moving a slider) releases the mouse button in the page instead of leaving it held down.
- **The address field with wide characters** (Japanese, Chinese, Korean) keeps the caret and clicks in the right place.
- **Errors in the browser's header** clear after a few seconds instead of hiding the page title until the next resize.

## v0.16.0

Released October 22, 2026.

### Added

- **The browser in your terminal.** `/browser show`, **F3** or the model's `browser_show` opens the agent's browser tab beside the conversation, in Larik's own window. You can watch the agent work, and click, scroll and type in the page yourself, for example to sign in. It's drawn with the kitty graphics protocol, so it works in Ghostty, kitty, WezTerm, cmux and Konsole without a multiplexer. Only changed parts of the page are redrawn, and Retina screens get full-resolution frames. F3 moves the keyboard between the browser and the conversation; `ctrl+q` closes it.
  - A toolbar with back, forward, reload (stop while loading) and a clickable address field.
  - `"show": "pane"` puts it in a split of the terminal's own instead (tmux, cmux, kitty, WezTerm), as `larik browser view`.
- **Prompts only you can answer.** While the browser is shown:
  - a site's username and password request (HTTP authentication) gets a sign-in form, whose password goes only to Chrome;
  - a page asking to show notifications or know your location gets Allow / Block.
  Allowed notifications become desktop notifications. Without the panel or pane these requests are cancelled or denied, as before.
- **Browser settings:** `sound` (pages may play audio; off by default), `location` (what Allow shares, since headless Chrome can't read yours), `show` (`panel` or `pane`) and `pane_size`.
- **Live command output.** A running bash command shows its latest output under it.
- **Retry notices.** When a provider is rate-limited, Larik says how long it is waiting instead of sitting silently.
- **`docs/quickstart.md`**, a short first tour.

### Changed

- **Chrome always runs headless,** as Larik's own child process. The macOS browser launcher (`larik browser-broker install`) is gone: Larik removes its LaunchAgent the next time launchd starts it, or run `larik browser-broker` once. The `headless` setting is ignored.
- **Closing the browser closes Chrome cleanly,** so cookies and localStorage are kept. Before, they could be lost.
- **`/config <area>`** replaces the `/…-config` commands, which still work for now: `/config mcp`, `hooks`, `lsp`, `sandbox`, `models`, `web-search`, `stt`, `tts`, `sidebar`, `statusline`. `/sessions [id]` replaces `/resume`.
- **Keys typed while Larik starts** are kept in the prompt instead of being lost.
- **The deprecated `verbose` setting** is now read as `appearance`.

### Fixed

- A page that opened a new tab (a `target=_blank` link, `window.open`) made the agent's next browser action hang for 30 seconds, and the new tab never worked.
- A rare crash when model metadata was updated while a subagent or the server read it.
- An agent run could hang forever if its consumer stopped reading.
- Prompt history could be cut short when two Larik windows saved it at the same time.
- chromedp's log messages no longer print over the screen; they go to `logs/browser.log`.

### Performance

- Bash commands no longer re-read every already-changed file before each run when the files haven't changed.
- `/reload` no longer freezes the screen, resizing re-wraps the conversation once you stop, and streamed text redraws once per batch rather than per token.
- Long sessions no longer re-measure the whole transcript on every step to decide on compaction.

## v0.14.0

Released October 10, 2026.

### Added

- **`skills.hide` setting.** Hide matching skills from the model's index and `skill` tool to save prompt space; hidden skills remain available as slash commands. The setting can be configured in shared project settings or privately for one project through `/config`.
- **Offline-safe provider catalog.** Larik uses its private cached provider and model metadata at startup when available, then refreshes it in the background for the next launch.

### Changed

- **`run_code` state stays out of the transcript.** Stored values now live in a bounded state file beside the session. `/clear` removes them, while resume and compaction preserve them; branches start with the session's current values.
- **A leaner and more measurable prompt.** Tool descriptions and fixed prompt text were shortened, and `larik bench` now uses Larik's base system prompt and reports provider errors clearly.
- **More accurate tool timing.** Overlapping tool calls count once toward a turn's tool time.

### Fixed

- **Slow browser startup reports a timeout.** A Chrome launch that exceeds its limit reports that no response arrived instead of showing `context canceled`.

### Performance

- **Bounded search, rendering, and fetch memory.** Fallback search reuses buffers, live thinking renders only its visible tail, Markdown rendering uses a bounded cache, and the web fetch cache expires old entries and evicts least-recently-used results within memory limits.
- **Faster startup and ready screens.** Setup work runs behind an early loading screen, the ready TUI receives the terminal's current size, and repeated Git root lookups were removed.

## v0.13.1

Released October 9, 2026.

### Added

- **Server-free local speech commands.** Speech-to-text and text-to-speech can run local commands instead of requiring an OpenAI-compatible server. This supports tools such as `whisper-cli`; macOS falls back to the built-in `say` voice when no TTS endpoint or command is configured. Existing HTTP endpoints remain supported, and audio commands stay restricted to personal settings.
- **More capable `run_code` scripts.** `tools.parallel` batches calls while preserving permissions and ordering; script `bash` calls return structured output and exit codes; long script output is recoverable with `raw_output`; MCP names are valid JavaScript identifiers; and `tools.search` finds callable tools by keyword.
- **Persistent `run_code` state.** Scripts can use `store(key, value)` and `load(key)` for small JSON values that survive later scripts, `/clear`, compaction, resume and branching. Changes are transactional—failed or interrupted scripts commit nothing—and append to the session transcript rather than rewriting it. Values are capped at 256 KB each and 1 MB together.

### Changed

- **Persistent-state benchmark.** `larik bench` includes `persistent-script-state`, which mechanically requires `store` and `load` in separate scripts under `hybrid` and `code`, while retaining a normal tool-chain fallback for `tools`.
- **`/stt-language auto`.** Clears a saved speech-to-text language so it is detected per recording again; `id` and `en` work as before.

### Fixed

- **Changing the STT language during a transcription is safe.** `/stt-language` no longer races with a recording being transcribed.

### Benchmark results

- **Persistent-state smoke test.** After clarifying the benchmark's numeric output fields, `persistent-script-state` passed its first live run with `codex/gpt-6-sol` in both `hybrid` (89.2s, 15.4k input tokens, 7 requests) and `code` (33.1s, 12.3k input tokens, 8 requests). One run is a functional smoke test, not a performance conclusion.
- **`run_code` execution comparison.** Against the pre-`run_code` enhancement build (`dd05591`), the current build passed all 24 benchmark runs using `codex/gpt-6-sol` across `hybrid` and `code` execution. The benchmark covered `fix-off-by-one`, `implement-validation`, `rename-across-files`, and `find-undocumented`, with three runs per task and mode. `code` mode reduced total input from 130.4k to 117.3k tokens (10.0%); `hybrid` increased from 166.0k to 172.8k. The strongest per-task result was `code`/`find-undocumented`, where median requests fell from 9 to 7 and input from 27.5k to 25.2k. Pass rate remained 12/12 in each build and mode. Results are model- and service-dependent; no promise-based async implementation is planned based on this run.

## v0.13.0

Released October 7, 2026.

### Added

- **Prompt suggestions.** When a turn ends normally, Larik suggests a likely next prompt as dim text in the empty input; `tab` puts it in the input to edit or send, and typing anything else ignores it. The request reuses the conversation's cached prompt, and its spend counts toward `/cost` and the session budget. It is skipped after an interrupted or failed turn, while prompts are queued, once a budget is spent, and on the Claude Code CLI runtime. Turn it off with the `prompt_suggestions` setting; a shared `.larik/settings.json` can turn it off but not on.
- **PDF `@` mentions.** `@spec.pdf` (up to 32 MB) attaches the whole document, so the model reads its layout, tables and figures rather than extracted text. Works on Anthropic, OpenAI and Gemini; any other provider tells you instead of sending a request it would reject. Switching to such a model mid-session keeps the conversation working: the PDF is dropped from later requests and the model keeps a note that it was there.
- **Per-model sampling.** `/sampling` shows the temperature, `top_p` and `top_k` in force for the current model and where they came from, and saves new values for that model (`default` removes them, `none` sends nothing). Personal config takes `sampling` and `model_sampling`. Larik ships no built-in values, so each server's defaults stand until you set something, and parameters a provider rejects are dropped rather than sent. A shared `.larik/settings.json` can't set it.
- **Keyless DuckDuckGo search, opt-in.** Set the search provider to `ddg` (or pick DuckDuckGo in `/web-search-config`) for a `web_search` backend that needs no account. It is never selected automatically: its keyless API answers entity lookups but not specific questions, so an empty answer is reported as an error that names the indexed backends.
- **Sharper `larik bench` metrics.** Each run now reports tool calls the model formed so badly they never reached a tool (unparseable or truncated arguments, schema rejections, unknown tools), broken down by kind and as a share of all calls, and separately counts runs the model ended by talking instead of acting ("stopped without finishing", or "answered without calling a tool").

### Changed

- **Every tool's arguments are checked against its schema.** Built-in tools are now held to the schema the model was shown, as MCP tools already were, so a missing or mistyped argument comes back to the model as a clear `INVALID_ARGUMENTS` error before the tool runs. A `null` for an unused argument is ignored, and a schema that can't be compiled isn't enforced.

### Fixed

- **Tool calls written as text are recovered.** When an Ollama or OpenAI-compatible server returns a call as `<tool_call>{…}` text instead of a tool call (usually a server tool-template setting), Larik runs the call instead of ending the turn, never displays the markup, and names the server fix (llama.cpp's `--jinja`, vLLM's `--enable-auto-tool-choice`). Only an explicitly delimited call to a tool that was actually offered is recovered, and it goes through the usual permission checks.

## v0.12.0

Released October 6, 2026.

### Added

- **iTerm2 color schemes as themes.** Install a downloaded `.itermcolors` scheme into `~/.config/larik/themes/` and choose it as a theme in `/config` or `/theme <name>`. Its palette recolors the text, accents, syntax highlighting and Markdown, while the background stays transparent so your terminal's own background shows through.
- **A menu on every prompt.** Click a prompt to open a menu: **Copy** puts it on the clipboard, **Fork** branches into a new session that keeps the turn and its reply, and **Rewind** branches off just before it. `/prompt [n]` opens the same menu from the keyboard.
- **OpenTelemetry export.** Send each session's traces to an OTLP/HTTP collector (Grafana, Jaeger, Honeycomb, …) from personal settings (`telemetry.otlp_endpoint`) or the `LARIK_OTLP_ENDPOINT` environment variable. Metadata only — prompts, replies, tool input, file contents and paths are never exported. Off until an endpoint is given; Larik writes OTLP/JSON itself with no SDK in the binary, and exporting is best-effort so it never slows the agent.

### Changed

- **`/rewind` can restore files.** When files changed since the prompt you rewind to, it lists them and asks whether to put them back before branching; `files` restores without asking, `keep` leaves them untouched.
- **Prompts stand out more.** Your own prompts now sit in a rounded frame, and system notes are hidden from the history view.
- **MCP tools validate their input.** A tool call whose arguments don't match the server's schema is reported with a clear error instead of failing later.

### Hardened

- **More robust sessions and sandbox.** A loop guard and decision log catch repeated actions, provider secrets stay protected in the sandbox, and a per-turn token budget bounds a single request, so a wayward turn degrades visibly rather than stalling.

### Documentation

- **A "tests must pass" Stop hook.** A ready-to-use recipe (`docs/examples/require-tests.sh`) shows how to end a turn only when the test suite is green.

## v0.11.0

Released October 6, 2026.

### Added

- **Configure Larik without editing JSON.** `/config` now searches every setting and opens native editors for display commands, keybindings, permission rules, sandbox access, provider endpoints, model overrides, LSP servers, lifecycle hooks and MCP servers. Editors validate entries, distinguish personal from shared settings, preview or test integrations where appropriate, and apply the same safety rule as config loading: shared project files may tighten access but never widen it.
- **Compaction telemetry and a retention benchmark.** Successful compactions report provider-grounded prompt size, estimated summary size and context saved in the TUI, headless output and server API. Session totals survive resume, and `larik bench --tasks compaction-retention` mechanically checks whether important facts remain usable after a forced compaction.

### Changed

- **Conversation layout follows the space it actually has.** Finished Markdown is re-rendered when the information sidebar changes the conversation width, prompts keep a consistent gutter and spacing, and Markdown tables now wrap inside a complete border instead of leaving open vertical rails.
- **Credential removal is deliberate.** Leaving a masked credential field empty preserves the existing secret; choosing the explicit clear action removes it, so editing another endpoint or MCP field cannot erase credentials accidentally.
- **Compaction anticipates the next request.** Larik estimates an upcoming prompt or tool result before sending it, caps summaries to the context they are meant to free, and keeps displayed token counts grounded in provider usage.

### Fixed

- **Malformed tool history no longer bricks a session.** Before any provider serializes history, Larik repairs a missing `tool_result` with an ordered synthetic error result. A rejected or interrupted call can therefore degrade visibly instead of causing every later request to fail with a structural 400.
- **Compaction recovery remains armed after failure.** Failed threshold compaction, tiny context windows, malformed summary tags and subagent attribution are handled without losing the turn or inflating the parent session's totals.
- **Configuration changes report and apply consistently.** Native editors use the same save/reload feedback, narrow terminals expose editor-backed settings through the command palette, and credential changes take effect without an unrelated model switch.

## v0.10.0

Released October 5, 2026.

### Added

- **Flexible model routing.** Choose `manual`, `balanced`, or `aggressive` delegation; route routine subagent work to cheaper models, configure fallbacks and a session budget, and see delegated usage and estimated savings in `/cost`.
- **Discover more models.** Catwalk catalog integration adds provider and model metadata to the connection flow; review an endpoint and supply credentials before connecting. Claude Code can list account-available models and supported effort levels when its CLI provides them.
- **Control browser tools in the TUI.** `/browser on`, `/browser off`, and `/browser` show or change browser-tool availability. `/reload` rebuilds app services without discarding the saved transcript; tool-list changes start in a fresh model context.

### Changed

- **Compaction says what it saved.** A compaction now reports its size, for example `26k prompt → ~10k summary · ~16k saved`, in the TUI, in `-p` output and over the API. The information sidebar keeps a running count and total for the session and the current turn, and both survive resuming. The summary figure is an estimate — the exact size of the rebuilt context is known only once the next request is measured. The self-checking benchmark now includes `compaction-retention`, which measures whether ten important facts survive a forced compaction and remain usable.
- **The context is sized before the request, not only after it.** Automatic compaction used to go by the provider's count for the *previous* request, so a very large pasted prompt, a long tool result or a freshly resumed session could overflow the window before anything noticed. Larik now also estimates what is about to be sent. Estimates decide only whether to compact; every token count shown still comes from the provider.
- **A summary can no longer outgrow the context it frees.** Its length is capped by the writing model's own output limit and by a share of the window being freed, not just a fixed 32k.
- **More useful recording feedback.** The composer gives way to an animated, decorative equalizer and stop-key hint while recording, then shows transcription progress before restoring the preserved draft. The bars are not a microphone-level meter.
- **Smoother TUI navigation.** The conversation ignores horizontal wheel scrolling, the context-usage indicator stays within 100%, and configuration changes that rebuild the prompt or services ask before clearing the active model context.
- **Less lookup overhead.** File search and session lookup avoid redundant work.

### Fixed

- **A failed compaction no longer costs you the turn.** When summarizing failed partway through a long turn, the context-overflow recovery that should have caught the oversized request was skipped and the turn ended with a provider error. The two are now tracked apart: a failed threshold compaction is reported once and recovery stays armed.
- **Compaction totals stay attributable.** `/cost` now includes estimated context freed by compaction. A subagent's compaction and failure messages are labelled in the conversation but do not inflate the main context's totals.
- **Compaction on a tiny context window.** When the system prompt and tool definitions fill the window on their own, Larik no longer summarizes repeatedly to no effect.
- **Malformed summaries.** An unclosed or repeated `<summary>` tag in the model's reply is handled deliberately instead of carrying the model's framing into the next context.
- **Usable compaction benchmarks.** `larik bench` accepts `main` for the configured primary model, and recovery grading accepts natural wording when all required facts and corrected numbers are retained.
- Chrome stays open after its initial browser startup check rather than closing when the probe context ends.
- The compact tool summary no longer prints each tool count twice.
- Server operation lifecycle, session usage reconstruction, and OpenAI-compatible provider error handling are more reliable.

## v0.9.0

Released October 3, 2026.

### Added

- **Local speech input and output.** Configure any OpenAI-compatible STT/TTS server for microphone transcription and assistant speech, with Qwen3-ASR and Qwen3-TTS documented as local options.
- **Indonesian and English STT selection.** Use `/stt-language id` or `/stt-language en` to choose the transcription language and save it as a personal default.
- **Interactive recording feedback.** `Ctrl+Space` starts and stops recording with an animated microphone indicator, a visible transcription hint, and a dedicated transcription status.

### Changed

- **STT responses are normalized.** OpenAI-compatible servers that return a JSON transcription object now contribute only its `text` field to the composer, while plain-text responses remain supported.
- **Audio configuration is personal-only.** Microphone recording, local playback, and audio endpoints are kept out of shared project configuration.

### Fixed

- **`Ctrl+Space` recording dispatch.** The configured `record_audio` key now reaches the recording handler instead of being silently ignored.

## v0.8.0

Released October 3, 2026.

### Added

- **Customize the TUI footer and sidebar.** Use personal `status_line` and `sidebar` commands to show project-specific information, Git state, or activity-aware text; the sidebar script receives session/activity data and refreshes while the panel is open. See [Custom sidebar](/#custom-sidebar) and [Extensibility](/docs/extensibility/#custom-tui-panels).

### Changed

- **The startup banner checks for new releases.** When a newer version is available, Larik shows a non-blocking update notice; offline or failed checks are ignored.
- **Long streaming responses render more efficiently.** The TUI wraps only the visible tail of a large in-flight response instead of re-wrapping the full response on every frame.
- **Unavailable browser environments fail cleanly.** Larik preflights Chrome or Chromium before registering browser tools, disables them with a warning when startup is unavailable, and browser integration tests skip unusable environments.
- **The `/info` sidebar now shows project and turn health.** See the current Git branch and changed-file summary, session tokens/cost/context, and per-turn model time, tool time, average TTFT and request steps. Account-level provider quota/reset balances are not yet exposed by the provider adapters.
- **The footer says how big the context window is.** `ctx` now reads `ctx ▰▰▰▱▱▱▱▱▱▱ 31% · 62k/200k`: the share of the model's context window in use, the tokens in it and the window's size. It shows from the start of a session instead of only after the first response, and the counts are the first thing dropped on a narrow terminal. See [Footer colors](/docs/commands/#footer-colors).
- **Your messages stand out from the model's.** A prompt of yours carries a teal bar down its left edge, on every line of a long one, so the conversation is easy to read back.
- **You can see which model each parallel agent runs on.** A running subagent's live row names its model, and the `/info` sidebar has an **Agents** section listing the subagents at work with their models (amber while one waits for your answer), or, when none is running, the routing a delegated task would take. The finished `task` card names the model too.

### Fixed

- **Sidebar rows no longer wrap.** A row whose label had to be shortened (a long MCP server name, a model spec in the new **Agents** section) was pushed onto a second line, which silently cost the sidebar one of its rows. Rows now always fit on one line, and a model spec too long for the column loses its provider prefix before its model name.

## v0.7.0

Released October 3, 2026.

### Added

- **`write_files`.** The model can create several independent files (2 to 16) in one call instead of one turn per file. Each file still goes through `write`'s permission check, hooks, checkpoint and diagnostics; if one fails, the tool stops and reports which files were already written.

### Changed

- **Faster tool calls under Claude Code.** With `claude-code-cli`, tools that are safe to run together now run in parallel. A call that writes still runs alone, and permission prompts still come one at a time in order. See [Providers](/docs/providers/#claude-code-cli-runtime).
- **Better prompt caching.** Requests through a ChatGPT sign-in now send a per-session cache key, so later requests read most of the prompt from cache instead of none of it. Anthropic requests add a cache breakpoint where the previous request ended, so turns with many tool calls stay cached.
- **Leaner tools.** `grep` and `glob` return paths relative to the working directory, stop at the result cap, and `glob` follows `.gitignore`. `read` returns a short reply when a file is read again unchanged. `bash` strips colour codes and progress redraws and turns pagers off. `todo_write` no longer echoes the list back. All of this means less context per turn.
- Auto mode checks a batch of tool calls concurrently; prompts still appear in order. Retries honour `Retry-After`. A long turn can compact more than once.
- The model keeps a task list only for work with distinct phases or several deliverables, not for a single fix.

### Fixed

- **Claude Code runtime had no tools on newer CLIs.** Claude Code 2.1.274's `--safe-mode` turns off the MCP server that serves Larik's tools. Larik now uses `--restricted` and falls back to `--safe-mode` on older CLIs.

### Security

- Updated grpc and x/crypto to fix reachable vulnerabilities.

## v0.6.0

Released October 2, 2026.

### Added

- **Scripts that call tools.** A new execution setting decides how the model carries out its work. `tools` is one tool call per step, as before and still the default. `hybrid` adds `run_code`, and the model picks per step: a short JavaScript script for loops, chained lookups and filtering large output, a direct call otherwise. `code` gives the model `run_code` only. A script calls tools (`tools.read({path})`, `tools.grep({...})`) and only what it prints returns to the model, so reading forty files to count something costs the context one summary. Every call a script makes goes through the same permission rules, mode, hooks, auto mode and `/undo` checkpoints as a direct call; in plan mode a script can read but not write. See [Execution](/docs/execution/).
- **Execution per model.** A strong model writes reliable scripts and a small one may not, so `"model_execution": {"codex/gpt-6-luna": "code"}` sets it per model, with `"execution"` as the default for the rest. `/execution` opens a picker for the model you're using; `/execution default` removes its setting. Switching models switches the setting, and subagents use their own model's.
- **Benchmarking execution settings.** `larik bench --execution tools,hybrid,code` runs each setting side by side, `--runs 3` repeats each task and reports medians and ranges, and `--keep-failed` keeps a failed run's directory with its transcript and every tool call, scripts' included. A new task (finding undocumented functions across packages) is the kind of work where scripts should help.

### Changed

- **Larik checks that the sandbox can start.** At startup Larik runs a command in the sandbox. If that fails (most often bubblewrap inside a Docker container), Larik runs without the sandbox, so commands ask for approval, and says why and how to fix it at startup and in `/sandbox`. Before, every sandboxed command failed. See [Sandbox](/docs/sandbox/) and [Running Larik in a container](https://github.com/vwibowo/larik/blob/main/docs/security.md#running-larik-in-a-container).

### Security

- Scripts run in a separate process started from the Larik binary, with no file, network or process access of their own. With the sandbox on, that process is confined more strictly than bash commands: no writes, no network (not even localhost), no API keys in its environment, and no reading home or temp directories.
- Each script is limited to 200 tool calls, 256 MB of memory, a call depth of 10,000 and a timeout (120 seconds by default, up to 600). A script that runs out of memory is stopped and the model is told why; Larik keeps running.

## v0.5.0

Released October 1, 2026.

### Added

- **Claude Code CLI provider.** Use a Claude subscription through the official `claude` CLI with `/connect claude-code-cli` or `claude-code-cli/<model>`. Claude Code runs the whole agent turn while Larik keeps tool permissions, hooks and execution in its own pipeline. Rolling model aliases and effort levels are offered in the picker; full model IDs are accepted too. See [Providers](/docs/providers/#claude-code-cli-runtime).

## v0.4.0

Released September 30, 2026.

### Added

- **Browser: frames, long pages and the network.** Snapshots now include what is inside same-site iframes, and you can click and type there. A long page is read in parts, or one form, table or frame at a time. `browser_network` lists the requests a page made, with status and failures, and returns a response's body.
- **A GitHub Action for reviews.** `uses: vwibowo/larik@v0.4.0` runs `/review` or `/security-review` on each pull request in plan mode and posts the findings as one comment, updated on every push. See [Reviewing changes](/docs/skills/#reviewing-changes).
- **Tools on demand.** With many MCP tools connected (over 30, or about 6,000 tokens of definitions), Larik no longer sends every definition with every request. The model finds a tool with `tool_search` and runs it with `call_tool`; permission rules, prompts and hooks apply to the real tool. The request's tool list stays fixed, so prompt caching is unaffected. `"tool_search": "on"` or `"off"` overrides the automatic choice. See [MCP](/docs/mcp/).
- **Memory.** Larik now remembers things between sessions as short notes: your preferences, corrections you've given, project decisions, and where things live. It saves one when it learns something a later session needs, or when you say "remember…". Notes are Markdown files outside your repository, per project or for every project; `/memory` lists, shows, adds and deletes them. Switch it off with `"memory": {"enabled": false}`. See [Memory](/docs/memory/).
- **`/review` and `/security-review`.** Built-in commands that review your uncommitted changes, the current branch, a pull request (`/review 123`) or a range, and report findings with file, line, failure scenario and fix, without editing anything. Larik gathers the diff itself, so they work in every mode, including plan, and with `larik -p`. Your own `review.md` replaces the built-in. See [Reviewing changes](/docs/skills/#reviewing-changes).
- **Auto mode.** A new permission mode between `accept-edits` and `yolo`: project edits run freely, and every other call that would ask is first checked by a model against your recent prompts. Routine work (builds, tests, package installs, local git) runs; destructive or outward-facing actions (`git push`, deleting data, publishing, `sudo`, handling secrets) still ask, with the reason shown, unless your prompt explicitly asked for them. Pick it with `/mode`, `shift+tab` or `--mode auto`. See [Permissions](/docs/permissions/).

### Changed

- **A model server that never answers no longer hangs the session.** If a provider sends nothing for 5 minutes (15 for local servers), Larik stops the request, says so, and switches to the fallback model when one is configured. Before, `larik -p` could wait forever, which would hang a CI job. Change the time with `stall_timeout`, globally or per provider.
- **`/undo` covers shell commands.** In a git repository, files a `bash` command modified, deleted or created are restored by `/undo`, along with the file tools' edits. A file you had already changed goes back to how you had it. Files git ignores aren't covered. See [Undo](/docs/commands/#undo).
- **Subagents browse in their own tabs.** Each agent has its own browser tabs in the one window, so subagents can use the browser at the same time without navigating each other's pages; their tabs close when they finish. Subagents get the browser tools by default again.

## v0.3.1

Released September 30, 2026.

### Added

- **Sandbox network allowlist.** `"sandbox": {"allowed_domains": ["golang.org", "npmjs.org"]}` in your personal config lets sandboxed commands reach just those domains (and their subdomains) through a local proxy, so `go get`, `npm install` or `pip install` can run in the sandbox without opening the whole network. Refused hosts are named in the command's result. See [Sandbox](/docs/sandbox/).
- **Browser uploads, downloads and waiting.** `browser_upload` chooses files for a file input or the chooser a button opens (file dialogs never open on screen); downloads are saved to `~/.local/share/larik/browser-downloads` and the model is told where; `browser_wait_for` waits for text to appear or disappear. See [Browser](/docs/web/#browser).

### Changed

- The browser checks every request a page makes, not just the URL it opens, so a redirect, an image or a clicked link can't reach a cloud metadata address.
- After a click or keypress the browser waits for the page to stop changing before reading it, so results from single-page apps and slow scripts show up.
- Subagents get the browser only when their definition lists `browser`, since all agents share one window.

### Fixed

- **Linux sandbox:** a sandboxed command could create protected project files that didn't exist yet (`.mcp.json`, `.claude/`, `.larik/`, `.git/commondir`, `.git/config.worktree`, `.git/modules`), which on macOS was already blocked. A planted `.git/commondir` could point git at another directory's hooks. These paths are now read-only in the sandbox whether or not they exist.
- A click on an element covered by a cookie banner or dialog now fails and names what's in the way, instead of clicking the banner.
- Clicks on pages with smooth scrolling landed in the wrong place.
- Leaving a page that asks "leave this page?" hung until the timeout.
- Pages that never finish loading (a hanging request) no longer make `browser_navigate` fail; it returns what has loaded.
- A second larik session couldn't start the browser while the first had it open; it now uses a temporary profile and says so.
- Console messages showed JSON escapes (`\n`, `\"`) instead of the text.

## v0.3.0

Released September 30, 2026.

### Added

- **Browser control.** With `"browser": {"enabled": true}` in your personal config, the model can drive a real Chrome window: open pages, read a snapshot of their text, links and fields, click, type, pick options, press keys, switch tabs, run JavaScript and read the console. Opening a page asks per domain, like `web_fetch`. Chrome keeps its own profile, so sign-ins last between sessions. `browser_screenshot` lets the model see the page (the viewport, the full page or one element), optionally with each element's ref drawn on it. See [Browser](/docs/web/#browser).
- **Images from tools.** Tool results can now carry images to the model, on every provider: browser screenshots, and images returned by MCP tools (such as Playwright MCP's screenshots), which used to be replaced by a note.
- **Footer colors.** The permission modes each have their own color (plan blue, accept edits violet, yolo red), effort is a magenta ramp with a bar that grows from `low` to `max`, and the footer now always shows whether the sandbox is on. Cost shows the session budget (`$0.68/$2.00`) and turns amber, then red, as it nears the cap; the context percentage matches its bar; subagents waiting for permission turn amber. See [Footer colors](/docs/commands/#footer-colors).
- **A teal theme with a transparent background.** The terminal UI now uses the site's teal accent in both `dark` and `light`, and no longer paints backgrounds of its own (footer chips, the task card, the composer's cursor line, Markdown headings and code): your terminal's background shows through. Diff lines keep their faint green and red tint.
- **`@` mentions.** Typing `@` opens a file picker; each `@path` in a prompt attaches the file (with line numbers, so the model can edit it straight away), `@path#L10-40` a range, `@folder/` a listing, and `@image.png` an image for vision models. Pasted or dropped file paths become mentions, and mentions work in `larik -p` and `larik serve` too. See [Composer](/docs/commands/#composer).
- **`!` shell commands** run straight from the prompt, in the sandbox, with their output sent along with your next prompt.
- **Prompt history** per project: `↑/↓` to recall, `ctrl+r` to search. `ctrl+g` edits the prompt in `$EDITOR`.
- **A session picker:** `/sessions` and `/resume` without an ID open a searchable list.
- **NVIDIA NIM** as a provider preset: `/connect nvidia-nim`, or set `NVIDIA_API_KEY`. See [Getting started](/docs/getting-started/).
- **An install script,** `scripts/install.sh`, that builds and installs `larik`.
- **Task list.** The model keeps a checklist with `todo_write` for work with several steps. The open items are pinned under the conversation during a turn, and `/todos` shows the list. See [Commands and keys](/docs/commands/).
- **Leaving plan mode.** In plan mode the model presents its plan with `exit_plan_mode`; approving it switches to the mode you pick and continues. See [Permissions](/docs/permissions/).
- **Custom commands** from `.claude/commands/*.md` and `~/.claude/commands/`, with `$ARGUMENTS`, `$1`… and `` !`cmd` ``. See [Skills](/docs/skills/#custom-commands).
- **`multi_edit`** makes several replacements in one file in a single call, all or none.
- **Image paste.** `ctrl+v` attaches an image from the system clipboard, such as a screenshot.
- **`/init`** writes an `AGENTS.md` for the project; **`/export`** saves the session as Markdown; **`/copy`** copies the last reply.
- **MCP resources, prompts and sign-in.** Servers' resources can be attached with `@server:uri` and read by the model, prompts run as `/mcp__server__prompt` commands, and `http` and `sse` servers that need OAuth sign in with `/mcp login`. See [MCP](/docs/mcp/).
- **Prompt hooks** (`"type": "prompt"`) ask a model to decide instead of running a command. See [Hooks](/docs/hooks/).
- **LSP pull diagnostics and code actions.** Servers that offer `textDocument/diagnostic` are asked for diagnostics after an edit, and the model can list and apply code actions, such as adding a missing import. See [LSP](/docs/lsp/).
- **A custom status line** from a command of your own, compatible with Claude Code's `statusLine` scripts. See [Status line](/docs/commands/#status-line).
- **Rebindable keys** with the `keybindings` setting. See [Rebinding keys](/docs/commands/#rebinding-keys).
- **Vim mode** for the prompt: `/vim`, or **Editor mode** in `/config`. See [Vim mode](/docs/commands/#vim-mode).
- **Mouse scrolling** can be switched off in `/config`, so text can be selected without a modifier.
- **Debug mode and trace viewer.** `--debug`, `LARIK_DEBUG=1` or `/debug on` records every request as sent, each response with its timing, tokens and cost, the raw HTTP exchange, tool calls, permission answers and hooks. `larik trace` or `/trace` opens it in the browser: a timeline of each agent's requests and tools, a filterable list, and an inspector that diffs each prompt against the one before. `--html` exports one page. See [Debug mode and traces](/docs/debug-mode-and-traces/).

### Changed

- The conversation scrolls above a fixed input row (Page Up/Down or the mouse wheel), and pickers and settings open just above the input with recent messages still visible.
- Edit and file-write previews use syntax highlighting, and diffs show their changed lines as one highlighted block.
- `F2` and `/info` toggle a session sidebar that stays open while you type and while a turn runs. It is split into sections and shows only what is active: the task list, connected or failing MCP servers, running language servers and the skills used this session. See [Keys and commands](/docs/commands/).
- `/model`, `/effort`, `/mode` and `shift+tab` save your choice as the default for future launches. `--model`, `--effort` and `--mode` still override it for one launch.

### Fixed

- Changing a provider's credentials takes effect straight away, without switching models.
- Interrupting a turn at the wrong moment could leave a tool call without a result, which made every later request fail. Sessions already left that way are repaired on the next prompt.
- An "always allow" rule for a command no longer matches the same command chained with others (`git status; curl … | sh`).
- Sandboxed commands can no longer redirect the project's git metadata to run code the next time `git` runs outside the sandbox.
- MCP servers using `sse` no longer disconnect right after connecting.
- `/compact` can be canceled with `esc`, and prompts typed while it runs are queued instead of racing it. `ctrl+c` stops a running `!` command.
- Pasting into a picker filter or a `/config` text field no longer lands in the hidden prompt.
- Changing routing mid-session no longer changes the tool definitions and invalidates the prompt cache.
- Tool-call IDs from OpenAI-compatible, Ollama and Gemini models no longer repeat between turns.
- ChatGPT plan sign-ins refresh reliably when several sessions share them.
- Custom providers with `type: "openai"` or `"anthropic"` keep their own names for fallbacks and reasoning replay.
- A shell command that leaves a background process running no longer hangs the turn.
- Shared project settings can no longer re-enable a language server you disabled.
- Notifications fire on terminals that don't report focus, and several smaller issues in the TUI, sessions and server were fixed.

## v0.2.0

Released September 28, 2026.

### Added

- **Cheap and strong model routing.** The main agent plans and reviews on a strong model while `worker` and `explore` subagents run on cheaper or local ones, across providers. `/routing` offers Balanced, Cheapest and Local-first presets, per-task tiers, fallbacks on rate limits and outages, and a session budget. See [Model routing](/docs/model-routing/).
- **`larik bench`** runs small self-checking coding tasks against several models and reports pass/fail, cost and time, so you can check a cheap model before trusting it with a role.
- Routing shows what it saved, and cheap subagents can use a minimal prompt (`role_options.<role>.context: "minimal"`).
- **Token saver** filters recognized successful shell output before it enters model context. `/config token_saver=true` enables it; `raw_output` retrieves the exact private session copy without rerunning a command. See [Tools and permissions](https://github.com/vwibowo/larik/blob/main/docs/tools-and-permissions.md).

### Fixed

- Sandboxed `bash` can no longer write to the machine-wide `/tmp`. Each sandbox gets its own private scratch directory, exposed as `$TMPDIR`, so `mktemp` and build tools still work. See [Sandbox](/docs/sandbox/).
- Cross-platform process and file locking now allow the Windows binary to build. Windows shell commands require Bash and approval because Larik has no Windows sandbox.

## v0.1.0

<p class="release-meta"><time datetime="2026-09-27">September 27, 2026</time> · first release</p>

### Added

- **The core harness:** a Go + Bubble Tea terminal agent with Anthropic, OpenAI, Gemini and any OpenAI-compatible endpoint. See [Getting started](/docs/getting-started/).
- **ChatGPT plan sign-in** for Codex models, and native Ollama support that loads models with a usable context window and downloads models from the setup wizard.
- **Extensibility:** an [MCP](/docs/mcp/) client, Claude Code–compatible [hooks](/docs/hooks/), [Agent Skills](/docs/skills/), and [subagents](/docs/subagents/) through the `task` tool, including background subagents and git worktree isolation.
- **Language servers:** diagnostics after every edit, plus an `lsp` navigation tool. See [LSP](/docs/lsp/).
- **OS sandbox for bash:** Seatbelt on macOS, bubblewrap on Linux. See [Sandbox](/docs/sandbox/).
- **Web tools:** `web_fetch` and `web_search`. See [Web](/docs/web/).
- **Server mode:** `larik serve`, an HTTP + SSE API. See [Server mode](/docs/server-mode/).
- **Sessions:** branching with `/fork` and `/rewind`, and switching sessions inside the TUI.
- **Interface:** the provider setup wizard, model picker, command palette, mode picker, `/providers` manager, shortcuts overlay, `/config` settings screen and themes.
- **Internals docs** with diagrams, for contributors. See [Contributor docs](https://github.com/vwibowo/larik/blob/main/docs/README.md).

### Changed

- A redesigned banner, footer and permission prompt; thinking collapses to a one-line summary.
- Tool results show short paths.
- Thinking time is saved with the session, so resumed history shows it.
- `/clear` reloads the system prompt, undo history survives `--resume`, and compaction summaries point at the transcript file so the model can look up details.
- Undo retention is configurable in `/config`.

### Fixed

- Small local context windows are handled, with fixes from live Ollama testing.
- Inline redraw when the terminal shrinks.
- A flaky subagent test.

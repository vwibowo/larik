# Larik Desktop

`larik desktop` opens the pane-based app built with MyGo. It offers terminal, browser, Files, and Database panes. Tabs, splits, pane settings, and focus are saved and restored. Terminal sessions run in a separate local server. On macOS, a background service owns the server so a normal Quit leaves terminal programs and their pane state running for the next launch. If the server is gone after a computer restart, Desktop starts new shells in the panes' saved directories. A Larik conversation interrupted in a Desktop terminal resumes from its saved transcript in that pane; when it exits, the pane returns to a shell. Other programs, shell process state, and terminal scrollback do not return after a restart. Conversations that were closed normally stay closed.

Desktop panes are built-in plugins. The Desktop host manages tabs, splits, focus, and agent grants; each pane kind owns its content and settings. Terminal is the default pane kind. Empty panes use the Larik Desktop mark in the tab strip, sidebar, and pane header.

Drag the six-dot handle beside a pane's icon to rearrange panes within its tab. Drop on another pane's left, right, top, or bottom target to dock there, or on the center target to swap their positions. The pane and any running terminal session move together. Pane movement is unavailable while the tab is zoomed; unzoom first.

Rebuilding or reinstalling Larik does not stop a running session server, so live terminal sessions remain attached when Desktop reopens. The server keeps running its original build until all sessions are ended explicitly or the computer restarts. If a new Desktop build requires an incompatible server protocol, Desktop reports that mismatch instead of ending sessions automatically.

Terminal panes use `libghostty-vt` for emulation. On macOS, `larik desktop --install` copies the matching library into the app bundle so the launcher and its session server can use it without a cache dependency. A custom shared library can be selected with `MYGO_GHOSTTY_VT`; it must provide the API expected by this build.

On macOS, holding a character key in a terminal pane repeats that key. Input method composition remains available.

In macOS full screen, the empty title-bar toolbar hides even when the menu bar remains visible, leaving only the menu bar above the Desktop content.

The active pane has an accent border, dimmed when the window is inactive. Switching panes by click or keyboard shortcut puts the keyboard in that pane: the terminal input, browser page (or address field for a blank page), Files tree, or new-pane chooser. Switching to a connected Database pane reveals its SQL editor and places the caret at the existing cursor position. Connection forms keep their own input focus. Clicked controls, dialogs, and the command palette keep focus while in use.

On macOS, each Browser pane has its own page tabs above the address bar. ⌘T opens a page tab, ⌘W closes the selected page tab, and ⇧⌘T reopens the last closed page tab in that pane; closing its last page closes the pane. The tab strip and menus still control Larik workspace tabs. Browser page tabs, their selected page, and available navigation state return when the app reopens. Links that request a new window open a page tab in the same pane. An automatic popup asks for permission before opening. HTTP redirects follow in the system webview and the address bar shows the committed destination. Browser panes on Linux and Windows keep their existing single-page behavior for now.

The full-height sidebar lists tabs and their panes alongside the top tab strip, using the same program tiles as the tabs. Search filters tab and pane names and details without switching the active pane; a matching tab shows all its panes, and a matching pane appears even inside a collapsed tab. Clearing search restores collapsed groups. Select a tab to return to its focused pane, or select a pane to switch to it directly. Use a tab's disclosure arrow to collapse its panes. Drag the sidebar edge to resize it from 180 to 320 px; a short grip appears on hover or drag, and the width and title-bar show/hide choice are remembered across restarts. Windows narrower than 800 px hide it temporarily and show it again when widened. With Window Blur enabled, supported systems use a translucent sidebar material; with blur disabled or unavailable, Desktop uses an opaque background matched to the selected appearance. Light appearance uses a soft gray canvas with white pane cards.

## Agent attention

Desktop tells you which agent needs you, so you can keep several running and look away.

- **Programs that report status.** A program can say what it is doing with the OSC 7501 program status sequence: working, blocked (waiting for you, with what for), done or error. The Larik TUI reports this by default (the `program_status` setting), and other agents that speak the protocol work the same way. The session server keeps the records, so they survive quitting Desktop and reflect what an agent said while the window was closed.
- **A pane that waits for you** gets an amber ring around its card, a dot in its header (hover for what it waits for, such as "needs your permission to use bash"), and its directory line in the header and sidebar becomes that text. The ring stays while the program waits, even in the pane you are looking at.
- **A pane that finished, failed or rang out of sight** gets an unread dot that clears when you focus it. A bell or an OSC 9/777 notification marks the pane the same way, so agents that don't report status still show up.
- **Tabs and the sidebar** show a dot on every tab and pane that needs you, and a count when several panes in a tab do. The Dock icon (macOS) counts all panes that need you.
- **Jump to Latest Unread** (⇧⌘U, Ctrl+Shift+U elsewhere, and in the command palette) goes to the pane that most recently asked for you, preferring one that waits.
- **Notifications.** Settings › Agents › Notify when an agent needs you chooses when a system notification joins the marks: when Larik is in the background (the default), whenever the pane is out of sight, or never. A program that finishes right after you typed to it does not notify; one that waits always does.
- `larik desktop control workspace list` reports each pane's `status` and `attention`. See [Desktop control for agents](desktop-control.md).

When an older session server, started before this feature, is still running, Desktop reads the same sequences from each pane's own terminal instead, so status shows only while a window is attached. Quit and end all sessions to switch to the new server.

## Commands

| Command | Action |
| --- | --- |
| `larik desktop` | Open the app. |
| `larik desktop --foreground` | Keep it attached to the terminal. |
| `larik desktop --install` | Install the Larik Desktop launcher. |
| `larik desktop --uninstall` | Remove that launcher. |
| `larik desktop open --database [dir]` | Open a Database pane for a directory in the running window. |
| `larik desktop control ...` | Use panes through the JSON CLI for agents and scripts. See [Desktop control for agents](desktop-control.md). |
| `larik desktop cleanup-classic` | Report classic integrations that can be cleaned up. |
| `larik desktop cleanup-classic --apply` | Remove verified Larik-managed hooks, skills, old `Larik.app` launcher, and an idle classic host. |
| `larik desktop cleanup-classic --apply --force-host` | Also stop a classic host with active tabs. This ends their programs. |

The TUI `/db` command uses the same Database pane action. It fills the focused empty pane when one is available; otherwise it splits beside the focused pane and activates the window. The `open` command and `/db` return an error asking you to start `larik desktop` when the window is closed. The control socket belongs to the current user.

The separate `control` interface supports terminal, browser, Files, and Database panes after a revocable Desktop grant. Database access also requires per-profile agent access. See [Desktop control for agents](desktop-control.md) for the command contract and integration guide.

In a Database pane, **Table data** gives the selected table priority by collapsing an empty SQL editor, including in restored panes. Use the **SQL editor** disclosure to show the resizable editor; **Query results** reveals it as well. Click a table column heading to sort all pages, or use **Filter rows** to match one column by value or `IS NULL`. Filtering and sorting return to the first page. Tables with a primary key use it to stabilize page order; without a key, rows may move between pages. The results **More** menu opens structure, fits columns, exports rows, and provides copy and row-detail actions.

**Run query** executes the full read-only SQL draft (⌘↩ on macOS, Ctrl+Enter elsewhere). The SQL **More** menu can run or analyze selected SQL and lists up to 20 successful queries per connection in the current Desktop process. Selecting a recent query loads the editor without executing it; **Clear recent queries** erases that connection's list. Query loading and errors appear beside the editor. Recent queries are not saved in pane layouts.

The old `--classic` mode, classic host and scripting commands, and `desktop_*` agent tools are retired. Existing installed hooks may still invoke `larik desktop hook`; this is a silent no-op until cleanup.

## Data migration and cleanup

The first launch of the plugin-based Desktop resets the old layout, settings, and Database connection profiles. It shuts down the old session server automatically, ending any terminal programs it still runs, then starts a fresh server. The old layout, settings, and connection files and operating-system credentials remain on disk for manual recovery; the new version writes separate settings and connection files. Subsequent normal quits still leave terminal sessions running.

The older classic `desktop-databases.json` import is no longer run. To recover a connection, recreate it in the new Database pane or copy details manually from the old file.

Cleanup only removes hooks and skills with Larik ownership markers and the old `Larik.app` launcher when its bundle identifier matches the classic app. It leaves classic layouts, browser data, connection files, and unrelated agent configuration untouched. The default command only reports findings. `--apply` refuses to stop a host with running tabs unless `--force-host` is also given.

## Settings

Open Settings from the app menu or with ⌘, on macOS and Ctrl+, elsewhere. The searchable sidebar groups App, Themes, Terminal, Workspace, Browser, Files, Database, Agents, and Keyboard Shortcuts. App controls window blur and Desktop opacity. Opacity ranges from 30% to 100%, affects the entire Desktop window including panes, and is saved across restarts; the separate Settings window stays fully opaque. When blur is enabled and opacity is below 100%, the system blur extends behind the panes on macOS and Windows. Themes offers System, Light, and Dark appearance plus separate light and dark terminal themes from Ghostty's bundled and installed theme gallery. Terminal controls the default text size, copy on selection, scroll speed, and whether interrupted Larik conversations resume after a computer restart. Turning off that recovery does not end live sessions when Desktop quits. Agents controls when a system notification tells you an agent needs you. Workspace controls whether new tabs appear after the current tab or at the end, and whether creating a split equalizes all splits in its tab.

Browser settings choose DuckDuckGo, Google, or Bing for address-bar searches; decide whether terminal web links open in Larik or the system browser; and can hide Browser from new pane creation while preserving existing and saved browser panes. Default zoom, download folder, and an optional save dialog apply to new browser downloads. Restored pane choices take precedence over defaults. Browser privacy actions clear cookies or website data only after confirmation. Without the save dialog, downloads use collision-free filenames and the pane's folder. Files and Database settings supply defaults for new panes. Keyboard Shortcuts lets you search commands, record a single Command or Control combination, and reset one or all bindings; duplicate and operating-system-reserved bindings are rejected. Settings and pane layouts are kept under the Larik Desktop user config directory.

Settings › Agents explains where to save a `larik-desktop/SKILL.md` file for another coding agent. Enter a unique agent name and choose **Copy skill** to copy a ready-to-save template. The guide also covers restarting that agent and approving or revoking its Desktop grant. Larik's own skill is built in.

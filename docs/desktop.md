# Larik Desktop

On Linux, run `larik desktop doctor` to check the libraries used by the native window, Browser pane, and system tray. `larik desktop --install` prints the same report, and the first Desktop launch shows any missing libraries. On Arch and Omarchy, install missing components with the command shown by the doctor (for example, `sudo pacman -S webkit2gtk-4.1 libayatana-appindicator`), then restart Desktop. The Browser pane needs WebKitGTK's GTK 3 API; `webkitgtk-6.0` alone does not provide it.

`larik desktop` opens the pane-based app built with MyGo. It offers terminal, browser, Files, and Database panes. Tabs, splits, pane settings, and focus are saved and restored. Terminal sessions run in a separate local server. On macOS, a background service owns the server so a normal Quit leaves terminal programs and their pane state running for the next launch. If the server is gone after a computer restart, Desktop starts new shells in the panes' saved directories. A Larik conversation interrupted in a Desktop terminal resumes from its saved transcript in that pane; when it exits, the pane returns to a shell. Claude Code, Codex, and programs that report how to restart them come back too (see [Resuming agents after a restart](#resuming-agents-after-a-restart)). Other programs, shell process state, and terminal scrollback do not return after a restart. Conversations that were closed normally stay closed.

Desktop panes are built-in plugins. The Desktop host manages tabs, splits, focus, and agent grants; each pane kind owns its content and settings. Terminal is the default pane kind. Empty panes use the Larik Desktop mark in the tab strip, sidebar, and pane header.

Drag the six-dot handle beside a pane's icon to rearrange panes within its tab. Drop on another pane's left, right, top, or bottom target to dock there, or on the center target to swap their positions. From the keyboard, **Move Pane Left, Right, Up and Down** (⌥⇧⌘ and an arrow; Ctrl+Alt+Shift and an arrow elsewhere, also under View › Move and in the command palette) swap the focused pane with its neighbor on that side, as Focus Pane picks it, and the keyboard stays with the moved pane. A pane at the edge, or a zoomed one, stays put. The pane and any running terminal session move together. Pane movement is unavailable while the tab is zoomed; unzoom first.

Rebuilding or reinstalling Larik does not stop a running session server, so live terminal sessions remain attached when Desktop reopens. The server keeps running its original build until all sessions are ended explicitly or the computer restarts. If a new Desktop build requires an incompatible server protocol, Desktop reports that mismatch instead of ending sessions automatically.

Terminal panes use `libghostty-vt` for emulation. On macOS, `larik desktop --install` copies the matching library into the app bundle so the launcher and its session server can use it without a cache dependency. A custom shared library can be selected with `MYGO_GHOSTTY_VT`; it must provide the API expected by this build.

On macOS, holding a character key in a terminal pane repeats that key. Input method composition remains available.

In macOS full screen, the empty title-bar toolbar hides even when the menu bar remains visible, leaving only the menu bar above the Desktop content.

The active pane has an accent border, dimmed when the window is inactive. Switching panes by click or keyboard shortcut puts the keyboard in that pane: the terminal input, browser page (or address field for a blank page), Files tree, or new-pane chooser. Switching to a connected Database pane reveals its SQL editor and places the caret at the existing cursor position. Connection forms keep their own input focus. Clicked controls, dialogs, and the command palette keep focus while in use.

On macOS, each Browser pane has its own page tabs above the address bar. ⌘T opens a page tab, ⌘W closes the selected page tab, and ⇧⌘T reopens the last closed page tab in that pane before it reopens closed panes (see [Undo Close](#undo-close)); closing its last page closes the pane. The tab strip and menus still control Larik workspace tabs. Browser page tabs, their selected page, and available navigation state return when the app reopens. Links that request a new window open a page tab in the same pane. An automatic popup asks for permission before opening. HTTP redirects follow in the system webview and the address bar shows the committed destination. Browser panes on Linux and Windows keep their existing single-page behavior for now.

The full-height sidebar lists tabs and their panes alongside the top tab strip, using the same program tiles as the tabs. **Toggle Sidebar** (⌃⌘S, Ctrl+Shift+B elsewhere) hides and shows it, and **Search Tabs and Panes** (⇧⌘F, Ctrl+Shift+F elsewhere) shows it and puts the keyboard in its search; in a window too narrow for the sidebar it opens the command palette instead. Escape clears the search, and on an empty search returns to the pane. Search filters tab and pane names and details without switching the active pane; a matching tab shows all its panes, and a matching pane appears even inside a collapsed tab. Clearing search restores collapsed groups. Select a tab to return to its focused pane, or select a pane to switch to it directly. Use a tab's disclosure arrow to collapse its panes. Drag the sidebar edge to resize it from 180 to 320 px; a short grip appears on hover or drag, and the width and title-bar show/hide choice are remembered across restarts. Windows narrower than 800 px hide it temporarily and show it again when widened. With Window Blur enabled, supported systems use a translucent sidebar material; with blur disabled or unavailable, Desktop uses an opaque background matched to the selected appearance. Light appearance uses a soft gray canvas with white pane cards.

## Agent attention

Desktop tells you which agent needs you, so you can keep several running and look away.

- **Programs that report status.** A program can say what it is doing with the OSC 7501 program status sequence: working, blocked (waiting for you, with what for), done or error. The Larik TUI reports this by default (the `program_status` setting), and other agents that speak the protocol work the same way. The session server keeps the records, so they survive quitting Desktop and reflect what an agent said while the window was closed.
- **A pane that waits for you** gets an amber ring around its card, a dot in its header (hover for what it waits for, such as "needs your permission to use bash"), and its directory line in the header and sidebar becomes that text. The ring stays while the program waits, even in the pane you are looking at.
- **A pane that finished, failed or rang out of sight** gets an unread dot that clears when you focus it. A bell or an OSC 9/777 notification marks the pane the same way, so agents that don't report status still show up.
- **Tabs and the sidebar** show a dot on every tab and pane that needs you, and a count when several panes in a tab do. The Dock icon (macOS) counts all panes that need you.
- **Jump to Latest Unread** (⇧⌘U, Ctrl+Shift+U elsewhere, and in the command palette) goes to the pane that most recently asked for you, preferring one that waits.
- **Activity** (⇧⌘A, Ctrl+Shift+A elsewhere, Tabs › Activity…, or the command palette) lists every pane that has something going on, in four groups: **Waiting on you**, **Needs a look** (finished, failed or rang out of sight), **Working** (reports work, or printed in the last few seconds) and **Done**. Each group lists the newest first, with the pane's tab and how long ago it changed. Type to filter, and choose a row to go to that pane. Shells at their prompt are left out.
- **Notifications.** Settings › Agents › Notify when an agent needs you chooses when a system notification joins the marks: when Larik is in the background (the default), whenever the pane is out of sight, or never. A program that finishes right after you typed to it does not notify; one that waits always does.
- `larik desktop control workspace list` reports each pane's `status` and `attention`, and `larik desktop control events` streams their changes. See [Desktop control for agents](desktop-control.md).

When an older session server, started before this feature, is still running, Desktop reads the same sequences from each pane's own terminal instead, so status shows only while a window is attached. Quit and end all sessions to switch to the new server.

## Themes

Settings › Themes picks one theme for the whole window, not for the terminals alone: the panes' faces, headers and borders, the sidebar and tabs, the command palette, the controls in the Files, Database and Browser panes, the terminals' text, background and colors, and the Settings window. **Larik** is the default, the app's own translucent look. The others are Aura, Ayu, Carbonfox, Catppuccin (and its Frappé and Macchiato kinds), Cobalt2, Cursor, Dracula, Everforest, Flexoki, GitHub, Gruvbox, Kanagawa, Lucent Orng, Material, Matrix, Mercury, Monokai, Night Owl, Nord, One Dark, Orng, Osaka Jade, Palenight, Rosé Pine, Solarized, Synthwave ’84, Tokyo Night, Vercel, Vesper, and Zenburn, from [opencode's themes](https://github.com/sst/opencode) (MIT; the licence is in `internal/desktop/assets/themes/`).

Each theme has a light and a dark kind, and Appearance picks between them; a few have no light kind of their own and show their dark one in both. A theme paints the window in its own opaque colors, so window blur is off while one is chosen (Larik brings it back). Terminal colors come from the theme's status and syntax colors: each ANSI color is the theme's color nearest that hue, or Larik's where it has none, and every color is kept readable on the theme's background. Web pages in Browser panes keep the colors of their sites. Earlier per-terminal Ghostty theme choices are not carried over.

## Undo Close

Closing a pane or tab in which a program other than the shell runs, such as an agent, a dev server or ssh, asks first and names the programs; closing several tabs asks once. Idle shells, empty panes and Browser, Files and Database panes close at once, and agents closing panes through `larik desktop control` are never asked. Turn the question off with its **Don't ask again** box or Settings › Workspace › Ask before closing a running program.

**Reopen Closed Pane** (⇧⌘T on macOS, the Shell menu, or the command palette) brings back the pane or tab you closed last, where it was: beside the same pane, in the same split and proportion, or as a tab in its old place. If the panes around it have changed since, it comes back beside the focused pane; if its tab is gone, in a tab of its own. Its terminal sessions are still running, with their programs and scrollback, because Desktop keeps them for a while after you close them. Settings › Workspace › Undo Close sets for how long: Off, 30 seconds, 1 minute (the default), or 5 minutes. After that time the sessions end, as closing used to end them at once. Browser, Files, and Database panes have no session to keep and can come back until ten newer closes push them off the list. Quitting Desktop ends the sessions still waiting to be reopened.

A program that exits, and a pane closed with `larik desktop control workspace close`, end at once and cannot be reopened. Elsewhere than on macOS, Reopen Closed Pane has no default shortcut, because Ctrl+Shift+T is New Tab; assign one in Settings › Keyboard Shortcuts.

## Resuming agents after a restart

When a computer restart takes a terminal pane's session, Desktop starts it again in the same pane and decides what to run, in this order:

1. A **Larik conversation** that was interrupted there resumes from its saved transcript.
2. A program that reported **how to start it again** with the [Program Resume Protocol](https://www.superlogical.com/rex/docs/build/program-resume) (OSC 7577) runs that command again, in the folder it gave. The session server gives each session its own `OSC7577_TOKEN`. It accepts only reports signed with that token and sent within the last minute, and it saves them, readable only by you, as they arrive. A report is forgotten when the program clears it, when its process has been gone for 3 seconds, when you close the pane, or when you choose Quit and End All Sessions. A command is never tried twice.
3. **Claude Code** or **Codex**, if one was running there when Desktop last saved the layout, continues its latest conversation in that folder with `claude --continue` or `codex resume --last`. Only the first pane per agent and folder does this, so two panes don't open the same conversation.
4. Otherwise the pane starts your shell in its saved folder.

The command runs through your login shell, so your `PATH` finds it, but its arguments are passed as they are and never run as shell code. When the program ends, the pane stays open as your shell. Turn this off in Settings › Terminal › Resume agents after a restart.

## Menu bar

Larik Desktop keeps an icon in the menu bar (the system tray on Windows and Linux): an inbox of the agents that need you, on every machine Desktop is connected to. Its menu lists **Waiting on You** (programs blocked on a permission, a question or a sign-in) and **Needs a Look** (programs that finished or failed while nobody looked), each with its folder and, for another machine, that machine's name. Below them it counts the agents at work, then offers Open Larik Desktop, New Terminal, the Machines, Settings, and the two ways to quit. Choosing a row opens the window on that row's machine, at its pane. While something needs you the icon carries an orange dot, and on macOS the count shows beside it.

Closing the window no longer stops Desktop: it lives on in the menu bar (on macOS, without a Dock icon), stays connected to every machine, and goes on notifying you as programs wait or finish, by the rules of Settings › Agent notifications. Open it again from the menu bar, the Dock or `larik desktop`; it comes back on the machine it showed. **Quit Larik Desktop** (⌘Q) ends the app and its ssh connections, and every machine's terminal sessions keep running for next time. To have ⌘Q close the window instead, keeping Desktop in the menu bar, turn on Settings › Workspace › ⌘Q keeps Larik in the menu bar (macOS); the app menu then calls it **Close to Menu Bar**, and the menu bar icon's Quit Larik Desktop (or the Dock's Quit) ends the app. **Quit and End This Mac's Sessions…** asks first, then also stops the programs on this computer; other machines keep theirs.

On macOS the icon needs the app that `larik desktop --install` makes from this version on: an older install's launcher hides it, so run `larik desktop --install` again once. Turn the icon off in Settings › Workspace › Show Larik in the menu bar. Closing the window then works as before: on macOS the app stays in the Dock without watching, and elsewhere it quits.

## Other machines

Desktop can show the terminals of another machine that has larik installed, reached over SSH. Click the machine name in the title bar, or press ⇧⌘M (Ctrl+Shift+M elsewhere) for **Machines…**, to open the machine picker. In it `1` to `9` switch to that machine, `N` starts **Add machine…**, and Escape leaves the form, then closes the picker. It lists this computer, the concrete `Host` entries of `~/.ssh/config` (and of the files it `Include`s; patterns and git hosts such as github.com are left out), and machines added with **Add machine…** (an ssh destination such as `me@build-box`, an optional name, and an optional path of larik there). The palette lists them too: type `switch` for **Switch to Machine:** rows.

Picking a machine switches the whole window to it. Desktop saves this machine's layout, then shows the other machine's own tabs as its session server kept them, or one new terminal in its home folder. Switching back is quick: a machine you have reached stays connected in the background, and its programs keep running whichever machine the window shows. Closing Desktop leaves the remote sessions running too, as it does locally; reopening it starts on this computer.

Desktop uses your system `ssh`, so your keys, agent, `ProxyJump` and other settings in `~/.ssh/config` apply. It never asks for a password, so the machine must accept key or agent authentication. It runs `larik desktop remote-ensure` there through your login shell (with `~/.local/bin`, `~/go/bin` and `/usr/local/bin` added to `PATH`), which starts the machine's session server if none runs and reports its socket, then forwards that socket to this computer with `ssh -N -L`. If larik is missing or too old there, the picker shows the command that installs it:

```bash
curl -fsSL https://raw.githubusercontent.com/vwibowo/larik/main/scripts/get-larik.sh | sh
```

Both machines need versions of larik that speak the same Desktop protocol. On another machine the window holds terminals: shells, Larik and other agents, and launchers, with the remote's own environment and home folder. Files and Database panes read this computer's disk, so they are not offered there, and `larik desktop open --database` asks you to switch back first. Browser panes stay available. On macOS 14 or newer, their native Mac webviews use an SSH SOCKS proxy through the selected remote machine: web requests leave from that machine, including `localhost` and private network sites it can reach, while cookies, site storage, and downloads remain on the Mac in a separate session for each machine. A lost SSH connection stops those pages from loading until reconnect; they do not fall back to the Mac's direct connection. Paths printed by remote programs are not opened as local files. If the connection drops, the window says so and offers **Reconnect**, which reattaches to the sessions still running there. Undo Close keeps closed panes only until you switch machines.

## Launchers

Launchers are buttons in the empty pane: a terminal that runs a command, or a browser at a URL. Add global ones under Settings › Workspace › Launchers, or a project's in `.larik/launchers.json`. Keys `1` to `9` in an empty pane open them, and `O` changes the folder the pane opens in. **Open Folder…** (⌘O, Ctrl+Shift+O elsewhere) does the same from an empty pane, and from any other pane opens a new tab in the folder you choose; on another machine there is no folder picker, since it shows this computer's disk. The command palette lists them too, as **Launch:** rows. A launcher runs in the focused pane when it is empty, and otherwise in a new pane split beside it.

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

Open Settings from the app menu or with ⌘, on macOS and Ctrl+, elsewhere. The searchable sidebar groups App, Themes, Terminal, Workspace, Browser, Files, Database, Agents, and Keyboard Shortcuts. App controls window blur and Desktop opacity. Opacity ranges from 30% to 100%, affects the entire Desktop window including panes, and is saved across restarts; the separate Settings window stays fully opaque. When blur is enabled and opacity is below 100%, the system blur extends behind the panes on macOS and Windows. Themes offers System, Light, and Dark appearance and a gallery of themes (see [Themes](#themes)). Terminal controls the default text size, copy on selection, scroll speed, and whether agents resume after a computer restart. Turning off that recovery does not end live sessions when Desktop quits. Agents controls when a system notification tells you an agent needs you. Workspace controls whether new tabs appear after the current tab or at the end, whether creating a split equalizes all splits in its tab, whether the tab bar hides while the window has one tab, how long Undo Close keeps closed terminals running, and the launchers.

Browser settings choose DuckDuckGo, Google, or Bing for address-bar searches; decide whether terminal web links open in Larik or the system browser; and can hide Browser from new pane creation while preserving existing and saved browser panes. Default zoom, download folder, and an optional save dialog apply to new browser downloads. Restored pane choices take precedence over defaults. Browser privacy actions clear cookies or website data only after confirmation. Without the save dialog, downloads use collision-free filenames and the pane's folder. Files and Database settings supply defaults for new panes. **Keyboard Shortcuts…** (⌘/, Ctrl+Shift+/ elsewhere; also in the Help menu and the command palette) shows a cheat sheet of every shortcut, grouped by tabs, panes, window, terminal, new pane, Browser, Files, Database and machines, with the keys as currently bound and a filter; **Customize…** opens the settings page below. Keyboard Shortcuts lets you search commands, record a single Command or Control combination, and reset one or all bindings; duplicate and operating-system-reserved bindings are rejected. Settings and pane layouts are kept under the Larik Desktop user config directory.

Settings › Agents explains where to save a `larik-desktop/SKILL.md` file for another coding agent. Enter a unique agent name and choose **Copy skill** to copy a ready-to-save template. The guide also covers restarting that agent and approving or revoking its Desktop grant. Larik's own skill is built in.

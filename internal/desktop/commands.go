package desktop

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// command is an action of the menus and the command palette.
type command struct {
	Title string
	// Accel is the menu item's shortcut, and Keys how the palette shows it.
	Accel, Keys string
	// Other is the shortcut elsewhere than on macOS, which gives Accel and
	// Keys there: Control and a letter are the terminal's, so Shift comes
	// with it, as when copying and pasting; Alt and Control-Alt make
	// characters (AltGr), and Alt and a letter open the menus on Windows.
	Other shortcut
	Run   func(a *App)
	// Hidden keeps it out of the palette.
	Hidden bool
}

type browserMenuEntry struct {
	item  *mygo.MenuItem
	accel string
}

func (a *App) browserMenuItem(label, accel string, run func(*mygo.Page)) *mygo.MenuItem {
	it := &mygo.MenuItem{Label: label, Disabled: true, Click: func(*mygo.MenuItem, *mygo.Window) {
		a.do(func() {
			if p := a.focusedBrowser(); p != nil && p.browserState().View != nil {
				run(p.browserState().View.Page())
			}
		})
	}}
	a.browserMenu = append(a.browserMenu, browserMenuEntry{item: it, accel: accel})
	return it
}

func (a *App) updateBrowserMenu() {
	on := false
	if p := a.focusedBrowser(); p != nil && p.browserState().View != nil {
		on = true
	}
	if runtime.GOOS == "darwin" {
		if a.newTabMenu != nil {
			label := "New Tab"
			if on {
				label = "New Browser Tab"
			}
			if a.newTabMenu.Label != label {
				a.newTabMenu.SetLabel(label)
			}
		}
		if a.closePaneMenu != nil {
			label := "Close Pane"
			if on {
				label = "Close Browser Tab"
			}
			if a.closePaneMenu.Label != label {
				a.closePaneMenu.SetLabel(label)
			}
		}
	}
	if runtime.GOOS != "darwin" && a.newTabMenu != nil {
		accel := effectiveAccel(&cmdNewTab)
		if on && prefs.Shortcuts[cmdNewTab.Title] == "" {
			accel = "Ctrl+T"
		}
		if a.settingsRecording != "" {
			accel = ""
		}
		if a.newTabMenu.Accelerator != accel {
			a.newTabMenu.SetAccelerator(accel)
		}
	}
	for _, entry := range a.browserMenu {
		enabled := on
		if entry.item.Disabled == enabled {
			entry.item.SetEnabled(enabled)
		}
		accel := ""
		if on {
			accel = entry.accel
		}
		if entry.item.Accelerator != accel {
			entry.item.SetAccelerator(accel)
		}
	}
}

var (
	cmdNewTab = command{Title: "New Tab", Accel: "CmdOrCtrl+T", Keys: "⌘T", Other: ctrlShift(ui.KeyT), Run: func(a *App) {
		if a.focusedBrowser() != nil && prefs.browserOn() {
			a.newBrowserTab()
		} else {
			a.newTab(a.currentDir())
		}
	}}
	cmdSplitRight = command{Title: "Split Right", Accel: "CmdOrCtrl+D", Keys: "⌘D", Other: ctrlShift(ui.KeyD), Run: func(a *App) { a.split(false) }}
	cmdSplitDown  = command{Title: "Split Down", Accel: "CmdOrCtrl+Shift+D", Keys: "⇧⌘D", Other: ctrlShift(ui.KeyE), Run: func(a *App) { a.split(true) }}
	cmdClosePane  = command{Title: "Close Pane", Accel: "CmdOrCtrl+W", Keys: "⌘W", Other: ctrlShift(ui.KeyW), Run: func(a *App) { a.closeFocused() }}
	cmdCloseTab   = command{Title: "Close Tab", Accel: "CmdOrCtrl+Shift+W", Keys: "⇧⌘W", Run: func(a *App) { a.closeActiveTab() }}
	// Reopen Closed has no default shortcut elsewhere than on macOS, where
	// Control-Shift-T is New Tab's; Browser panes take it there.
	cmdReopenClosed = command{Title: "Reopen Closed Pane", Accel: "CmdOrCtrl+Shift+T", Keys: "⇧⌘T", Run: func(a *App) { a.reopenClosed() }}
	cmdZoom         = command{Title: "Zoom Pane", Accel: "CmdOrCtrl+Shift+Enter", Keys: "⇧⌘↩", Other: ctrlShift(ui.KeyEnter), Run: func(a *App) { a.toggleZoom() }}
	cmdEqualize     = command{Title: "Equalize Panes", Accel: "CmdOrCtrl+Ctrl+=", Keys: "⌃⌘=", Run: func(a *App) { a.equalize() }}
	cmdNextTab      = command{Title: "Next Tab", Accel: "CmdOrCtrl+Shift+]", Keys: "⇧⌘]", Other: shortcut{ui.Ctrl, ui.KeyPageDown}, Run: func(a *App) { a.cycleTab(1) }}
	cmdLatestUnread = command{Title: "Jump to Latest Unread", Accel: "CmdOrCtrl+Shift+U", Keys: "⇧⌘U", Other: ctrlShift(ui.KeyU), Run: func(a *App) { a.jumpToLatestUnread() }}
	cmdActivity     = command{Title: "Activity…", Accel: "CmdOrCtrl+Shift+A", Keys: "⇧⌘A", Other: ctrlShift(ui.KeyA), Run: func(a *App) { a.openActivity() }}
	cmdPrevTab      = command{Title: "Previous Tab", Accel: "CmdOrCtrl+Shift+[", Keys: "⇧⌘[", Other: shortcut{ui.Ctrl, ui.KeyPageUp}, Run: func(a *App) { a.cycleTab(-1) }}
	cmdRenameTab    = command{Title: "Rename Tab…", Accel: "CmdOrCtrl+Shift+R", Keys: "⇧⌘R", Other: ctrlShift(ui.KeyR), Run: func(a *App) {
		if p := a.focusedBrowser(); p != nil && p.browserState().View != nil {
			p.browserState().View.Page().ReloadIgnoringCache()
		} else {
			a.startRename()
		}
	}}
	cmdPalette   = command{Title: "Command Palette…", Accel: "CmdOrCtrl+Shift+P", Keys: "⇧⌘P", Other: ctrlShift(ui.KeyP), Run: func(a *App) { a.openPalette() }, Hidden: true}
	cmdPairPhone = command{Title: "Pair a Phone…", Run: func(a *App) {
		if err := a.pairPhone(); err != nil {
			a.err = err.Error()
		}
	}}
	cmdSettings = command{Title: "Settings…", Accel: "Cmd+,", Keys: "⌘,", Other: shortcut{ui.Ctrl, ui.KeyComma}, Run: func(a *App) { a.openSettings() }}
	cmdPalette2 = command{Title: "Go to Pane…", Accel: "CmdOrCtrl+P", Keys: "⌘P", Run: func(a *App) {
		if p := a.focusedBrowser(); p != nil && p.browserState().View != nil {
			p.browserState().View.Page().Print()
		} else {
			a.openPalette()
		}
	}, Hidden: true}
	cmdFocusLeft = command{Title: "Focus Pane Left", Accel: "CmdOrCtrl+Alt+Left", Keys: "⌥⌘←", Other: shortcut{ui.Alt, ui.KeyLeft}, Run: func(a *App) {
		if p := a.focusedBrowser(); p != nil && runtime.GOOS != "darwin" && p.browserState().View != nil {
			p.browserState().View.Page().GoBack()
		} else {
			a.moveFocus(-1, 0)
		}
	}}
	cmdFocusRight = command{Title: "Focus Pane Right", Accel: "CmdOrCtrl+Alt+Right", Keys: "⌥⌘→", Other: shortcut{ui.Alt, ui.KeyRight}, Run: func(a *App) {
		if p := a.focusedBrowser(); p != nil && runtime.GOOS != "darwin" && p.browserState().View != nil {
			p.browserState().View.Page().GoForward()
		} else {
			a.moveFocus(1, 0)
		}
	}}
	cmdFocusUp     = command{Title: "Focus Pane Above", Accel: "CmdOrCtrl+Alt+Up", Keys: "⌥⌘↑", Other: shortcut{ui.Alt, ui.KeyUp}, Run: func(a *App) { a.moveFocus(0, -1) }}
	cmdFocusDown   = command{Title: "Focus Pane Below", Accel: "CmdOrCtrl+Alt+Down", Keys: "⌥⌘↓", Other: shortcut{ui.Alt, ui.KeyDown}, Run: func(a *App) { a.moveFocus(0, 1) }}
	cmdSwapLeft    = command{Title: "Move Pane Left", Accel: "CmdOrCtrl+Alt+Shift+Left", Keys: "⌥⇧⌘←", Other: shortcut{ui.Ctrl | ui.Alt | ui.Shift, ui.KeyLeft}, Run: func(a *App) { a.swapFocused(-1, 0) }}
	cmdSwapRight   = command{Title: "Move Pane Right", Accel: "CmdOrCtrl+Alt+Shift+Right", Keys: "⌥⇧⌘→", Other: shortcut{ui.Ctrl | ui.Alt | ui.Shift, ui.KeyRight}, Run: func(a *App) { a.swapFocused(1, 0) }}
	cmdSwapUp      = command{Title: "Move Pane Up", Accel: "CmdOrCtrl+Alt+Shift+Up", Keys: "⌥⇧⌘↑", Other: shortcut{ui.Ctrl | ui.Alt | ui.Shift, ui.KeyUp}, Run: func(a *App) { a.swapFocused(0, -1) }}
	cmdSwapDown    = command{Title: "Move Pane Down", Accel: "CmdOrCtrl+Alt+Shift+Down", Keys: "⌥⇧⌘↓", Other: shortcut{ui.Ctrl | ui.Alt | ui.Shift, ui.KeyDown}, Run: func(a *App) { a.swapFocused(0, 1) }}
	cmdGrowLeft    = command{Title: "Move Divider Left", Accel: "CmdOrCtrl+Ctrl+Left", Keys: "⌃⌘←", Other: shortcut{ui.Alt | ui.Shift, ui.KeyLeft}, Run: func(a *App) { a.resizeFocused(-1, 0) }}
	cmdGrowRight   = command{Title: "Move Divider Right", Accel: "CmdOrCtrl+Ctrl+Right", Keys: "⌃⌘→", Other: shortcut{ui.Alt | ui.Shift, ui.KeyRight}, Run: func(a *App) { a.resizeFocused(1, 0) }}
	cmdGrowUp      = command{Title: "Move Divider Up", Accel: "CmdOrCtrl+Ctrl+Up", Keys: "⌃⌘↑", Other: shortcut{ui.Alt | ui.Shift, ui.KeyUp}, Run: func(a *App) { a.resizeFocused(0, -1) }}
	cmdGrowDown    = command{Title: "Move Divider Down", Accel: "CmdOrCtrl+Ctrl+Down", Keys: "⌃⌘↓", Other: shortcut{ui.Alt | ui.Shift, ui.KeyDown}, Run: func(a *App) { a.resizeFocused(0, 1) }}
	cmdClear       = command{Title: "Clear Screen and Scrollback", Accel: "CmdOrCtrl+K", Keys: "⌘K", Other: ctrlShift(ui.KeyK), Run: func(a *App) { a.clearFocused() }, Hidden: true}
	cmdClearScroll = command{Title: "Clear Scrollback", Run: func(a *App) { a.clearFocused() }}
	cmdRestart     = command{Title: "Restart Shell in Pane", Run: func(a *App) { a.restartFocused() }}
	cmdBigger      = command{Title: "Bigger Text", Accel: "CmdOrCtrl+=", Keys: "⌘+", Other: shortcut{ui.Ctrl, ui.KeyEqual}, Run: func(a *App) {
		if a.focusedBrowser() != nil {
			a.browserZoom(0.1)
		} else {
			if t := a.tab(); t != nil && t.Focus != nil {
				a.setFontSize(t.Focus.terminalFontSize() + 1)
			}
		}
	}}
	cmdSmaller = command{Title: "Smaller Text", Accel: "CmdOrCtrl+-", Keys: "⌘−", Other: shortcut{ui.Ctrl, ui.KeyMinus}, Run: func(a *App) {
		if a.focusedBrowser() != nil {
			a.browserZoom(-0.1)
		} else {
			if t := a.tab(); t != nil && t.Focus != nil {
				a.setFontSize(t.Focus.terminalFontSize() - 1)
			}
		}
	}}
	cmdActualSize = command{Title: "Actual Size", Accel: "CmdOrCtrl+0", Keys: "⌘0", Other: shortcut{ui.Ctrl, ui.Key0}, Run: func(a *App) {
		if a.focusedBrowser() != nil {
			a.browserZoom(0)
		} else {
			a.setFontSize(prefs.FontSize)
		}
	}}
	cmdLight       = command{Title: "Appearance: Light", Run: func(a *App) { a.setAppearance("light") }}
	cmdDark        = command{Title: "Appearance: Dark", Run: func(a *App) { a.setAppearance("dark") }}
	cmdSystem      = command{Title: "Appearance: System", Run: func(a *App) { a.setAppearance("") }}
	cmdOpenFolder  = command{Title: "Open Folder…", Accel: "CmdOrCtrl+O", Keys: "⌘O", Other: ctrlShift(ui.KeyO), Run: func(a *App) { a.openFolder() }}
	cmdSidebar     = command{Title: "Toggle Sidebar", Accel: "CmdOrCtrl+Ctrl+S", Keys: "⌃⌘S", Other: ctrlShift(ui.KeyB), Run: func(a *App) { a.toggleSidebar() }}
	cmdSearchPanes = command{Title: "Search Tabs and Panes", Accel: "CmdOrCtrl+Shift+F", Keys: "⇧⌘F", Other: ctrlShift(ui.KeyF), Run: func(a *App) { a.searchPanes() }}
	cmdMachines    = command{Title: "Machines…", Accel: "CmdOrCtrl+Shift+M", Keys: "⇧⌘M", Other: ctrlShift(ui.KeyM), Run: func(a *App) { a.toggleMachines() }}
	cmdCheatSheet  = command{Title: "Keyboard Shortcuts…", Accel: "CmdOrCtrl+/", Keys: "⌘/", Other: ctrlShift(ui.KeySlash), Run: func(a *App) { a.openCheatSheet() }}
	cmdWorkspace   = command{Title: "Open Workspace (AI Team)", Run: func(a *App) { a.openWorkspace() }}
	cmdEndAll      = command{Title: "Quit and End All Sessions", Accel: "CmdOrCtrl+Alt+Q", Keys: "⌥⌘Q", Run: func(a *App) { a.quitAndEnd() }}
)

// paletteCommands are those the command palette lists, before the tabs.
var paletteCommands = []*command{
	&cmdNewTab, &cmdWorkspace, &cmdOpenFolder, &cmdSplitRight, &cmdSplitDown, &cmdZoom, &cmdEqualize, &cmdClosePane, &cmdCloseTab, &cmdReopenClosed,
	&cmdNextTab, &cmdPrevTab, &cmdLatestUnread, &cmdActivity, &cmdRenameTab,
	&cmdFocusLeft, &cmdFocusRight, &cmdFocusUp, &cmdFocusDown,
	&cmdSwapLeft, &cmdSwapRight, &cmdSwapUp, &cmdSwapDown,
	&cmdGrowLeft, &cmdGrowRight, &cmdGrowUp, &cmdGrowDown,
	&cmdSidebar, &cmdSearchPanes, &cmdMachines,
	&cmdBigger, &cmdSmaller, &cmdActualSize, &cmdLight, &cmdDark, &cmdSystem,
	&cmdSettings, &cmdCheatSheet,
	&cmdClearScroll, &cmdRestart, &cmdEndAll,
	&cmdPairPhone,
}

// commands are all of them.
var commands = append(slices.Clone(paletteCommands), &cmdPalette, &cmdPalette2, &cmdClear)

func init() {
	for _, cmd := range commands {
		macPresetAccels[cmd] = cmd.Accel
	}
	if runtime.GOOS == "darwin" {
		return
	}
	for _, cmd := range commands {
		cmd.Accel, cmd.Keys = "", ""
		if cmd.Other != (shortcut{}) {
			cmd.Accel = cmd.Other.String()
			cmd.Keys = cmd.Accel
		}
	}
}

// shortcut is a key with modifiers, elsewhere than on macOS.
type shortcut struct {
	Mods ui.Modifiers
	Key  ui.Key
}

func ctrlShift(k ui.Key) shortcut { return shortcut{ui.Ctrl | ui.Shift, k} }

// showTabKey is the shortcut of the nth tab, from 1 to 9.
func showTabKey(n int) shortcut { return ctrlShift(ui.Key0 + ui.Key(n)) }

// String writes the shortcut as menus take it, and as Windows shows it:
// "Ctrl+Shift+T".
func (s shortcut) String() string {
	var parts []string
	for _, m := range []struct {
		mod  ui.Modifiers
		name string
	}{{ui.Ctrl, "Ctrl"}, {ui.Alt, "Alt"}, {ui.Shift, "Shift"}} {
		if s.Mods&m.mod != 0 {
			parts = append(parts, m.name)
		}
	}
	var key string
	switch k := s.Key; {
	case k >= ui.KeyA && k <= ui.KeyZ:
		key = string(rune('A' + k - ui.KeyA))
	case k >= ui.Key0 && k <= ui.Key9:
		key = string(rune('0' + k - ui.Key0))
	default:
		key = map[ui.Key]string{
			ui.KeyEnter: "Enter", ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
			ui.KeyLeft: "Left", ui.KeyRight: "Right", ui.KeyUp: "Up", ui.KeyDown: "Down",
			ui.KeyEqual: "=", ui.KeyMinus: "-", ui.KeySlash: "/", ui.KeyComma: ",",
		}[k]
	}
	return strings.Join(append(parts, key), "+")
}

// menu builds the menu bar, whose items run commands in the window.
func (a *App) menu() *mygo.Menu {
	item := func(cmd *command) *mygo.MenuItem {
		it := &mygo.MenuItem{Label: cmd.Title, Accelerator: effectiveAccel(cmd), Click: func(*mygo.MenuItem, *mygo.Window) {
			a.run(cmd)
		}}
		if a.menuCommands == nil {
			a.menuCommands = map[*command][]*mygo.MenuItem{}
		}
		a.menuCommands[cmd] = append(a.menuCommands[cmd], it)
		return it
	}
	a.newTabMenu = item(&cmdNewTab)
	a.closePaneMenu = item(&cmdClosePane)
	backAccel, forwardAccel, devToolsAccel := "", "", "CmdOrCtrl+Shift+I"
	if runtime.GOOS == "darwin" {
		backAccel, forwardAccel, devToolsAccel = "Cmd+[", "Cmd+]", "Cmd+Alt+I"
	}
	tabItems := []*mygo.MenuItem{item(&cmdNextTab), item(&cmdPrevTab), item(&cmdLatestUnread), item(&cmdActivity), mygo.Separator()}
	for i := 1; i <= 9; i++ {
		i := i
		accel := fmt.Sprintf("CmdOrCtrl+%d", i)
		if runtime.GOOS != "darwin" {
			accel = showTabKey(i).String()
		}
		tabItems = append(tabItems, &mygo.MenuItem{
			Label: fmt.Sprintf("Show Tab %d", i), Accelerator: accel,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				a.do(func() { a.showTab(i) })
			},
		})
	}
	appearance := func(label, v string) *mygo.MenuItem {
		it := &mygo.MenuItem{Label: label, Type: mygo.MenuItemRadio, Checked: prefs.Appearance == v, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.setAppearance(v)
		}}
		if a.appearanceMenus == nil {
			a.appearanceMenus = map[string]*mygo.MenuItem{}
		}
		a.appearanceMenus[v] = it
		return it
	}
	appMenu := &mygo.MenuItem{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
		{Role: mygo.RoleAbout}, mygo.Separator(), item(&cmdSettings), mygo.Separator(),
		{Role: mygo.RoleServices}, mygo.Separator(), {Role: mygo.RoleHide},
		{Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide}, mygo.Separator(), a.quitItem(),
	}}
	viewSettings := &mygo.MenuItem{Label: "Settings…", Hidden: runtime.GOOS == "darwin", Click: func(*mygo.MenuItem, *mygo.Window) { a.run(&cmdSettings) }}
	if runtime.GOOS != "darwin" {
		viewSettings.Accelerator = effectiveAccel(&cmdSettings)
		a.menuCommands[&cmdSettings] = append(a.menuCommands[&cmdSettings], viewSettings)
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		appMenu,
		{Label: "Shell", Submenu: []*mygo.MenuItem{
			a.newTabMenu,
			item(&cmdOpenFolder),
			mygo.Separator(),
			item(&cmdSplitRight),
			item(&cmdSplitDown),
			mygo.Separator(),
			a.closePaneMenu,
			item(&cmdCloseTab),
			item(&cmdReopenClosed),
			mygo.Separator(),
			item(&cmdRestart),
			item(&cmdEndAll),
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo},
			{Role: mygo.RoleRedo},
			mygo.Separator(),
			{Role: mygo.RoleCut},
			{Role: mygo.RoleCopy},
			{Role: mygo.RolePaste},
			{Role: mygo.RoleSelectAll},
			mygo.Separator(),
			item(&cmdClear),
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			viewSettings,
			mygo.Separator(),
			item(&cmdPalette),
			item(&cmdPalette2),
			mygo.Separator(),
			item(&cmdSidebar),
			item(&cmdSearchPanes),
			item(&cmdMachines),
			mygo.Separator(),
			item(&cmdZoom),
			item(&cmdEqualize),
			mygo.Separator(),
			{Label: "Focus", Submenu: []*mygo.MenuItem{item(&cmdFocusLeft), item(&cmdFocusRight), item(&cmdFocusUp), item(&cmdFocusDown)}},
			{Label: "Move", Submenu: []*mygo.MenuItem{item(&cmdSwapLeft), item(&cmdSwapRight), item(&cmdSwapUp), item(&cmdSwapDown)}},
			{Label: "Resize", Submenu: []*mygo.MenuItem{item(&cmdGrowLeft), item(&cmdGrowRight), item(&cmdGrowUp), item(&cmdGrowDown)}},
			mygo.Separator(),
			item(&cmdBigger),
			item(&cmdSmaller),
			item(&cmdActualSize),
			{Label: "Appearance", Submenu: []*mygo.MenuItem{
				appearance("System", ""),
				appearance("Light", "light"),
				appearance("Dark", "dark"),
			}},
			mygo.Separator(),
			{Role: mygo.RoleToggleFullScreen},
			{Role: mygo.RoleToggleDevTools, Label: "Inspector", Hidden: !mygo.IsDev()},
		}},
		{Label: "Tabs", Submenu: append(tabItems, mygo.Separator(), item(&cmdRenameTab))},
		{Label: "Browser", Submenu: []*mygo.MenuItem{
			a.browserMenuItem("Focus Address Bar", "CmdOrCtrl+L", func(*mygo.Page) {
				if p := a.focusedBrowser(); p != nil {
					p.browserState().AddrFocus = true
				}
			}),
			a.browserMenuItem("Reload", "CmdOrCtrl+R", func(p *mygo.Page) { p.Reload() }),
			a.browserMenuItem("Find in Page", "CmdOrCtrl+F", func(*mygo.Page) {
				if p := a.focusedBrowser(); p != nil {
					p.browserState().FindOpen, p.browserState().FindFocus = true, true
				}
			}),
			mygo.Separator(),
			a.browserMenuItem("Back", backAccel, func(p *mygo.Page) { p.GoBack() }),
			a.browserMenuItem("Forward", forwardAccel, func(p *mygo.Page) { p.GoForward() }),
			a.browserMenuItem("Developer Tools", devToolsAccel, func(p *mygo.Page) { p.OpenDevTools() }),
		}},
		{Role: mygo.RoleWindowMenu},
		{Role: mygo.RoleHelp, Submenu: []*mygo.MenuItem{item(&cmdCheatSheet)}},
	})
}

// do changes the state on the main thread, from a menu, and draws.
func (a *App) do(fn func()) {
	if a.win == nil {
		return
	}
	a.win.Update(fn)
}

// run runs a command of the menus, on the main thread. New Tab opens the
// window again when it was closed.
func (a *App) run(cmd *command) {
	if a.win == nil {
		if cmd == &cmdNewTab {
			mygo.RunOnMain(a.open)
		} else if cmd == &cmdSettings {
			mygo.RunOnMain(a.openSettings)
		}
		return
	}
	a.do(func() {
		if a.win != nil {
			cmd.Run(a)
		}
	})
}

func (a *App) closeFocused() {
	if t := a.tab(); t != nil && t.Focus != nil {
		if runtime.GOOS == "darwin" && t.Focus.browserState() != nil {
			b := t.Focus.browserState()
			a.closeBrowserTab(t.Focus, b.Current)
			return
		}
		a.requestClosePane(t.Focus)
	}
}

func (a *App) closeActiveTab() {
	if t := a.tab(); t != nil {
		a.requestCloseTabs([]*Tab{t})
	}
}

// showTab shows the nth tab, from 1; 9 is the last.
func (a *App) showTab(n int) {
	// In a Browser pane with page tabs (macOS), the keys pick a page tab,
	// as in a browser; Cmd-9 is the last one.
	if p := a.focusedBrowser(); p != nil && runtime.GOOS == "darwin" {
		if b := p.browserState(); len(b.Tabs) > 1 {
			if n == 9 || n > len(b.Tabs) {
				n = len(b.Tabs)
			}
			a.selectBrowserTab(p, n-1)
			return
		}
	}
	if n == 9 {
		a.selectTab(len(a.tabs) - 1)
	} else {
		a.selectTab(n - 1)
	}
}

// cycleBrowserOrTab moves between the page tabs of a focused Browser pane
// that has several (macOS), and otherwise between the window's tabs.
func (a *App) cycleBrowserOrTab(d int) {
	if p := a.focusedBrowser(); p != nil && runtime.GOOS == "darwin" {
		if b := p.browserState(); len(b.Tabs) > 1 {
			a.selectBrowserTab(p, ((b.Selected+d)%len(b.Tabs)+len(b.Tabs))%len(b.Tabs))
			return
		}
	}
	a.cycleTab(d)
}

func (a *App) cycleTab(d int) {
	if n := len(a.tabs); n > 1 {
		a.selectTab(((a.active+d)%n + n) % n)
	}
}

func (a *App) startRename() {
	if t := a.tab(); t != nil {
		a.renaming, a.renameText, a.renameFocus = t, t.Name, false
		a.focusReq = nil // the field takes the focus
	}
}

func (a *App) clearFocused() {
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.terminal() != nil {
		// Clear the scrollback and the screen, and have the shell draw
		// its prompt again, as Command-K does in Terminal.
		t.Focus.terminal().Feed([]byte("\x1b[H\x1b[2J\x1b[3J"))
		if t.Focus.info.Idle {
			t.Focus.terminal().Send([]byte{0x0c})
		}
	}
}

// restartFocused ends the focused pane's session and starts a shell in
// its place, in the same directory.
func (a *App) restartFocused() {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.terminalState() == nil {
		return
	}
	old := t.Focus
	cols, rows := 80, 24
	if old.terminal() != nil {
		cols, rows = old.terminal().Size()
	}
	p := a.newPane(a.currentDir(), cols, rows)
	p.Tab, p.Node = t, old.Node
	old.Node.Pane = p
	old.closed = true
	if old.terminal() != nil {
		old.terminal().Close()
	}
	go a.client.Kill(old.SID)
	if t.Zoom == old {
		t.Zoom = p
	}
	t.Focus = nil
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

// quitAndEnd ends this machine's sessions and quits. Other machines'
// sessions run on: their window is the one to end them from.
func (a *App) quitAndEnd() {
	if !a.guardUnsavedEdits("Discard and Quit", func() {}, a.quitAndEnd) {
		return
	}
	c := a.client
	if h := a.hosts[localMachine]; h.ready() {
		c = h.client
	} else if a.isRemote() {
		c = nil
	}
	a.quitting = true
	if !a.isRemote() {
		for _, t := range a.tabs {
			for _, p := range t.panes() {
				p.closed = true
			}
		}
	}
	go func() {
		if c != nil {
			c.Shutdown()
		}
		mygo.App.Quit()
	}()
}

// confirmQuitAndEnd asks before ending this machine's sessions, from the
// tray, where the window's Quit and End command is out of sight.
func (a *App) confirmQuitAndEnd() {
	n := 0
	if h := a.hosts[localMachine]; h.ready() {
		if infos, err := h.client.List(); err == nil {
			for _, in := range infos {
				if !in.Exited {
					n++
				}
			}
		}
	}
	msg := "End the terminal sessions on " + thisMachine() + " and quit?"
	if n == 1 {
		msg = "End the terminal session on " + thisMachine() + " and quit?"
	} else if n > 1 {
		msg = fmt.Sprintf("End %d terminal sessions on %s and quit?", n, thisMachine())
	}
	res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning, Title: "Quit and End Sessions",
		Message: msg, Detail: quitAndEndDetail(a.teamWork()),
		Buttons: []string{"End Sessions and Quit", "Cancel"}, DefaultButton: 1, CancelButton: 1, DestructiveButtons: []int{0}})
	if err != nil || res.Button != 0 {
		return
	}
	a.quitAndEnd()
}

// quitDesktop quits the app, the tray included; every machine's sessions
// run on.
func (a *App) quitDesktop() { mygo.App.Quit() }

// The modes of the command palette.
const (
	paletteCommandsMode = ""
	paletteActivity     = "activity"
)

func (a *App) openPalette() {
	a.cheatOpen = false
	a.paletteOpen, a.paletteQuery, a.paletteSel, a.paletteMode = true, "", 0, paletteCommandsMode
	a.focusReq = nil // the palette takes the focus
}

// shortcuts handles the keys the menus do not: Control-Tab between tabs,
// and commands given keys by a preset or the settings. The window's
// shortcuts come before the terminal's keys.
func (a *App) shortcuts() {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.empty && !a.sidebarFocused && !a.paletteOpen && !a.hostOpen && !a.cheatOpen && a.renaming == nil {
		p := t.Focus
		for _, plugin := range panePlugins.All() {
			if !a.paneOffered(plugin.Kind) {
				continue
			}
			ui.Shortcut(0, plugin.Key, func() {
				kind := plugin.Kind
				a.later(func() { a.startRegisteredPane(p, kind) })
			})
		}
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		if c.Shortcut(0, ui.KeyO) && !a.isRemote() {
			a.later(func() { a.chooseEmptyDir(p) })
		}
		launchers, _, _ := launchersFor(p.startDir)
		for i, key := range launcherKeys {
			if i < len(launchers) && c.Shortcut(0, key) {
				l := launchers[i]
				a.later(func() { a.openLauncher(p, l) })
			}
		}
	}
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.instance != nil {
		if binding, ok := paneBindings[t.Focus.instance.Kind()]; ok && binding.keys != nil {
			binding.keys(a)
		}
	}
	ui.Shortcut(ui.Ctrl, ui.KeyTab, func() {
		a.cycleBrowserOrTab(1)
	})
	ui.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab, func() {
		a.cycleBrowserOrTab(-1)
	})
	for _, cmd := range commands {
		if len(a.menuCommands[cmd]) > 0 {
			continue
		}
		if acc := effectiveAccel(cmd); acc != "" && (prefs.KeyboardPreset != "" || prefs.Shortcuts[cmd.Title] != "") {
			if mods, key, ok := parsePresetShortcut(acc); ok && c.Shortcut(mods, key) {
				a.later(func() { cmd.Run(a) })
			}
		}
	}

}

// paletteItem is a row of the command palette: a command, or a pane to
// go to. section, when set, is a heading shown above the row.
type paletteItem struct {
	title, detail, keys string
	glyph               string
	section             string
	run                 func()
}

func (a *App) paletteItems() []paletteItem {
	var items []paletteItem
	q := strings.ToLower(strings.TrimSpace(a.paletteQuery))
	match := func(s string) bool { return q == "" || fuzzy(strings.ToLower(s), q) }
	for ti, t := range a.tabs {
		for _, p := range t.panes() {
			name, detail := p.label()
			if !match(fmt.Sprintf("%s %s tab %d", name, detail, ti+1)) {
				continue
			}
			ti, t, p := ti, t, p
			items = append(items, paletteItem{
				title: name, detail: detail, glyph: paneProgram(p).Glyph,
				keys: fmt.Sprintf("Tab %d", ti+1),
				run: func() {
					a.selectTab(ti)
					t.setFocus(p)
					a.focusReq = p
				},
			})
		}
	}
	for _, cmd := range paletteCommands {
		if cmd.Hidden || !match(cmd.Title) {
			continue
		}
		cmd := cmd
		items = append(items, paletteItem{title: cmd.Title, keys: effectiveKeys(cmd), glyph: "command", run: func() { cmd.Run(a) }})
	}
	// The launchers of the empty pane, global and the project's, run in
	// the focused pane when it is empty or in a new one beside it.
	launchers, _, _ := launchersFor(a.currentDir())
	for _, l := range launchers {
		if !match("launch " + l.Name + " " + l.detail()) {
			continue
		}
		l := l
		items = append(items, paletteItem{title: "Launch: " + l.Name, detail: l.detail(), glyph: l.glyph(), run: func() { a.openLauncherFromPalette(l) }})
	}
	// The machines the window can show, once something is typed.
	if q != "" {
		for _, m := range a.machines() {
			if m.ID == a.current || !match("switch to machine "+m.Name+" "+m.Target) {
				continue
			}
			id, detail, glyph := m.ID, "ssh "+m.Target, "server"
			if !m.remote() {
				detail, glyph = "this computer", "laptop"
			}
			items = append(items, paletteItem{title: "Switch to Machine: " + m.Name, detail: detail, glyph: glyph, run: func() { a.switchMachine(id) }})
		}
	}
	return items
}

// fuzzy reports whether the letters of q appear in s, in order.
func fuzzy(s, q string) bool {
	if strings.Contains(s, q) {
		return true
	}
	i := 0
	for _, r := range s {
		if i < len(q) && byte(r) == q[i] {
			i++
		}
	}
	return i == len(q)
}

// palette draws the command palette, over the window.
func (a *App) palette(k *colors) {
	c := ui.Current()
	if !a.paletteOpen {
		return
	}
	items := a.paletteItems()
	placeholder := "Type a command, or the name of a pane…"
	empty := "No matches"
	if a.paletteMode == paletteActivity {
		items = a.activityItems(c.Now())
		placeholder, empty = "Filter activity…", "Nothing running"
		if a.paletteQuery != "" {
			empty = "No matches"
		}
	}
	a.paletteSel = min(max(a.paletteSel, 0), max(len(items)-1, 0))
	was := a.paletteOpen
	// reveal scrolls the selection into view in the frame the keys or the
	// query move it, and only then, so that the wheel scrolls the list.
	reveal := false
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep a.paletteOpen in a *ui.Signal and pass it
	ui.DialogBase(&a.paletteOpen, func(backdrop, panel ui.Element) {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Justify is an attribute now: put s.Justify(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		backdrop.Background(k.backdrop).Justify(style.Start).Padding(78, 0, 0, 0)
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Overflow(s.Clip) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MaxHeight is an attribute now: put s.MaxHeight(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		panel.Width(560).MaxHeight(440).Radius(16).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 24, 60, -8, style.RGBA(0, 0, 0, 0.28)).Shadow(0, 2, 6, 0, style.RGBA(0, 0, 0, 0.06)).Clip()
		// TODO(mygo 1.0): .BorderColor(k.panelBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Padding(12, 16), style.Gap(10), style.Align(style.Center), style.BorderColor(k.panelBorder), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("search")).Style(style.Width(17), style.Height(17), style.TextColor(k.textFaint))
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep a.paletteQuery in a *ui.Signal and pass it
			in := ui.TextInputBase(&a.paletteQuery).Placeholder(placeholder).Style(style.Grow(1), style.FontSize(15)).AutoFocus()
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if in.Changed() {
				a.paletteSel, reveal = 0, true
			}
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			if in.Shortcut(0, ui.KeyDown) {
				a.paletteSel, reveal = min(a.paletteSel+1, len(items)-1), true
			}
			if in.Shortcut(0, ui.KeyUp) {
				a.paletteSel, reveal = max(a.paletteSel-1, 0), true
			}
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if in.Submitted() && len(items) > 0 {
				a.paletteOpen = false
				items[a.paletteSel].run()
			}
		})
		sections := 0
		for _, it := range items {
			if it.section != "" {
				sections++
			}
		}
		listH := float32(min(max(len(items), 1)*34+sections*26+12, 384))
		// TODO(mygo 1.0): .Height(listH) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.ScrollView().Style(style.Height(listH), style.Padding(6)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(items) == 0 {
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(empty).Style(style.FontSize(13), style.TextColor(k.textFaint), style.Padding(14))
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, it := range items {
				if it.section != "" {
					// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(it.section).Key("section-"+it.section).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(k.textFaint), style.Padding(8, 10, 4, 10), style.Height(26))
				}
				row := ui.Row().Key(i).Style(style.Height(34), style.Padding(0, 10), style.Gap(10), style.Radius(8), style.Align(style.Center), style.Cursor(style.CursorPointer))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if i == a.paletteSel {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(k.panelSel)
					if reveal {
						// TODO(mygo 1.0): .ScrollIntoView takes ui.ScrollIntoViewOptions{Align: …} in 1.0 (zero: as little as shows it) and returns nothing
						row.ScrollIntoView()
					}
				} else if row.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					row.Background(k.hover)
				}
				// TODO(mygo 1.0): this handler changes a.paletteOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				row.OnClick(func() {
					a.paletteOpen = false
					it.run()
				})
				row.Children(func() {
					// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(programIcon(it.glyph)).Style(style.Width(15), style.Height(15), style.TextColor(k.textMuted))
					// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(it.title).Style(style.FontSize(13.5), style.FontWeight(500), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(0.3), style.MinWidth(0))
					if it.detail != "" {
						// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(it.detail).Style(style.FontSize(13), style.TextColor(k.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.Shrink(1), style.MinWidth(0))
					}
					ui.Spacer()
					if it.keys != "" {
						// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(it.keys).Style(style.FontSize(12), style.TextColor(k.textFaint), style.Padding(2, 7), style.Radius(6), style.Background(k.hover), style.NoShrink(true))
					}
				})
			}
		})
	})
	if was && !a.paletteOpen {
		if t := a.tab(); t != nil && a.focusReq == nil {
			a.focusReq = t.Focus
		}
	}
}

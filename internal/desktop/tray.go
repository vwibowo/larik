package desktop

import (
	"bytes"
	"fmt"
	"image/png"
	"log"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The tray is Larik Desktop's icon in the menu bar (the notification area
// elsewhere): an inbox of what waits on the user on every machine, and the
// way to open the window again or quit for good. With it, closing the
// window leaves Desktop running there, watching and notifying.

// trayState is the tray icon and what it shows now.
type trayState struct {
	icon *mygo.Tray
	// sig is what the menu, title and icon were built from last, so that
	// they are only built again when it changes.
	sig  string
	dark bool
}

// trayMaxRows is how many rows a section of the inbox lists; the rest are
// in the Activity view.
const trayMaxRows = 8

// applyTrayPref adds or removes the icon after Settings changed it; set in
// init, as Settings and the tray's menu reach each other.
var applyTrayPref func(a *App)

func init() {
	applyTrayPref = func(a *App) {
		if trayOn() {
			a.startTray()
		} else {
			a.stopTray()
		}
		a.syncQuitMenu()
	}
}

// trayOn tells that Desktop keeps an icon in the menu bar.
func trayOn() bool { return !prefs.TrayHidden }

// startTray makes the icon, unless Settings turned it off.
func (a *App) startTray() {
	if !trayOn() || a.tray != nil {
		return
	}
	icon, err := mygo.NewTray(mygo.TrayOptions{ID: "larik-desktop", Icon: trayIcon(false, false), IconIsTemplate: true, ToolTip: "Larik Desktop"})
	if err != nil {
		log.Printf("tray: %v", err)
		return
	}
	a.tray = &trayState{icon: icon, dark: icon.Dark()}
	icon.OnAppearanceChange(func() {
		if a.tray != nil {
			a.tray.dark, a.tray.sig = icon.Dark(), ""
			a.syncTray()
		}
	})
	a.syncTray()
}

// stopTray removes the icon.
func (a *App) stopTray() {
	if a.tray != nil {
		a.tray.icon.Destroy()
		a.tray = nil
	}
}

// syncTray shows the inbox in the tray, when it changed.
func (a *App) syncTray() {
	if a.tray == nil {
		return
	}
	items, working := a.inbox()
	sig := a.traySignature(items, working)
	if sig == a.tray.sig {
		return
	}
	a.tray.sig = sig
	n := len(items)
	if n > 0 {
		a.tray.icon.SetIcon(trayIcon(true, a.tray.dark), false)
	} else {
		a.tray.icon.SetIcon(trayIcon(false, false), true)
	}
	if runtime.GOOS == "darwin" {
		title := ""
		if n > 0 {
			title = strconv.Itoa(n)
		}
		a.tray.icon.SetTitle(title)
	}
	a.tray.icon.SetToolTip(trayToolTip(items, working))
	a.tray.icon.SetMenu(a.trayMenu(items, working))
}

func (a *App) traySignature(items []trayItem, working int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v|%s|%d|%v|", a.win != nil, a.current, working, a.tray.dark)
	for _, it := range items {
		fmt.Fprintf(&b, "%d/%s/%s/%s/%s\n", it.kind, it.machine, it.sid, it.title, it.detail)
	}
	for _, m := range a.machines() {
		st, _ := a.hostState(m.ID)
		fmt.Fprintf(&b, "%s=%d;", m.ID, st)
	}
	return b.String()
}

func trayToolTip(items []trayItem, working int) string {
	waiting, unread := 0, 0
	for _, it := range items {
		if it.kind == trayWaiting {
			waiting++
		} else {
			unread++
		}
	}
	var parts []string
	if waiting > 0 {
		parts = append(parts, fmt.Sprintf("%d waiting on you", waiting))
	}
	if unread > 0 {
		parts = append(parts, fmt.Sprintf("%d to look at", unread))
	}
	if working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", working))
	}
	if len(parts) == 0 {
		return "Larik Desktop"
	}
	return "Larik Desktop — " + strings.Join(parts, ", ")
}

// trayMenu is the tray's menu: the inbox, then the window, the machines
// and quitting.
func (a *App) trayMenu(items []trayItem, working int) *mygo.Menu {
	var menu []*mygo.MenuItem
	section := func(kind trayKind, heading string) {
		var rows []trayItem
		for _, it := range items {
			if it.kind == kind {
				rows = append(rows, it)
			}
		}
		if len(rows) == 0 {
			return
		}
		menu = append(menu, &mygo.MenuItem{Label: heading, Disabled: true})
		for i, it := range rows {
			if i == trayMaxRows {
				menu = append(menu, &mygo.MenuItem{Label: fmt.Sprintf("%d more in Activity…", len(rows)-trayMaxRows),
					Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow(); a.openActivity() }})
				break
			}
			it := it
			sub := it.detail
			if it.machine != localMachine {
				if sub != "" {
					sub += " · "
				}
				sub += it.machineName
			}
			menu = append(menu, &mygo.MenuItem{Label: it.title, Subtitle: sub,
				Click: func(*mygo.MenuItem, *mygo.Window) { a.openInboxItem(it) }})
		}
	}
	section(trayWaiting, "Waiting on You")
	section(trayUnread, "Needs a Look")
	if working > 0 {
		label := "1 agent working"
		if working > 1 {
			label = fmt.Sprintf("%d agents working", working)
		}
		menu = append(menu, &mygo.MenuItem{Label: label, Disabled: true})
	}
	if len(menu) == 0 {
		menu = append(menu, &mygo.MenuItem{Label: "Nothing needs you", Disabled: true})
	}
	menu = append(menu, mygo.Separator(),
		&mygo.MenuItem{Label: "Open Larik Desktop", Click: func(*mygo.MenuItem, *mygo.Window) { a.showWindow() }},
		&mygo.MenuItem{Label: "New Terminal", Click: func(*mygo.MenuItem, *mygo.Window) {
			opened := a.win == nil
			a.showWindow()
			if !opened || len(a.tabs) > 1 || a.tab() == nil || !a.tab().Focus.empty {
				a.newTab(a.currentDir())
			}
			if t := a.tab(); t != nil && t.Focus != nil && t.Focus.empty {
				a.startTerminal(t.Focus, 0, 0)
			}
		}},
	)
	var machines []*mygo.MenuItem
	for _, m := range a.machines() {
		id := m.ID
		label := m.Name
		state, _ := a.hostState(id)
		switch state {
		case connReady:
			if id != localMachine {
				label += " · connected"
			}
		case connConnecting:
			label += " · connecting…"
		case connDisconnecting:
			label += " · disconnecting…"
		case connFailed, connLost, connDisconnected:
			label += " · not connected"
		}
		machines = append(machines, &mygo.MenuItem{Label: label, Type: mygo.MenuItemCheckbox, Checked: a.win != nil && id == a.current,
			Disabled: state == connDisconnecting,
			Click:    func(*mygo.MenuItem, *mygo.Window) { a.showMachineWindow(id) }})
	}
	if len(machines) > 1 {
		menu = append(menu, &mygo.MenuItem{Label: "Machines", Submenu: machines})
	}
	menu = append(menu, mygo.Separator(),
		&mygo.MenuItem{Label: "Pair a Phone…", Click: func(*mygo.MenuItem, *mygo.Window) {
			if err := a.pairPhone(); err != nil {
				mygo.Dialog.Message(mygo.MessageOptions{Type: mygo.MessageWarning, Title: "Could not pair a phone", Message: err.Error()})
			}
		}},
		&mygo.MenuItem{Label: "Settings…", Click: func(*mygo.MenuItem, *mygo.Window) { a.openSettings() }},
		&mygo.MenuItem{Label: "Quit Larik Desktop", Click: func(*mygo.MenuItem, *mygo.Window) { a.quitDesktop() }},
		&mygo.MenuItem{Label: "Quit and End " + possessive(thisMachine()) + " Sessions…", Click: func(*mygo.MenuItem, *mygo.Window) { a.confirmQuitAndEnd() }},
	)
	return mygo.NewMenu(menu)
}

// quitKeepsTray tells that ⌘Q closes the window, Desktop living on in the
// menu bar, rather than ending it.
func quitKeepsTray() bool {
	return runtime.GOOS == "darwin" && prefs.QuitKeepsTray && trayOn()
}

// quitLabel names what ⌘Q does now.
func quitLabel() string {
	if quitKeepsTray() {
		return "Close to Menu Bar"
	}
	return "Quit Larik Desktop"
}

// quitItem is the app menu's ⌘Q: it quits, or, with Settings › Workspace ›
// ⌘Q keeps Larik in the menu bar, closes the window.
func (a *App) quitItem() *mygo.MenuItem {
	a.quitMenu = &mygo.MenuItem{Label: quitLabel(), Accelerator: "Cmd+Q", Click: func(*mygo.MenuItem, *mygo.Window) { a.quitFromMenu() }}
	return a.quitMenu
}

func (a *App) quitFromMenu() {
	if quitKeepsTray() && a.tray != nil {
		if a.win != nil {
			a.win.Close()
		}
		return
	}
	mygo.App.Quit()
}

// syncQuitMenu names ⌘Q after a setting that changes it changed.
func (a *App) syncQuitMenu() {
	if a.quitMenu != nil && a.quitMenu.Label != quitLabel() {
		a.quitMenu.SetLabel(quitLabel())
	}
}

// possessive turns "This Mac" into "This Mac's".
func possessive(s string) string { return s + "’s" }

// showWindow opens the window, or brings it forward.
func (a *App) showWindow() {
	if a.win == nil {
		a.open()
		return
	}
	a.win.Show()
	a.win.Focus()
}

// showMachineWindow opens the window on machine id.
func (a *App) showMachineWindow(id string) {
	if a.win == nil {
		if h := a.hosts[id]; h != nil && h.state == connReady {
			a.current = id
		}
		a.open()
	} else {
		a.showWindow()
	}
	if a.current != id {
		a.switchMachine(id)
	}
}

// trayIcons are the tray's images, made once: the template mark, and the
// mark with a dot for the light and the dark menu bar.
var trayIcons = map[[2]bool][]byte{}

// trayIcon is the tray's image: the mark alone, as a template macOS tints
// to the menu bar, or with a dot, the mark drawn for a dark or light bar.
func trayIcon(dot, dark bool) []byte {
	key := [2]bool{dot, dark}
	if b, ok := trayIcons[key]; ok {
		return b
	}
	const px = 36 // 18 points
	mark := style.Hex("#000000")
	if dot && dark {
		mark = style.Hex("#ffffff")
	}
	view := func() {
		c := ui.Current()
		c.Root().Style(style.Background(style.Transparent))
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(iconMark).Style(style.FontSize(px*0.86), style.TextColor(mark))
			})
			if dot {
				ui.Box().Style(style.Position(style.Absolute), style.Right(0), style.Top(1), style.Width(13), style.Height(13), style.Radius(6.5), style.Background(style.Hex("#f97316")))
			}
		})
	}
	tt := ui.NewTester(view, px, px)
	tt.Frame()
	var buf bytes.Buffer
	if err := png.Encode(&buf, tt.Image()); err != nil {
		return nil
	}
	trayIcons[key] = buf.Bytes()
	return buf.Bytes()
}

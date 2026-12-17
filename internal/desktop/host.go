package desktop

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/rex"
)

// hostChip shows the machine the sessions run on; a click shows more of
// it, and of the session server.
func (a *App) hostChip(c *ui.Context, k *colors) {
	h := a.hello.Host
	cur := a.currentMachine()
	name, model := h.Name, h.Model
	if a.isRemote() {
		name = cur.Name
	} else if name == "" {
		name, _ = os.Hostname()
		name = strings.TrimSuffix(name, ".local")
	}
	glyph := hostGlyph(h, a.isRemote())
	chip := ui.Row(c).Gap(9).Padding(3, 8, 3, 6).Radius(9).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label("Host " + name).MaxWidth(190).Shrink(0)
	if chip.Hovered() || a.hostOpen {
		chip.Background(k.hover)
	}
	if chip.Clicked() {
		a.hostOpen = !a.hostOpen
		a.addingMachine = false
	}
	state, _ := a.hostState(a.current)
	switching := a.switching != "" && a.switching != a.current
	chip.Children(func() {
		ui.Box(c).Size(19, 19).Children(func() {
			ui.Icon(c, icon(glyph)).Size(19, 19).TextColor(k.textMuted)
			if a.isRemote() || switching || state == connLost {
				col := k.busy
				switch {
				case switching:
					col = k.attention
				case state == connLost:
					col = ui.Hex("#ef4444")
				}
				ui.Box(c).Absolute().Right(-2).Bottom(-1).Size(7, 7).Radius(4).Background(col).Border(1, k.panel)
			}
		})
		ui.Column(c).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(13.5).FontWeight(700).TextColor(k.text.Alpha(0.85)).SingleLine().Ellipsis("…")
			sub := model
			if switching {
				if m, ok := a.machineByID(a.switching); ok {
					sub = "Connecting to " + m.Name + "…"
				}
			}
			ui.Text(c, sub).FontSize(11.5).TextColor(k.textFaint).SingleLine().Ellipsis("…")
		})
	})
	pop := ui.PopoverBase(c, chip, &a.hostOpen, func(panel ui.Element) {
		panel.Margin(8, 0, 0, 0).Width(320).Padding(14).Radius(14).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 12, 32, 0, k.shadowFocused).Gap(12)
		// The form adding a machine takes the place of the details, to
		// fit in a short window.
		if !a.addingMachine {
			a.hostPanel(c, k, name, glyph)
			ui.Divider(c)
		}
		a.machinePicker(c, k)
		if !a.addingMachine {
			a.machineKeys(c, panel)
		}
	})
	if pop.Dismissed() {
		a.hostClosed()
	}
}

// hostGlyph is the icon of a machine, after what its server said of it.
func hostGlyph(h rex.HostInfo, remote bool) string {
	switch {
	case strings.Contains(h.Model, "MacBook"), h.Portable:
		return "laptop"
	case strings.Contains(h.Model, "iMac"):
		return "monitor"
	case strings.HasPrefix(h.OS, "macOS"):
		return "mac-studio"
	case !remote && runtime.GOOS == "windows":
		return "monitor"
	case remote, runtime.GOOS == "linux":
		return "server"
	}
	return "mac-studio"
}

func (a *App) hostPanel(c *ui.Context, k *colors, name, glyph string) {
	h := a.hello.Host
	ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(38, 38).Radius(10).Background(k.hover).Center().Children(func() {
			ui.Icon(c, icon(glyph)).Size(24, 24).TextColor(k.text)
		})
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(14).FontWeight(700).TextColor(k.text).SingleLine().Ellipsis("…")
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				status, _ := a.hostState(a.current)
				where := thisMachine()
				if m := a.currentMachine(); m.remote() {
					where = "via ssh " + m.Target
				}
				dot, word := k.busy, "connected"
				if status == connLost {
					dot, word = ui.Hex("#ef4444"), "disconnected"
				}
				ui.Box(c).Size(7, 7).Radius(4).Background(dot)
				ui.Text(c, where+" · "+word).FontSize(12).TextColor(k.textFaint).SingleLine().Ellipsis("…").MinWidth(0)
			})
		})
	})
	ui.Divider(c)
	row := func(label, value string) {
		if value == "" {
			return
		}
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, label).FontSize(12.5).TextColor(k.textFaint).Width(78)
			ui.Text(c, value).FontSize(12.5).TextColor(k.text).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
		})
	}
	ui.Column(c).Gap(7).Children(func() {
		row("Model", h.Model)
		row("Chip", h.Chip)
		if h.Memory > 0 {
			row("Memory", fmt.Sprintf("%d GB", h.Memory>>30))
		}
		row("System", h.OS)
		row("User", h.User)
	})
	ui.Divider(c)
	sessions, running := 0, 0
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			sessions++
			if !p.info.Idle && p.info.Program != "" {
				running++
			}
		}
	}
	ui.Column(c).Gap(7).Children(func() {
		row("Server", fmt.Sprintf("pid %d · up %s", a.hello.PID, roundDur(time.Since(a.hello.Started))))
		row("Sessions", fmt.Sprintf("%d open, %d running a program", sessions, running))
	})
	note := "Closing Desktop leaves its terminal sessions running. After a computer restart, panes reopen with fresh shells and interrupted Larik conversations resume."
	if a.isRemote() {
		note = "Switching machines or closing Desktop leaves these terminal sessions running on " + a.currentMachine().Name + ". Files and Database panes are only available on " + thisMachine() + "."
	}
	ui.Text(c, note).FontSize(11.5).TextColor(k.textFaint).LineHeight(1.35)
}

func roundDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// thisMachine names the machine the app runs on, as its system does.
func thisMachine() string {
	switch runtime.GOOS {
	case "darwin":
		return "This Mac"
	case "windows":
		return "This PC"
	}
	return "This computer"
}

// machinePicker lists the machines the window can show, and adds one.
func (a *App) machinePicker(c *ui.Context, k *colors) {
	ui.Text(c, "Machines").FontSize(11.5).FontWeight(700).TextColor(k.textFaint)
	ui.Column(c).Gap(2).Margin(-6, -6, 0, -6).Children(func() {
		for _, m := range a.machines() {
			a.machineRow(c.Key("machine-"+m.ID), k, m)
		}
	})
	if !a.addingMachine {
		add := ui.Row(c).Gap(8).Padding(5, 6).Margin(-6, -6, 0, -6).Radius(8).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("Add machine")
		if add.Hovered() {
			add.Background(k.hover)
		}
		if add.Clicked() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		}
		add.Children(func() {
			ui.Icon(c, icon("plus")).Size(14, 14).TextColor(k.textMuted)
			ui.Text(c, "Add machine…").FontSize(12.5).TextColor(k.textMuted)
		})
		ui.Text(c, "Hosts of ~/.ssh/config are listed. Machines are reached with your ssh keys or agent, and need larik installed. 1\u2060–\u20609 switch · N adds · Esc closes").
			FontSize(11).TextColor(k.textFaint).LineHeight(1.35)
		return
	}
	// Escape in the form goes back to the list, rather than closing it all.
	cancel := func() { a.addingMachine, a.hostFocus = false, true }
	ui.Column(c).Gap(7).Children(func() {
		ui.TextInput(c.Key("add-machine-target"), &a.addTarget).Placeholder("ssh destination: host or user@host").
			Label("SSH destination").FillWidth().AutoFocus().OnSubmit(a.addMachine).OnShortcut(0, ui.KeyEscape, cancel)
		ui.TextInput(c.Key("add-machine-name"), &a.addName).Placeholder("Name (optional)").Label("Name").FillWidth().OnSubmit(a.addMachine).OnShortcut(0, ui.KeyEscape, cancel)
		ui.TextInput(c.Key("add-machine-larik"), &a.addLarik).Placeholder("larik path there (optional)").Label("larik path").FillWidth().OnSubmit(a.addMachine).OnShortcut(0, ui.KeyEscape, cancel)
		if a.addErr != "" {
			ui.Text(c, a.addErr).FontSize(11.5).TextColor(ui.Hex("#ef4444"))
		}
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("add-machine-cancel"), "Cancel").Clicked() {
				cancel()
			}
			if ui.Button(c.Key("add-machine-ok"), "Add and Connect").Clicked() {
				a.addMachine()
			}
		})
	})
}

func (a *App) machineRow(c *ui.Context, k *colors, m machine) {
	state, errText := a.hostState(m.ID)
	if a.switching == m.ID {
		state = connConnecting
	}
	current := m.ID == a.current
	row := ui.Row(c).Gap(9).Padding(5, 6).Radius(8).AlignItems(ui.Start).Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label("Switch to " + m.Name).Focusable()
	if a.hostFocus && m.ID == a.currentMachine().ID {
		a.hostFocus = false
		row.Focus()
	}
	if current {
		row.Background(k.panelSel)
	} else if row.Hovered() {
		row.Background(k.hover)
	}
	hovered := row.Hovered()
	glyph := "server"
	if !m.remote() {
		glyph = hostGlyph(a.hosts[localMachine].helloHost(), false)
	} else if h := a.hosts[m.ID]; h != nil && h.state == connReady {
		glyph = hostGlyph(h.hello.Host, true)
	}
	handled := false
	row.Children(func() {
		ui.Icon(c, icon(glyph)).Size(17, 17).TextColor(k.textMuted).Margin(1, 0, 0, 0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, m.Name).FontSize(13).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").MinWidth(0)
				dot := ui.Transparent
				switch state {
				case connReady:
					dot = k.busy
				case connConnecting:
					dot = k.attention
				case connFailed, connLost:
					dot = ui.Hex("#ef4444")
				}
				if dot != ui.Transparent {
					ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
				}
			})
			sub := m.Target
			switch {
			case !m.remote():
				sub = "this computer"
			case state == connConnecting:
				sub = "Connecting…"
			case state == connReady:
				sub = m.Target + " · connected"
			case state == connDisconnecting:
				sub = "Disconnecting…"
			case state == connDisconnected:
				sub = "Disconnected"
			}
			if m.Target == m.Name && (state == connNone || state == connFailed || state == connLost) {
				sub = "ssh"
				if m.Manual {
					sub = "ssh · added"
				}
			}
			ui.Text(c, sub).FontSize(11.5).TextColor(k.textFaint).SingleLine().Ellipsis("…")
			if errText != "" && (state == connFailed || state == connLost) {
				ui.Text(c, errText).FontSize(11).TextColor(ui.Hex("#ef4444")).LineHeight(1.35)
			}
		})
		if current {
			ui.Icon(c, icon("check")).Size(14, 14).TextColor(k.accent).Margin(2, 0, 0, 0)
		} else if m.remote() && hovered && state != connDisconnecting {
			label := "Hide " + m.Name
			if m.Manual {
				label = "Remove " + m.Name
			}
			if iconButton(c, k, "x", label, 20, 12).Clicked() {
				a.forgetMachine(m)
				handled = true
			}
		}
		if m.remote() && state == connReady {
			label := "Disconnect " + m.Name
			button := ui.ButtonBase(c.Key("disconnect")).Size(24, 24).Radius(6).
				Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(label).Tooltip(label)
			color := k.iconMuted
			if button.Hovered() {
				button.Background(k.hover)
				color = k.text
			}
			if button.Pressed() {
				button.Background(k.pressed)
			}
			button.Children(func() { ui.Icon(c, icon("unplug")).Size(16, 16).TextColor(color) })
			if button.Clicked() {
				handled = true
				a.later(c, func() { a.disconnectMachine(m.ID) })
			}
		}
	})
	if row.Clicked() && !handled && state != connDisconnecting {
		if current {
			if state == connLost || state == connFailed {
				a.reconnect()
			}
			return
		}
		a.switchMachine(m.ID)
	}
}

func (h *hostConn) helloHost() rex.HostInfo {
	if h == nil {
		return rex.HostInfo{}
	}
	return h.hello.Host
}

// addMachine adds the machine of the picker's form and switches to it.
func (a *App) addMachine() {
	target := strings.TrimSpace(a.addTarget)
	if !validTarget(target) {
		a.addErr = "Enter an ssh destination, as host or user@host."
		return
	}
	larik := strings.TrimSpace(a.addLarik)
	if larik != "" && !validLarikPath(larik) {
		a.addErr = "The larik path may hold only letters, digits and ./~+@_-"
		return
	}
	m := machine{Name: strings.TrimSpace(a.addName), Target: target, LarikPath: larik}
	list := validMachines(append(slices.DeleteFunc(slices.Clone(prefs.Machines), func(o machine) bool { return o.Target == target }), m))
	prefs.Machines = list
	prefs.HiddenHosts = slices.DeleteFunc(prefs.HiddenHosts, func(h string) bool { return h == target })
	if err := saveSettings(); err != nil {
		a.addErr = err.Error()
		return
	}
	a.addingMachine = false
	for _, added := range list {
		if added.Target == target {
			// A failed attempt with other settings is forgotten.
			if h := a.hosts[added.ID]; h != nil && h.state == connFailed {
				delete(a.hosts, added.ID)
			}
			a.switchMachine(added.ID)
		}
	}
}

// forgetMachine removes a machine added by hand, or hides a host of
// ~/.ssh/config, and lets go of its connection; its sessions run on.
func (a *App) forgetMachine(m machine) {
	state, _ := a.hostState(m.ID)
	if m.ID == a.current || !m.remote() || state == connDisconnecting {
		return
	}
	if m.Manual {
		prefs.Machines = slices.DeleteFunc(slices.Clone(prefs.Machines), func(o machine) bool { return o.Target == m.Target })
	} else if !slices.Contains(prefs.HiddenHosts, m.Target) {
		prefs.HiddenHosts = append(prefs.HiddenHosts, m.Target)
	}
	if err := saveSettings(); err != nil {
		a.err = err.Error()
	}
	if h := a.hosts[m.ID]; h != nil {
		delete(a.hosts, m.ID)
		if a.switching == m.ID {
			a.switching = ""
		}
		if h.client != nil {
			h.client.Close()
		}
		if h.tunnel != nil {
			go h.tunnel.Close()
		}
	}
}

// toggleMachines opens the machine popover with the keyboard focus on the
// window's machine, or closes it.
func (a *App) toggleMachines() {
	if a.hostOpen {
		a.hostOpen = false
		a.hostClosed()
		return
	}
	a.paletteOpen, a.cheatOpen, a.renaming = false, false, nil
	a.hostOpen, a.hostFocus, a.addingMachine = true, true, false
	a.focusReq = nil
	if a.win != nil {
		a.win.Invalidate()
	}
}

// hostClosed gives the focus back to the pane when the popover closes.
func (a *App) hostClosed() {
	a.addingMachine, a.hostFocus = false, false
	if t := a.tab(); t != nil && t.Focus != nil {
		a.focusReq = t.Focus
	}
}

// machineKeys are the popover's keys while it has the focus: 1 to 9 switch
// to that machine, and N adds one.
func (a *App) machineKeys(c *ui.Context, panel ui.Element) {
	for i, m := range a.machines() {
		if i >= len(launcherKeys) {
			break
		}
		if panel.Shortcut(0, launcherKeys[i]) {
			id := m.ID
			a.later(c, func() {
				if state, _ := a.hostState(id); state == connDisconnecting {
					return
				}
				a.hostOpen = false
				a.hostClosed()
				if id != a.current {
					a.switchMachine(id)
				}
			})
		}
	}
	if panel.Shortcut(0, ui.KeyN) {
		a.later(c, func() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		})
	}
}

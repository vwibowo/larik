package desktop

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	"larik/internal/desktop/rex"
)

// hostChip shows the machine the sessions run on; a click shows more of
// it, and of the session server.
func (a *App) hostChip(k *colors) {
	rev := a.revision()
	name := func() string {
		h := a.hello.Host
		name := h.Name
		if a.isRemote() {
			name = a.currentMachine().Name
		} else if name == "" {
			name, _ = os.Hostname()
			name = strings.TrimSuffix(name, ".local")
		}
		return name
	}
	glyph := func() string { return hostGlyph(a.hello.Host, a.isRemote()) }
	open := pane.Field(rev, func() bool { return a.hostOpen }, func(on bool) {
		a.hostOpen = on
		if !on {
			a.hostClosed()
		}
	})
	chip := ui.Row().Style(s.Gap(9), s.Padding(3, 8, 3, 6), s.Radius(9), s.Align(s.Center), s.Cursor(s.CursorPointer), s.MaxWidth(190), s.NoShrink(true),
		s.Hover(s.Background(k.hover)), pane.When(rev, func() bool { return a.hostOpen }, s.Background(k.hover))).
		Role(ui.RoleButton).Label(pane.Live(rev, func() string { return "Host " + name() }))
	chip.OnClick(func() {
		a.hostOpen = !a.hostOpen
		a.addingMachine = false
	})
	switching := func() bool { return a.switching != "" && a.switching != a.current }
	chip.Children(func() {
		ui.Box().Style(s.Width(19), s.Height(19)).Children(func() {
			ui.DynamicOn(pane.Live(rev, glyph), func(g string) {
				ui.Icon(icon(g)).Style(s.Width(19), s.Height(19), s.TextColor(k.textMuted))
			})
			dot := pane.Live(rev, func() s.Color {
				state, _ := a.hostState(a.current)
				switch {
				case switching():
					return k.attention
				case state == connLost:
					return s.Hex("#ef4444")
				case a.isRemote():
					return k.busy
				}
				return s.Transparent
			})
			ui.Show(func() bool { return dot() != s.Transparent }, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Right(-2), s.Bottom(-1), s.Width(7), s.Height(7), s.Radius(4), s.Background(dot), s.BorderWidth(1), s.BorderColor(k.panel))
			})
		})
		ui.Column().Style(s.MinWidth(0)).Children(func() {
			ui.Text(pane.Live(rev, name)).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(k.text.Alpha(0.85)), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(pane.Live(rev, func() string {
				if switching() {
					if m, ok := a.machineByID(a.switching); ok {
						return "Connecting to " + m.Name + "…"
					}
				}
				return a.hello.Host.Model
			})).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
	ui.PopoverBase(chip, open, func(panel ui.Element) {
		a.observe(panel)
		panel.Style(s.Margin(8, 0, 0, 0), s.Width(320), s.Padding(14), s.Radius(14), s.Background(k.panel), s.BorderWidth(1), s.BorderColor(k.panelBorder),
			s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: k.shadowFocused}), s.Gap(12))
		a.machineKeys(panel)
		// The form adding a machine takes the place of the details, to
		// fit in a short window.
		ui.DynamicOn(pane.Live(rev, func() bool { return a.addingMachine }), func(adding bool) {
			ui.Column().Style(s.Gap(12)).Children(func() {
				if !adding {
					a.hostPanel(k, name, glyph)
					ui.Divider()
				}
				a.machinePicker(k, adding)
			})
		})
	})
}

// observe has the window follow the input taken by an overlay's panel, as
// the window's own: the root does not see what goes to overlays.
func (a *App) observe(panel ui.Element) {
	panel.ObserveInput(func(ui.InputEvent) { a.bump() })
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
	case remote, runtime.GOOS == "linux":
		return "server"
	}
	return "mac-studio"
}

func (a *App) hostPanel(k *colors, name, glyph func() string) {
	rev := a.revision()
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(38), s.Height(38), s.Radius(10), s.Background(k.hover), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Icon(icon(glyph())).Style(s.Width(24), s.Height(24), s.TextColor(k.text))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(pane.Live(rev, name)).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"))
			lost := pane.Bool(rev, func() bool { status, _ := a.hostState(a.current); return status == connLost })
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(func() s.Color {
					if lost() {
						return s.Hex("#ef4444")
					}
					return k.busy
				}))
				ui.Text(pane.Live(rev, func() string {
					where := thisMachine()
					if m := a.currentMachine(); m.remote() {
						where = "via ssh " + m.Target
					}
					if lost() {
						return where + " · disconnected"
					}
					return where + " · connected"
				})).Style(s.FontSize(12), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
			})
		})
	})
	ui.Divider()
	row := func(label string, value func() string) {
		v := pane.Live(rev, value)
		ui.Show(func() bool { return v() != "" }, func() {
			ui.Row().Style(s.Gap(12)).Children(func() {
				ui.Text(label).Style(s.FontSize(12.5), s.TextColor(k.textFaint), s.Width(78))
				ui.Text(v).Style(s.FontSize(12.5), s.TextColor(k.text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
			})
		})
	}
	ui.Column().Style(s.Gap(7)).Children(func() {
		row("Model", func() string { return a.hello.Host.Model })
		row("Chip", func() string { return a.hello.Host.Chip })
		row("Memory", func() string {
			if m := a.hello.Host.Memory; m > 0 {
				return fmt.Sprintf("%d GB", m>>30)
			}
			return ""
		})
		row("System", func() string { return a.hello.Host.OS })
		row("User", func() string { return a.hello.Host.User })
	})
	ui.Divider()
	ui.Column().Style(s.Gap(7)).Children(func() {
		row("Server", func() string {
			return fmt.Sprintf("pid %d · up %s", a.hello.PID, roundDur(time.Since(a.hello.Started)))
		})
		row("Sessions", func() string {
			sessions, running := 0, 0
			for _, t := range a.tabs {
				for _, p := range t.panes() {
					sessions++
					if !p.info.Idle && p.info.Program != "" {
						running++
					}
				}
			}
			return fmt.Sprintf("%d open, %d running a program", sessions, running)
		})
	})
	ui.Text(pane.Live(rev, func() string {
		if a.isRemote() {
			return "Switching machines or closing Desktop leaves these terminal sessions running on " + a.currentMachine().Name + ". Files and Database panes are only available on " + thisMachine() + "."
		}
		return "Closing Desktop leaves its terminal sessions running. After a computer restart, panes reopen with fresh shells and interrupted Larik conversations resume."
	})).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.LineHeight(1.35))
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
func (a *App) machinePicker(k *colors, adding bool) {
	rev := a.revision()
	ui.Text("Machines").Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(k.textFaint))
	ui.Column().Style(s.Gap(2), s.Margin(-6, -6, 0, -6)).Children(func() {
		ui.For(pane.Live(rev, a.machines), func(m machine) string { return m.ID + "\x00" + m.Name + "\x00" + m.Target + fmt.Sprint(m.Manual) }, func(m machine) {
			a.machineRow(k, m)
		})
	})
	if !adding {
		add := ui.Row().Style(s.Gap(8), s.Padding(5, 6), s.Margin(-6, -6, 0, -6), s.Radius(8), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(k.hover))).
			Role(ui.RoleButton).Label("Add machine")
		add.OnClick(func() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		})
		add.Children(func() {
			ui.Icon(icon("plus")).Style(s.Width(14), s.Height(14), s.TextColor(k.textMuted))
			ui.Text("Add machine…").Style(s.FontSize(12.5), s.TextColor(k.textMuted))
		})
		ui.Text("Hosts of ~/.ssh/config are listed. Machines are reached with your ssh keys or agent, and need larik installed. 1\u2060–\u20609 switch · N adds · Esc closes").
			Style(s.FontSize(11), s.TextColor(k.textFaint), s.LineHeight(1.35))
		return
	}
	// Escape in the form goes back to the list, rather than closing it all.
	cancel := func() { a.addingMachine, a.hostFocus = false, true; a.bump() }
	submit := func() { a.addMachine(); a.bump() }
	ui.Column().Style(s.Gap(7)).Children(func() {
		target := ui.TextInput(pane.Ptr(rev, &a.addTarget)).Placeholder("ssh destination: host or user@host").OnSubmit(submit)
		target.Key("add-machine-target").Label("SSH destination").Style(s.Width(s.Fill)).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel)
		name := ui.TextInput(pane.Ptr(rev, &a.addName)).Placeholder("Name (optional)").OnSubmit(submit)
		name.Key("add-machine-name").Label("Name").Style(s.Width(s.Fill)).OnShortcut(0, ui.KeyEscape, cancel)
		larik := ui.TextInput(pane.Ptr(rev, &a.addLarik)).Placeholder("larik path there (optional)").OnSubmit(submit)
		larik.Key("add-machine-larik").Label("larik path").Style(s.Width(s.Fill)).OnShortcut(0, ui.KeyEscape, cancel)
		ui.Show(pane.Bool(rev, func() bool { return a.addErr != "" }), func() {
			ui.Text(pane.Live(rev, func() string { return a.addErr })).Style(s.FontSize(11.5), s.TextColor(s.Hex("#ef4444")))
		})
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Key("add-machine-cancel").OnClick(cancel)
			ui.Button("Add and Connect").Key("add-machine-ok").OnClick(submit)
		})
	})
}

// machineLook is what a machine's row shows, made anew as it changes.
type machineLook struct {
	state            connState
	errText, glyph   string
	current, focused bool
}

func (a *App) machineRow(k *colors, m machine) {
	rev := a.revision()
	look := func() machineLook {
		state, errText := a.hostState(m.ID)
		if a.switching == m.ID {
			state = connConnecting
		}
		glyph := "server"
		if !m.remote() {
			glyph = hostGlyph(a.hosts[localMachine].helloHost(), false)
		} else if h := a.hosts[m.ID]; h != nil && h.state == connReady {
			glyph = hostGlyph(h.hello.Host, true)
		}
		return machineLook{state: state, errText: errText, glyph: glyph, current: m.ID == a.current}
	}
	hovered := ui.NewSignal(false)
	handled := false
	row := ui.Row().Key(m.ID).Style(s.Gap(9), s.Padding(5, 6), s.Radius(8), s.Align(s.Start), s.Cursor(s.CursorPointer),
		pane.Attr(rev, func() s.Attr {
			if m.ID == a.current {
				return s.Background(k.panelSel)
			}
			return s.Hover(s.Background(k.hover))
		})).
		Role(ui.RoleButton).Label("Switch to " + m.Name).Focusable()
	row.OnHover(hovered.Set)
	ui.Watch(pane.Live(rev, func() bool { return a.hostFocus && m.ID == a.currentMachine().ID }), func(want, _ bool) {
		if want {
			a.hostFocus = false
			row.Focus()
		}
	})
	row.OnClick(func() {
		l := look()
		if handled || l.state == connDisconnecting {
			handled = false
			return
		}
		if l.current {
			if l.state == connLost || l.state == connFailed {
				a.reconnect()
			}
			return
		}
		a.switchMachine(m.ID)
	})
	row.Children(func() {
		ui.DynamicOn(pane.Live(rev, look), func(l machineLook) {
			ui.Icon(icon(l.glyph)).Style(s.Width(17), s.Height(17), s.TextColor(k.textMuted), s.Margin(1, 0, 0, 0))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(m.Name).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
					dot := s.Transparent
					switch l.state {
					case connReady:
						dot = k.busy
					case connConnecting:
						dot = k.attention
					case connFailed, connLost:
						dot = s.Hex("#ef4444")
					}
					if dot != s.Transparent {
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dot), s.NoShrink(true))
					}
				})
				sub := m.Target
				switch {
				case !m.remote():
					sub = "this computer"
				case l.state == connConnecting:
					sub = "Connecting…"
				case l.state == connReady:
					sub = m.Target + " · connected"
				case l.state == connDisconnecting:
					sub = "Disconnecting…"
				case l.state == connDisconnected:
					sub = "Disconnected"
				}
				if m.Target == m.Name && (l.state == connNone || l.state == connFailed || l.state == connLost) {
					sub = "ssh"
					if m.Manual {
						sub = "ssh · added"
					}
				}
				ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"))
				if l.errText != "" && (l.state == connFailed || l.state == connLost) {
					ui.Text(l.errText).Style(s.FontSize(11), s.TextColor(s.Hex("#ef4444")), s.LineHeight(1.35))
				}
			})
			if l.current {
				ui.Icon(icon("check")).Style(s.Width(14), s.Height(14), s.TextColor(k.accent), s.Margin(2, 0, 0, 0))
			} else if m.remote() && l.state != connDisconnecting {
				label := "Hide " + m.Name
				if m.Manual {
					label = "Remove " + m.Name
				}
				ui.Show(hovered.Get, func() {
					iconButton(k, "x", label, 20, 12).OnClick(func() {
						handled = true
						a.forgetMachine(m)
						a.bump()
					})
				})
			}
			if m.remote() && l.state == connReady {
				label := "Disconnect " + m.Name
				button := ui.ButtonBase().Key("disconnect").Style(s.Width(24), s.Height(24), s.Radius(6), s.Cursor(s.CursorPointer),
					s.Hover(s.Background(k.hover)), s.Pressed(s.Background(k.pressed))).Role(ui.RoleButton).Label(label).Tooltip(label)
				over := ui.NewSignal(false)
				button.OnHover(over.Set)
				button.Children(func() {
					ui.Icon(icon("unplug")).Style(s.Width(16), s.Height(16), s.TextColor(func() s.Color {
						if over.Get() {
							return k.text
						}
						return k.iconMuted
					}))
				})
				button.OnClick(func() {
					handled = true
					a.later(func() { a.disconnectMachine(m.ID) })
				})
			}
		})
	})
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
	a.bump()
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
func (a *App) machineKeys(panel ui.Element) {
	for i, key := range launcherKeys {
		panel.OnShortcut(0, key, func() {
			machines := a.machines()
			if a.addingMachine || i >= len(machines) {
				return
			}
			id := machines[i].ID
			a.later(func() {
				if state, _ := a.hostState(id); state == connDisconnecting {
					return
				}
				a.hostOpen = false
				a.hostClosed()
				if id != a.current {
					a.switchMachine(id)
				}
			})
		})
	}
	panel.OnShortcut(0, ui.KeyN, func() {
		if a.addingMachine {
			return
		}
		a.later(func() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		})
	})
}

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

	"larik/internal/desktop/rex"
)

// hostChip shows the machine the sessions run on; a click shows more of
// it, and of the session server.
func (a *App) hostChip(k *colors) {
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
	chip := ui.Row().Style(s.Gap(9), s.Padding(3, 8, 3, 6), s.Radius(9), s.Align(s.Center), s.Cursor(s.CursorPointer), s.MaxWidth(190), s.NoShrink(true)).Role(ui.RoleButton).Label("Host " + name)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if chip.Hovered() || a.hostOpen {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		chip.Background(k.hover)
	}
	// TODO(mygo 1.0): this handler changes a.hostOpen, a.addingMachine, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	chip.OnClick(func() {
		a.hostOpen = !a.hostOpen
		a.addingMachine = false
	})
	state, _ := a.hostState(a.current)
	switching := a.switching != "" && a.switching != a.current
	chip.Children(func() {
		ui.Box().Style(s.Width(19), s.Height(19)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon(glyph)).Style(s.Width(19), s.Height(19), s.TextColor(k.textMuted))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if a.isRemote() || switching || state == connLost {
				col := k.busy
				switch {
				case switching:
					col = k.attention
				case state == connLost:
					col = s.Hex("#ef4444")
				}
				// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Border(k.panel) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Position(s.Absolute), s.Right(-2), s.Bottom(-1), s.Width(7), s.Height(7), s.Radius(4), s.Background(col), s.BorderWidth(1), s.BorderColor(k.panel))
			}
		})
		ui.Column().Style(s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text.Alpha(0.85)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(k.text.Alpha(0.85)), s.SingleLine(true), s.Ellipsis("…"))
			sub := model
			if switching {
				if m, ok := a.machineByID(a.switching); ok {
					sub = "Connecting to " + m.Name + "…"
				}
			}
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"))
		})
	})
	// TODO(mygo 1.0): ui.PopoverBase takes a signal in 1.0, not a pointer: keep a.hostOpen in a *ui.Signal and pass it
	pop := ui.PopoverBase(chip, &a.hostOpen, func(panel ui.Element) {
		// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
		panel.Margin(8, 0, 0, 0).Width(320).Padding(14).Radius(14).Background(k.panel).Border(1, k.panelBorder).
			Shadow(0, 12, 32, 0, k.shadowFocused).Gap(12)
		// The form adding a machine takes the place of the details, to
		// fit in a short window.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !a.addingMachine {
			a.hostPanel(k, name, glyph)
			ui.Divider()
		}
		a.machinePicker(k)
		if !a.addingMachine {
			a.machineKeys(panel)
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
	case remote, runtime.GOOS == "linux":
		return "server"
	}
	return "mac-studio"
}

func (a *App) hostPanel(k *colors, name, glyph string) {
	h := a.hello.Host
	ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
		// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Width(38), s.Height(38), s.Radius(10), s.Background(k.hover), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon(glyph)).Style(s.Width(24), s.Height(24), s.TextColor(k.text))
		})
		ui.Column().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"))
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				status, _ := a.hostState(a.current)
				where := thisMachine()
				if m := a.currentMachine(); m.remote() {
					where = "via ssh " + m.Target
				}
				dot, word := k.busy, "connected"
				if status == connLost {
					dot, word = s.Hex("#ef4444"), "disconnected"
				}
				// TODO(mygo 1.0): .Background(dot) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(dot))
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(where+" · "+word).Style(s.FontSize(12), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
			})
		})
	})
	ui.Divider()
	row := func(label, value string) {
		if value == "" {
			return
		}
		ui.Row().Style(s.Gap(12)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(s.FontSize(12.5), s.TextColor(k.textFaint), s.Width(78))
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(value).Style(s.FontSize(12.5), s.TextColor(k.text), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"))
		})
	}
	ui.Column().Style(s.Gap(7)).Children(func() {
		row("Model", h.Model)
		row("Chip", h.Chip)
		if h.Memory > 0 {
			row("Memory", fmt.Sprintf("%d GB", h.Memory>>30))
		}
		row("System", h.OS)
		row("User", h.User)
	})
	ui.Divider()
	sessions, running := 0, 0
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			sessions++
			if !p.info.Idle && p.info.Program != "" {
				running++
			}
		}
	}
	ui.Column().Style(s.Gap(7)).Children(func() {
		row("Server", fmt.Sprintf("pid %d · up %s", a.hello.PID, roundDur(time.Since(a.hello.Started))))
		row("Sessions", fmt.Sprintf("%d open, %d running a program", sessions, running))
	})
	note := "Closing Desktop leaves its terminal sessions running. After a computer restart, panes reopen with fresh shells and interrupted Larik conversations resume."
	if a.isRemote() {
		note = "Switching machines or closing Desktop leaves these terminal sessions running on " + a.currentMachine().Name + ". Files and Database panes are only available on " + thisMachine() + "."
	}
	// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(note).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.LineHeight(1.35))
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
func (a *App) machinePicker(k *colors) {
	// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text("Machines").Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(k.textFaint))
	ui.Column().Style(s.Gap(2), s.Margin(-6, -6, 0, -6)).Children(func() {
		for _, m := range a.machines() {
			// TODO(mygo 1.0): machineRow no longer takes a context: give the key to the element it makes with .Key
			a.machineRow(k, m)
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !a.addingMachine {
		add := ui.Row().Style(s.Gap(8), s.Padding(5, 6), s.Margin(-6, -6, 0, -6), s.Radius(8), s.Align(s.Center), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label("Add machine")
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if add.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			add.Background(k.hover)
		}
		// TODO(mygo 1.0): this handler changes a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		add.OnClick(func() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		})
		add.Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("plus")).Style(s.Width(14), s.Height(14), s.TextColor(k.textMuted))
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Add machine…").Style(s.FontSize(12.5), s.TextColor(k.textMuted))
		})
		// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Hosts of ~/.ssh/config are listed. Machines are reached with your ssh keys or agent, and need larik installed. 1\u2060–\u20609 switch · N adds · Esc closes").
			Style(s.FontSize(11), s.TextColor(k.textFaint), s.LineHeight(1.35))
		return
	}
	// Escape in the form goes back to the list, rather than closing it all.
	cancel := func() { a.addingMachine, a.hostFocus = false, true }
	ui.Column().Style(s.Gap(7)).Children(func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.addTarget in a *ui.Signal and pass it
		ui.TextInput(&a.addTarget).Placeholder("ssh destination: host or user@host").
			OnSubmit(a.addMachine).Key("add-machine-target").
			Label("SSH destination").Style(s.Width(s.Fill)).AutoFocus().OnShortcut(0, ui.KeyEscape, cancel)
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.addName in a *ui.Signal and pass it
		ui.TextInput(&a.addName).Placeholder("Name (optional)").OnSubmit(a.addMachine).Key("add-machine-name").Label("Name").Style(s.Width(s.Fill)).OnShortcut(0, ui.KeyEscape, cancel)
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.addLarik in a *ui.Signal and pass it
		ui.TextInput(&a.addLarik).Placeholder("larik path there (optional)").OnSubmit(a.addMachine).Key("add-machine-larik").Label("larik path").Style(s.Width(s.Fill)).OnShortcut(0, ui.KeyEscape, cancel)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.addErr != "" {
			ui.Text(a.addErr).Style(s.FontSize(11.5), s.TextColor(s.Hex("#ef4444")))
		}
		ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
			ui.Button("Cancel").Key("add-machine-cancel").OnClick(func() {
				cancel()
			})
			ui.Button("Add and Connect").Key("add-machine-ok").OnClick(func() {
				a.addMachine()
			})
		})
	})
}

func (a *App) machineRow(k *colors, m machine) {
	state, errText := a.hostState(m.ID)
	if a.switching == m.ID {
		state = connConnecting
	}
	current := m.ID == a.current
	row := ui.Row().Style(s.Gap(9), s.Padding(5, 6), s.Radius(8), s.Align(s.Start), s.Cursor(s.CursorPointer)).
		Role(ui.RoleButton).Label("Switch to " + m.Name).Focusable()
	if a.hostFocus && m.ID == a.currentMachine().ID {
		a.hostFocus = false
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		row.Focus()
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if current {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(k.panelSel)
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(k.hover)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := row.Hovered()
	glyph := "server"
	if !m.remote() {
		glyph = hostGlyph(a.hosts[localMachine].helloHost(), false)
	} else if h := a.hosts[m.ID]; h != nil && h.state == connReady {
		glyph = hostGlyph(h.hello.Host, true)
	}
	handled := false
	row.Children(func() {
		// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon(glyph)).Style(s.Width(17), s.Height(17), s.TextColor(k.textMuted), s.Margin(1, 0, 0, 0))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(m.Name).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(k.text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
				dot := s.Transparent
				switch state {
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
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(k.textFaint), s.SingleLine(true), s.Ellipsis("…"))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if errText != "" && (state == connFailed || state == connLost) {
				ui.Text(errText).Style(s.FontSize(11), s.TextColor(s.Hex("#ef4444")), s.LineHeight(1.35))
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if current {
			// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("check")).Style(s.Width(14), s.Height(14), s.TextColor(k.accent), s.Margin(2, 0, 0, 0))
		} else if m.remote() && hovered && state != connDisconnecting {
			label := "Hide " + m.Name
			if m.Manual {
				label = "Remove " + m.Name
			}
			// TODO(mygo 1.0): this handler changes handled, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			iconButton(k, "x", label, 20, 12).OnClick(func() {
				a.forgetMachine(m)
				handled = true
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.remote() && state == connReady {
			label := "Disconnect " + m.Name
			button := ui.ButtonBase().Key("disconnect").Style(s.Width(24), s.Height(24), s.Radius(6), s.Cursor(s.CursorPointer)).Role(ui.RoleButton).Label(label).Tooltip(label)
			color := k.iconMuted
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if button.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				button.Background(k.hover)
				color = k.text
			}
			// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
			if button.Pressed() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				button.Background(k.pressed)
			}
			button.Children(func() {
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon("unplug")).Style(s.Width(16), s.Height(16), s.TextColor(color))
			})
			button.OnClick(func() {
				handled = true
				a.later(func() { a.disconnectMachine(m.ID) })
			})
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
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
func (a *App) machineKeys(panel ui.Element) {
	for i, m := range a.machines() {
		if i >= len(launcherKeys) {
			break
		}
		// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
		if panel.Shortcut(0, launcherKeys[i]) {
			id := m.ID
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
		}
	}
	if panel.Shortcut(0, ui.KeyN) {
		a.later(func() {
			a.addingMachine, a.addName, a.addTarget, a.addLarik, a.addErr = true, "", "", "", ""
		})
	}
}

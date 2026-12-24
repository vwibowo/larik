package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *App) emptyPaneView(k *colors, t *Tab, p *Pane) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Justify(style.Center)).Children(func() {
		ui.ScrollView().Style(style.Width(style.Fill), style.MaxHeight(style.Percent(100)), style.MinHeight(0)).Children(func() {
			// The scroll area takes its content height in a tall pane and
			// shrinks to the available height in a short split.
			ui.Column().Style(style.MinHeight(490), style.MinWidth(0), style.Padding(24, 18, 18, 18), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Column().Style(style.Width(380), style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Gap(15)).Children(func() {
					// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("New Pane").Style(style.FontSize(17), style.FontWeight(700), style.TextColor(k.text), style.TextAlign(style.Center), style.Width(style.Fill))
					ui.Row().Style(style.Gap(5), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0)).Children(func() {
						// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("in").Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(shortDir(p.startDir)).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if a.isRemote() {
							// The folder picker shows this machine's disk.
							// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("on "+a.currentMachine().Name).Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.NoShrink(true))
							return
						}
						change := ui.ButtonBase().Style(style.Padding(0, 3), style.Cursor(style.CursorPointer), style.NoShrink(true)).Role(ui.RoleButton).
							Label("Change folder").Tooltip("Change folder (O)")
						change.Children(func() {
							ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
								// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("Change…").Style(style.FontSize(11.5), style.TextColor(k.accent))
								// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text("O").Style(style.FontSize(10.5), style.TextColor(k.textFaint))
							})
						})
						change.OnClick(func() {
							a.chooseEmptyDir(p)
						})
					})
					ui.Column().Style(style.Gap(4)).Children(func() {
						for i, choice := range panePlugins.All() {
							if !a.paneOffered(choice.Kind) {
								continue
							}
							kind := choice.Kind
							// TODO(mygo 1.0): paneChoice no longer takes a context: give the key to the element it makes with .Key
							a.paneChoice(k, t, p, choice.Name, choice.Detail, kindTile(choice.Kind), choice.Shortcut, choice.Default,
								func() { a.startRegisteredPane(p, kind) })
						}
					})
					launchers, root, launchErr := launchersFor(p.startDir)
					if len(launchers) > 0 || launchErr != nil {
						a.launcherChoices(k, t, p, launchers, root, launchErr)
					}
					var hints []string
					for _, plugin := range panePlugins.All() {
						if !a.paneOffered(plugin.Kind) {
							continue
						}
						label := plugin.Shortcut + " for " + plugin.Name
						if plugin.Default {
							label = "Enter or " + label
						}
						hints = append(hints, label)
					}
					if n := min(len(launchers), 9); n > 0 {
						hints = append(hints, fmt.Sprintf("1–%d for launchers", n))
						if n == 1 {
							hints[len(hints)-1] = "1 for the launcher"
						}
					}
					if !a.isRemote() {
						hints = append(hints, "O to change folder")
					}
					hint := strings.Join(hints, " · ")
					// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(hint).Style(style.FontSize(11), style.TextColor(k.textFaint), style.TextAlign(style.Center), style.Width(style.Fill), style.Margin(6, 0, 0, 0))
				})
			})
		})
	})
}

// launcherChoices lists the user's launchers under the built-in choices:
// the global ones, then the project's under its folder's name.
func (a *App) launcherChoices(k *colors, t *Tab, p *Pane, launchers []paneLauncher, root string, err error) {
	ui.Column().Key("launchers").Style(style.Gap(4)).Children(func() {
		heading := func(s string) {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.textFaint), style.Padding(8, 10, 2, 10))
		}
		heading("Launchers")
		project := false
		for i, l := range launchers {
			if l.project && !project {
				project = true
				heading(filepath.Base(root))
			}
			l := l
			// TODO(mygo 1.0): paneChoice no longer takes a context: give the key to the element it makes with .Key
			a.paneChoice(k, t, p, l.Name, l.detail(), l.tile(), launcherKey(i), false,
				func() { a.openLauncher(p, l) })
		}
		if err != nil {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(err.Error()).Style(style.FontSize(11), style.TextColor(k.textFaint), style.MaxLines(2), style.Ellipsis("…"), style.Padding(2, 10))
		}
	})
}

// paneChoice is a row of the empty pane: a built-in pane or a launcher,
// which open opens.
func (a *App) paneChoice(k *colors, t *Tab, p *Pane, name, detail string, tile program, shortcut string, isDefault bool, open func()) {
	available := true
	label := name + " coming soon"
	if available {
		label = "Open " + name
	}
	row := ui.ButtonBase().Style(style.Height(52), style.Width(style.Fill), style.MinWidth(0), style.Padding(6, 10), style.Gap(11), style.Radius(9), style.Align(style.Center)).Role(ui.RoleButton).
		Label(label).Disabled(!available)
	if available {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		row.Cursor(style.CursorPointer)
		if isDefault && a.focusReq == p && a.tab() == t {
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			row.Focus()
			a.focusReq = nil
		}
		if row.Focused() && t.Focus != p {
			t.setFocus(p)
			a.changed()
		}
	}
	row.Children(func() {
		// The same tile the pane will show in its tab and the sidebar.
		ui.Box().Style(style.Width(tileW+2), style.Height(tileH+4), style.NoShrink(true)).Draw(func(painter *ui.Painter, r ui.Rect) {
			drawTile(painter, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, tile, true)
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(name).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"))
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(k.textFaint), style.MaxLines(2), style.Ellipsis("…"))
		})
		if available {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(shortcut).Style(style.FontSize(11), style.TextColor(k.textFaint), style.NoShrink(true))
		} else {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Soon").Style(style.FontSize(10.5), style.TextColor(k.textFaint), style.Padding(3, 6), style.Radius(5), style.Background(k.hover), style.NoShrink(true))
		}
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if available && row.Clicked() {
		t.setFocus(p)
		a.later(open)
	}
}

// chooseFolder asks for a folder of this machine without blocking the UI
// frame, and hands it to then on the main thread while the window is the
// same one. A remote machine's window has no picker: it shows this disk.
func (a *App) chooseFolder(title, start string, then func(dir string)) {
	if a.isRemote() {
		return
	}
	askFolder(a, title, start, then)
}

// askFolder shows the native folder picker; tests replace it.
var askFolder = func(a *App, title, start string, then func(dir string)) {
	win := a.win
	if win == nil {
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: title, DefaultPath: start, Directory: true})
		win.Update(func() {
			if a.win != win {
				return
			}
			if err != nil {
				a.err = err.Error()
			} else if len(paths) > 0 {
				then(paths[0])
			}
		})
	}()
}

// chooseEmptyDir changes the folder an empty pane opens in.
func (a *App) chooseEmptyDir(p *Pane) {
	if p == nil || p.closed || !p.empty {
		return
	}
	a.chooseFolder("Choose a folder for the new pane", p.startDir, func(dir string) { a.setEmptyDir(p, dir) })
}

// openFolder changes the focused empty pane's folder, or opens a new tab
// in the folder chosen.
func (a *App) openFolder() {
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.empty {
		a.chooseEmptyDir(t.Focus)
		return
	}
	a.chooseFolder("Open a folder in a new tab", a.currentDir(), func(dir string) {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			a.newTab(dir)
			a.changed()
		}
	})
}

func (a *App) setEmptyDir(p *Pane, dir string) {
	if p == nil || p.closed || !p.empty {
		return
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return
	}
	p.startDir, p.info.Dir = dir, dir
	a.changed()
}

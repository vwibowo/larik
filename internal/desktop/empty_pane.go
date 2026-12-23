package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *App) emptyPaneView(c *ui.Context, k *colors, t *Tab, p *Pane) {
	ui.Column(c).Fill().MinWidth(0).MinHeight(0).Justify(ui.Center).Children(func() {
		ui.Scroll(c).FillWidth().MaxHeightPercent(100).MinHeight(0).Children(func() {
			// The scroll area takes its content height in a tall pane and
			// shrinks to the available height in a short split.
			ui.Column(c).MinHeight(490).MinWidth(0).
				Padding(24, 18, 18, 18).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Column(c).Width(380).MaxWidthPercent(100).MinWidth(0).Gap(15).Children(func() {
					ui.Text(c, "New Pane").FontSize(17).FontWeight(700).TextColor(k.text).
						TextAlign(ui.Center).FillWidth()
					ui.Row(c).Gap(5).AlignItems(ui.Center).Justify(ui.Center).MinWidth(0).Children(func() {
						ui.Text(c, "in").FontSize(11.5).TextColor(k.textFaint).Shrink(0)
						ui.Text(c, shortDir(p.startDir)).FontSize(11.5).TextColor(k.textMuted).
							SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						if a.isRemote() {
							// The folder picker shows this machine's disk.
							ui.Text(c, "on "+a.currentMachine().Name).FontSize(11.5).TextColor(k.textFaint).Shrink(0)
							return
						}
						change := ui.ButtonBase(c).Padding(0, 3).Role(ui.RoleButton).
							Label("Change folder").Tooltip("Change folder (O)").Cursor(ui.CursorPointer).Shrink(0)
						change.Children(func() {
							ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
								ui.Text(c, "Change…").FontSize(11.5).TextColor(k.accent)
								ui.Text(c, "O").FontSize(10.5).TextColor(k.textFaint)
							})
						})
						if change.Clicked() {
							a.chooseEmptyDir(p)
						}
					})
					ui.Column(c).Gap(4).Children(func() {
						for i, choice := range panePlugins.All() {
							if !a.paneOffered(choice.Kind) {
								continue
							}
							kind := choice.Kind
							a.paneChoice(c.Key(i), k, t, p, choice.Name, choice.Detail, kindTile(choice.Kind), choice.Shortcut, choice.Default,
								func() { a.startRegisteredPane(p, kind) })
						}
					})
					launchers, root, launchErr := launchersFor(p.startDir)
					if len(launchers) > 0 || launchErr != nil {
						a.launcherChoices(c, k, t, p, launchers, root, launchErr)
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
					ui.Text(c, hint).FontSize(11).TextColor(k.textFaint).
						TextAlign(ui.Center).FillWidth().Margin(6, 0, 0, 0)
				})
			})
		})
	})
}

// launcherChoices lists the user's launchers under the built-in choices:
// the global ones, then the project's under its folder's name.
func (a *App) launcherChoices(c *ui.Context, k *colors, t *Tab, p *Pane, launchers []paneLauncher, root string, err error) {
	ui.Column(c.Key("launchers")).Gap(4).Children(func() {
		heading := func(s string) {
			ui.Text(c, s).FontSize(11).FontWeight(600).TextColor(k.textFaint).Padding(8, 10, 2, 10)
		}
		heading("Launchers")
		project := false
		for i, l := range launchers {
			if l.project && !project {
				project = true
				heading(filepath.Base(root))
			}
			l := l
			a.paneChoice(c.Key(fmt.Sprintf("launcher-%d", i)), k, t, p, l.Name, l.detail(), l.tile(), launcherKey(i), false,
				func() { a.openLauncher(p, l) })
		}
		if err != nil {
			ui.Text(c, err.Error()).FontSize(11).TextColor(k.textFaint).MaxLines(2).Ellipsis("…").Padding(2, 10)
		}
	})
}

// paneChoice is a row of the empty pane: a built-in pane or a launcher,
// which open opens.
func (a *App) paneChoice(c *ui.Context, k *colors, t *Tab, p *Pane, name, detail string, tile program, shortcut string, isDefault bool, open func()) {
	available := true
	label := name + " coming soon"
	if available {
		label = "Open " + name
	}
	row := ui.ButtonBase(c).Height(52).FillWidth().MinWidth(0).Padding(6, 10).
		Gap(11).Radius(9).AlignItems(ui.Center).Role(ui.RoleButton).
		Label(label).Disabled(!available)
	if available {
		row.Cursor(ui.CursorPointer)
		if isDefault && a.focusReq == p && a.tab() == t {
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
		ui.Box(c).Size(tileW+2, tileH+4).Shrink(0).Draw(func(painter *ui.Painter, r ui.Rect) {
			drawTile(painter, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, tile, true)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, name).FontSize(12.5).FontWeight(650).TextColor(k.text).
				SingleLine().Ellipsis("…")
			ui.Text(c, detail).FontSize(11).TextColor(k.textFaint).
				MaxLines(2).Ellipsis("…")
		})
		if available {
			ui.Text(c, shortcut).FontSize(11).TextColor(k.textFaint).Shrink(0)
		} else {
			ui.Text(c, "Soon").FontSize(10.5).TextColor(k.textFaint).
				Padding(3, 6).Radius(5).Background(k.hover).Shrink(0)
		}
	})
	if available && row.Clicked() {
		t.setFocus(p)
		a.later(c, open)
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

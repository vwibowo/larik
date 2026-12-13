package desktop

import (
	"os"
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
						change := ui.ButtonBase(c).Padding(0, 3).Role(ui.RoleButton).
							Label("Change folder").Cursor(ui.CursorPointer).Shrink(0)
						change.Children(func() {
							ui.Text(c, "Change…").FontSize(11.5).TextColor(ui.Hex("#0a84ff"))
						})
						if change.Clicked() {
							a.chooseEmptyDir(p)
						}
					})
					ui.Column(c).Gap(4).Children(func() {
						for i, choice := range panePlugins.All() {
							if choice.Kind == "browser" && !prefs.browserOn() {
								continue
							}
							a.paneChoice(c, k, t, p, i, choice.Kind, choice.Name, choice.Detail, choice.Glyph, choice.Shortcut, choice.Default)
						}
					})
					var hints []string
					for _, plugin := range panePlugins.All() {
						if plugin.Kind == "browser" && !prefs.browserOn() {
							continue
						}
						label := plugin.Shortcut + " for " + plugin.Name
						if plugin.Default {
							label = "Enter or " + label
						}
						hints = append(hints, label)
					}
					hint := strings.Join(hints, " · ")
					ui.Text(c, hint).FontSize(11).TextColor(k.textFaint).
						TextAlign(ui.Center).FillWidth().Margin(6, 0, 0, 0)
				})
			})
		})
	})
}

func (a *App) paneChoice(c *ui.Context, k *colors, t *Tab, p *Pane, i int, kind, name, detail, glyph, shortcut string, isDefault bool) {
	available := true
	label := name + " coming soon"
	if available {
		label = "Open " + name
	}
	row := ui.ButtonBase(c.Key(i)).Height(52).FillWidth().MinWidth(0).Padding(6, 10).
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
		ui.Icon(c, icon(glyph)).Size(17, 17).TextColor(ui.Hex("#0a84ff")).Shrink(0)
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
		a.later(c, func() { a.startRegisteredPane(p, kind) })
	}
}

// chooseEmptyDir opens a native picker without blocking the UI frame.
func (a *App) chooseEmptyDir(p *Pane) {
	win := a.win
	if win == nil || p.closed || !p.empty {
		return
	}
	initialDir := p.startDir
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: "Choose a folder for the new pane",
			DefaultPath: initialDir, Directory: true,
		})
		win.Update(func() {
			if a.win != win || p.closed || !p.empty {
				return
			}
			if err != nil {
				a.err = err.Error()
			} else if len(paths) > 0 {
				a.setEmptyDir(p, paths[0])
			}
		})
	}()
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

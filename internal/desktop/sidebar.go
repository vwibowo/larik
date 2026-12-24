package desktop

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	defaultSidebarWidth float32 = 220
	sidebarMinWidth     float32 = 180
	sidebarMaxWidth     float32 = 320
	sidebarContentRoom  float32 = 520
	sidebarMinRoom      float32 = 800
)

type sidebarTarget struct {
	tab  *Tab
	pane *Pane
	// jump is what a row of Needs you or the machines does.
	jump func()
}

// sidebarSection is whether the section called name is open.
func (a *App) sidebarSection(name string) *bool {
	if a.sidebarSections == nil {
		a.sidebarSections = make(map[string]*bool)
	}
	if open := a.sidebarSections[name]; open != nil {
		return open
	}
	open := true
	a.sidebarSections[name] = &open
	return &open
}

func sidebarWidthLimit(windowWidth float32) float32 {
	if windowWidth <= 0 {
		return sidebarMaxWidth
	}
	return max(sidebarMinWidth, min(sidebarMaxWidth, windowWidth-sidebarContentRoom))
}

func (a *App) sidebarVisible(windowWidth float32) bool {
	return !prefs.SidebarHidden && (windowWidth == 0 || windowWidth >= sidebarMinRoom)
}

func (a *App) sidebarExpanded(t *Tab) *bool {
	if a.sidebarOpen == nil {
		a.sidebarOpen = make(map[int]*bool)
	}
	if open := a.sidebarOpen[t.ID]; open != nil {
		return open
	}
	open := true
	a.sidebarOpen[t.ID] = &open
	return &open
}

// sidebarView is a card like the panes', left of them under the title bar.
// Its list is transparent, over the card's face.
func (a *App) sidebarView(k *colors) {
	c := ui.Current()
	side := ui.Column().Key("desktop-sidebar").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	styleCard(k, side, k.cardBorder)
	side.Children(func() {
		var search ui.Element
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 10, 10, 10)).Children(func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.sidebarSearch in a *ui.Signal and pass it
			search = ui.SearchField(&a.sidebarSearch).
				Placeholder("Search tabs and panes").Key("sidebar-search").
				Style(s.Width(s.Fill), s.Height(30), s.Background(s.Transparent)).Label("Search tabs and panes").
				OnShortcut(0, ui.KeyEscape, func() {
					// Escape clears the search, and then gives the focus
					// back to the pane.
					if a.sidebarSearch != "" {
						a.sidebarSearch = ""
					} else if t := a.tab(); t != nil && t.Focus != nil {
						a.focusReq = t.Focus
					}
				})
			if a.searchFocus {
				a.searchFocus = false
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				search.Focus()
			}
		})
		now := c.Now()
		feed := a.sidebarFeed(now)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(feed.needs) > 0 || a.sidebarNeedsOnly {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 10, 8, 10)).Children(func() { a.needsOnlyChip(k, len(feed.needs)) })
		}
		query := strings.ToLower(strings.TrimSpace(a.sidebarSearch))
		selected := ""
		if t := a.tab(); t != nil && t.Focus != nil {
			selected = fmt.Sprintf("pane:%d", t.Focus.ID)
		}
		targets := make(map[string]sidebarTarget)
		visibleTabs := 0
		// TODO(mygo 1.0): ui.Sidebar takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
		list := ui.Sidebar(&selected, func() {
			a.feedSections(k, feed, query, now, targets)
			if a.sidebarNeedsOnly {
				return
			}
			a.workspacesSection(k, query, targets)
			machineName := a.currentMachine().Name
			if n := a.attentionCount(); n > 0 {
				machineName = fmt.Sprintf("%s · %d need you", machineName, n)
			}
			ui.SidebarSection(machineName, a.sidebarSection("machine:"+a.current), func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, tab := range slices.Clone(a.tabs) {
					if tab == nil || tab.Root == nil {
						continue
					}
					t := tab
					name, detail := t.label()
					name = strings.TrimSpace(name)
					if name == "" {
						name = fmt.Sprintf("Tab %d", i+1)
					}
					tabMatches := sidebarMatches(name, detail, query)
					var shownPanes []*Pane
					for _, pane := range t.panes() {
						paneName, paneDetail := pane.label()
						if tabMatches || sidebarMatches(paneName, paneDetail, query) {
							shownPanes = append(shownPanes, pane)
						}
					}
					if query != "" && !tabMatches && len(shownPanes) == 0 {
						continue
					}
					visibleTabs++
					id := fmt.Sprintf("tab:%d", t.ID)
					targets[id] = sidebarTarget{tab: t}
					open := a.sidebarExpanded(t)
					active := a.tab() == t
					row := ui.SidebarItem(id, nil, name).Style(s.Height(32), s.MinWidth(0), s.Overflow(s.ClipX), s.PaddingStart(70)).Level(2).
						Tooltip(strings.TrimSpace(name + "  " + detail))
					if active {
						// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						row.TextColor(k.text).FontWeight(600)
					} else {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						row.TextColor(k.textMuted)
					}
					row.Children(func() {
						label := "Expand " + name
						if *open {
							label = "Collapse " + name
						}
						arrow := ui.ButtonBase().Key("disclose-"+id).Style(s.Position(s.Absolute), s.InsetStart(4), s.Top(3), s.Width(22), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.Radius(5)).Label(label).Tooltip(label)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						if arrow.Hovered() {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							arrow.Background(k.hover)
						}
						arrow.Children(func() {
							rotation := float32(0)
							if !*open {
								rotation = -90
							}
							// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							// TODO(mygo 1.0): transforms are attributes in 1.0 (s.X, s.Y, s.Scale, s.Rotate…, or s.Pose(s.Transform{…})), animated with ui.Animate(…); ui.Transforms([]s.Transform{…}) composes them in the order given, as the calls did
							ui.Icon(icon("chevron-down")).Style(s.Width(12), s.Height(12), s.TextColor(k.iconMuted)).Rotate(rotation)
						})
						// TODO(mygo 1.0): this handler changes *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						arrow.OnClick(func() {
							*open = !*open
						})
						a.tiles(k, t).Style(s.Position(s.Absolute), s.InsetStart(28), s.Top(6))
						if n := a.tabAttention(t); n > 0 {
							attentionMark(k, n, 10)
						}
					})
					row.ContextMenu(func(m *ui.Menu) { a.tabMenu(m, t) })
					if !*open && query == "" {
						continue
					}
					for _, pane := range shownPanes {
						p := pane
						paneName, paneDetail := p.label()
						paneName = strings.TrimSpace(paneName)
						if paneName == "" {
							paneName = "Pane"
						}
						paneID := fmt.Sprintf("pane:%d", p.ID)
						targets[paneID] = sidebarTarget{tab: t, pane: p}
						picked := active && t.Focus == p
						item := ui.SidebarItem(paneID, nil, paneName).Style(s.Height(30), s.MinWidth(0), s.Overflow(s.ClipX), s.PaddingStart(68)).Level(3).
							Tooltip(strings.TrimSpace(paneName + "  " + paneDetail))
						if picked {
							if a.focusedWin {
								// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
								// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
								item.Background(s.Palette.Accent).TextColor(s.Palette.AccentText)
							} else {
								// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
								// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
								item.Background(k.pressed).TextColor(k.text)
							}
						} else {
							// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
							item.TextColor(k.text)
						}
						item.Children(func() {
							if a.needsYou(p) {
								attentionMark(k, 1, 10)
							}
							ui.Box().Style(s.Position(s.Absolute), s.InsetStart(35), s.Top(5), s.Width(tileW+2), s.Height(tileH+4)).Draw(func(painter *ui.Painter, r ui.Rect) {
								drawTile(painter, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, paneProgram(p), true)
							})
						})
					}
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if query != "" && visibleTabs == 0 {
					// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("No matching tabs or panes").Style(s.FontSize(12), s.TextColor(k.textMuted), s.Padding(10, 8))
				}
			})
			for _, m := range feed.machines {
				a.machineSection(k, m, query, now, targets)
			}
		}).Key("desktop-sidebar-list").
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(0, 10, 10, 10), s.Background(s.Transparent)).Label("Tabs and panes")
		a.sidebarFocused = search.Focused() || list.FocusWithin()
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if list.Changed() {
			if target, ok := targets[selected]; ok && target.jump != nil {
				target.jump()
			} else if ok {
				if index := slices.Index(a.tabs, target.tab); index >= 0 {
					a.selectTab(index)
					if target.pane != nil {
						target.tab.setFocus(target.pane)
						a.focusReq = target.pane
						a.changed()
					}
				}
			}
		}
	})
}

func sidebarMatches(name, detail, query string) bool {
	return query == "" || strings.Contains(strings.ToLower(name+" "+detail), query)
}

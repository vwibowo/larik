package desktop

import (
	"fmt"
	"slices"
	"strings"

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
func (a *App) sidebarView(c *ui.Context, k *colors) {
	side := ui.Column(c.Key("desktop-sidebar")).Fill().MinWidth(0).MinHeight(0)
	styleCard(c, k, side, k.cardBorder)
	side.Children(func() {
		var search ui.Element
		ui.Row(c).FillWidth().Padding(10, 10, 10, 10).Children(func() {
			search = ui.SearchField(c.Key("sidebar-search"), &a.sidebarSearch).
				FillWidth().Height(30).Label("Search tabs and panes").Placeholder("Search tabs and panes").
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
				search.Focus()
			}
		})
		query := strings.ToLower(strings.TrimSpace(a.sidebarSearch))
		selected := ""
		if t := a.tab(); t != nil && t.Focus != nil {
			selected = fmt.Sprintf("pane:%d", t.Focus.ID)
		}
		targets := make(map[string]sidebarTarget)
		visibleTabs := 0
		list := ui.Sidebar(c.Key("desktop-sidebar-list"), &selected, func() {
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
				row := ui.SidebarItem(c, id, nil, name).Height(32).MinWidth(0).ClipX().PaddingStart(70).Level(2).
					Tooltip(strings.TrimSpace(name + "  " + detail))
				if active {
					row.TextColor(k.text).FontWeight(600)
				} else {
					row.TextColor(k.textMuted)
				}
				row.Children(func() {
					label := "Expand " + name
					if *open {
						label = "Collapse " + name
					}
					arrow := ui.ButtonBase(c.Key("disclose-"+id)).Absolute().Start(4).Top(3).Size(22, 26).
						Center().Radius(5).Label(label).Tooltip(label)
					if arrow.Hovered() {
						arrow.Background(k.hover)
					}
					arrow.Children(func() {
						rotation := float32(0)
						if !*open {
							rotation = -90
						}
						ui.Icon(c, icon("chevron-down")).Size(12, 12).Rotate(rotation).TextColor(k.iconMuted)
					})
					if arrow.Clicked() {
						*open = !*open
					}
					a.tiles(c, k, t).Absolute().Start(28).Top(6)
					if n := a.tabAttention(t); n > 0 {
						attentionMark(c, k, n, 10)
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
					item := ui.SidebarItem(c, paneID, nil, paneName).Height(30).MinWidth(0).ClipX().PaddingStart(68).Level(3).
						Tooltip(strings.TrimSpace(paneName + "  " + paneDetail))
					if picked {
						if a.focusedWin {
							item.Background(c.Theme().Accent).TextColor(c.Theme().AccentText)
						} else {
							item.Background(k.pressed).TextColor(k.text)
						}
					} else {
						item.TextColor(k.text)
					}
					item.Children(func() {
						if a.needsYou(p) {
							attentionMark(c, k, 1, 10)
						}
						ui.Box(c).Absolute().Start(35).Top(5).Size(tileW+2, tileH+4).Draw(func(painter *ui.Painter, r ui.Rect) {
							drawTile(painter, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, paneProgram(p), true)
						})
					})
				}
			}
			if query != "" && visibleTabs == 0 {
				ui.Text(c, "No matching tabs or panes").FontSize(12).TextColor(k.textMuted).Padding(10, 8)
			}
		}).Grow(1).MinHeight(0).FillWidth().Padding(0, 10, 10, 10).Background(ui.Transparent).Label("Tabs and panes")
		a.sidebarFocused = search.Focused() || list.FocusWithin()
		if list.Changed() {
			if target, ok := targets[selected]; ok {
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

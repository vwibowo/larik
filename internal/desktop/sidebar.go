package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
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
// Its list is transparent, over the card's face. The list is made anew as
// what it shows changes, which sidebarKey sums up.
func (a *App) sidebarView(k *colors) {
	c := ui.Current()
	rev := a.revision()
	side := ui.Column().Key("desktop-sidebar").Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	styleCard(k, side, func() s.Color { return k.cardBorder })
	selectedNow := func() string {
		if t := a.tab(); t != nil && t.Focus != nil {
			return fmt.Sprintf("pane:%d", t.Focus.ID)
		}
		return ""
	}
	selected := ui.NewSignal(selectedNow())
	ui.Watch(pane.Live(rev, selectedNow), func(id, _ string) { selected.Set(id) })
	// The feed the key was made of, which the list then shows.
	var feed sidebarFeed
	var now time.Time
	key := pane.Live(rev, func() string {
		now = c.Now()
		feed = a.sidebarFeed(now)
		return a.sidebarKey(feed, now)
	})
	targets := map[string]sidebarTarget{}
	side.Children(func() {
		var search *ui.TextInputElement
		ui.Row().Style(s.Width(s.Fill), s.Padding(10, 10, 10, 10)).Children(func() {
			search = ui.SearchField(pane.Ptr(rev, &a.sidebarSearch))
			search.Placeholder("Search tabs and panes").
				OnShortcut(0, ui.KeyEscape, func() {
					// Escape clears the search, and then gives the focus
					// back to the pane.
					if a.sidebarSearch != "" {
						a.sidebarSearch = ""
					} else if t := a.tab(); t != nil && t.Focus != nil {
						a.focusReq = t.Focus
					}
					a.bump()
				})
			search.Key("sidebar-search").Style(s.Width(s.Fill), s.Height(30), s.Background(s.Transparent)).Label("Search tabs and panes")
			ui.Watch(pane.Live(rev, func() bool { return a.searchFocus }), func(want, _ bool) {
				if want {
					a.searchFocus = false
					search.Focus()
				}
			})
		})
		ui.Show(pane.Bool(rev, func() bool { return len(feed.needs) > 0 || a.sidebarNeedsOnly }), func() {
			ui.Row().Style(s.Width(s.Fill), s.Padding(0, 10, 8, 10)).Children(func() { a.needsOnlyChip(k) })
		})
		list := ui.Sidebar(selected, func() {
			ui.DynamicOn(key, func(string) {
				clear(targets)
				a.sidebarList(k, feed, now, targets)
			})
		}).Key("desktop-sidebar-list").
			Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Padding(0, 10, 10, 10), s.Background(s.Transparent)).Label("Tabs and panes")
		ui.Watch(func() bool { return search.Focused() || list.FocusWithin() }, func(on, _ bool) {
			a.sidebarFocused = on
		})
		list.OnChange(func() {
			if target, ok := targets[selected.Peek()]; ok && target.jump != nil {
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
			// What the list marks is the focused pane, whichever row was
			// chosen.
			c.Post(func() { selected.Set(selectedNow()) })
			a.bump()
		})
	})
}

// sidebarQuery is the search, as rows are matched with it.
func (a *App) sidebarQuery() string { return strings.ToLower(strings.TrimSpace(a.sidebarSearch)) }

// sidebarKey sums up what the sidebar's list shows: when it changes, the
// list is made anew.
func (a *App) sidebarKey(feed sidebarFeed, now time.Time) string {
	var b strings.Builder
	row := func(r sidebarRow) {
		fmt.Fprintf(&b, "%s|%s|%s|%v|%v|%s|%s|%s;", r.id, r.title, r.detail, r.state, r.unread, activityAge(now, r.at), r.where, r.program)
	}
	fmt.Fprintf(&b, "q=%s|only=%v|win=%v|cur=%s|", a.sidebarQuery(), a.sidebarNeedsOnly, a.focusedWin, a.current)
	for name, open := range a.sidebarSections {
		fmt.Fprintf(&b, "%s=%v,", name, *open)
	}
	b.WriteString("\nneeds:")
	for _, r := range feed.needs {
		row(r)
	}
	for _, m := range feed.machines {
		fmt.Fprintf(&b, "\nm:%s|%s|%v|%s|%d|%d:", m.id, m.name, m.state, m.err, m.needs, m.working)
		for _, r := range m.rows {
			row(r)
		}
	}
	b.WriteString("\ntabs:")
	fmt.Fprintf(&b, "%s|%d|", a.currentMachine().Name, a.attentionCount())
	active := a.tab()
	for _, t := range a.tabs {
		if t == nil || t.Root == nil {
			continue
		}
		name, detail := t.label()
		fmt.Fprintf(&b, "\nt%d|%s|%s|%v|%v|%d|%v:", t.ID, name, detail, *a.sidebarExpanded(t), active == t, a.tabAttention(t), t.Focus != nil && active == t && t.Focus.ID >= 0)
		for _, p := range t.panes() {
			name, detail := p.label()
			fmt.Fprintf(&b, "p%d|%s|%s|%v|%v|%v;", p.ID, name, detail, a.needsYou(p), paneProgram(p), t.Focus == p)
		}
	}
	if a.team != nil && !a.isRemote() {
		fmt.Fprintf(&b, "\nws:%d|%d|", a.teamNeedsYou(), a.renamingWorkspace)
		shown := -1
		if t := a.tab(); t != nil && t.Focus != nil {
			if st := t.Focus.tasksState(); st != nil {
				shown = st.Workspace
			}
		}
		fmt.Fprintf(&b, "%d|", shown)
		for _, w := range a.workspaces() {
			tasks := a.workspaceTasks(w.ID)
			fmt.Fprintf(&b, "%d|%s|%s|%s;", w.ID, w.Name, w.Dir, a.workspaceSummary(w, tasks))
			for _, t := range tasks {
				fmt.Fprintf(&b, "%v,", t.State)
			}
		}
	}
	return b.String()
}

// sidebarList makes the rows of the sidebar's list, as they are, and
// what each row goes to in targets.
func (a *App) sidebarList(k *colors, feed sidebarFeed, now time.Time, targets map[string]sidebarTarget) {
	rev := a.revision()
	query := a.sidebarQuery()
	a.feedSections(k, feed, query, now, targets)
	if a.sidebarNeedsOnly {
		return
	}
	a.workspacesSection(k, query, targets)
	machineName := a.currentMachine().Name
	if n := a.attentionCount(); n > 0 {
		machineName = fmt.Sprintf("%s · %d need you", machineName, n)
	}
	visibleTabs := 0
	ui.SidebarSection(machineName, pane.Ptr(rev, a.sidebarSection("machine:"+a.current)), func() {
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
			look := s.Of(s.TextColor(k.textMuted))
			if active {
				look = s.Of(s.TextColor(k.text), s.FontWeight(600))
			}
			row := ui.SidebarItem(id, nil, name).Style(s.Height(32), s.MinWidth(0), s.Overflow(s.ClipX), s.PaddingStart(70), look).Level(2).
				Tooltip(strings.TrimSpace(name + "  " + detail))
			row.Children(func() {
				label := "Expand " + name
				rotation := float32(0)
				if *open {
					label = "Collapse " + name
				} else {
					rotation = -90
				}
				arrow := ui.ButtonBase().Key("disclose-"+id).Style(s.Position(s.Absolute), s.InsetStart(4), s.Top(3), s.Width(22), s.Height(26), s.Align(s.Center), s.Justify(s.Center), s.Radius(5),
					s.Hover(s.Background(k.hover))).Label(label).Tooltip(label)
				arrow.Children(func() {
					ui.Icon(icon("chevron-down")).Style(s.Width(12), s.Height(12), s.TextColor(k.iconMuted), s.Rotate(rotation))
				})
				arrow.OnClick(func() {
					*open = !*open
					a.bump()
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
				item := ui.SidebarItem(paneID, nil, paneName).Style(s.Height(30), s.Radius(15), s.MinWidth(0), s.Overflow(s.ClipX), s.PaddingStart(68), s.TextColor(k.text)).Level(3).
					Tooltip(strings.TrimSpace(paneName + "  " + paneDetail))
				if active && t.Focus == p {
					// The focused pane is a pill of glass, as the active tab
					// is: the material takes the place of the list's accent.
					// Tinted, as an untinted glass barely shows over a light,
					// opaque sidebar.
					item.Material(glass.Glass{Tint: k.text.Alpha(0.1)})
				}
				item.Children(func() {
					if a.needsYou(p) {
						attentionMark(k, 1, 10)
					}
					prog := paneProgram(p)
					ui.Box().Style(s.Position(s.Absolute), s.InsetStart(35), s.Top(5), s.Width(tileW+2), s.Height(tileH+4)).Draw(func(painter *ui.Painter, r ui.Rect) {
						drawTile(painter, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, prog, true)
					})
				})
			}
		}
		if query != "" && visibleTabs == 0 {
			ui.Text("No matching tabs or panes").Style(s.FontSize(12), s.TextColor(k.textMuted), s.Padding(10, 8))
		}
	})
	for _, m := range feed.machines {
		a.machineSection(k, m, query, now, targets)
	}
}

func sidebarMatches(name, detail, query string) bool {
	return query == "" || strings.Contains(strings.ToLower(name+" "+detail), query)
}

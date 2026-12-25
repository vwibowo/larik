package desktop

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

const (
	tabH     = 28
	tabMaxW  = 214
	tabMinW  = 120
	tileW    = 21
	tileH    = 16
	tileStep = 5 // how far each tile behind peeks out
)

// tabStrip draws the tabs, in a track as wide as they are, which shrinks
// with them when the title bar has no room for them all. The track is part
// of the title bar: its edges and the gaps between tabs drag the window.
func (a *App) tabStrip(k *colors) {
	rev := a.revision()
	width := func(t *Tab) float32 {
		w := tabWidth(t)
		if a.renaming == t {
			// Room to read the name being typed.
			w = max(w, renameTabW)
		}
		return w
	}
	total := func() float32 {
		rev.Track()
		total := float32(4 + max(len(a.tabs)-1, 0)) // the padding and separators
		for _, t := range a.tabs {
			total += width(t)
		}
		return total
	}
	track := ui.Row().Style(style.Basis(total), style.Shrink(1), style.MinWidth(0), style.Height(tabH+4), style.Padding(2), style.Radius((tabH+4)/2), style.Background(k.track), style.BorderWidth(0.5), style.BorderColor(k.trackBorder), style.Align(style.Center), style.Overflow(style.ClipX)).
		DragWindow().Role(ui.RoleTabList).Label("Tabs")
	track.Children(func() {
		ui.For(pane.Live(rev, func() []*Tab { return slices.Clone(a.tabs) }), func(t *Tab) *Tab { return t }, func(t *Tab) {
			index := func() int { rev.Track(); return slices.Index(a.tabs, t) }
			ui.Show(func() bool { return index() > 0 }, func() {
				ui.Box().Style(style.Width(1), style.Height(16), style.NoShrink(true), pane.When(rev, func() bool {
					i := slices.Index(a.tabs, t)
					return i != a.active && i-1 != a.active
				}, style.Background(k.tabSep)))
			})
			a.tabItem(k, t, func() float32 { rev.Track(); return width(t) })
		})
	})
}

// tabWidth returns the width a tab takes when the title bar has room: its
// tiles and its label, the label faded out past tabMaxW, and room for its
// close button or its dot.
func tabWidth(t *Tab) float32 {
	name, detail := t.label()
	w := ui.ShapeRichText(tabLabel(name, detail, style.Palette.Text, style.Palette.Text), style.Attr{}, 0).Width
	tiles := float32(tileW + tileStep*min(len(t.panes())-1, 2) + 2)
	return min(max(6+tiles+9+w+9+18+10, tabMinW), tabMaxW)
}

// tabLabel is the label of a tab: the name and, fainter, the detail.
func tabLabel(name, detail string, nameColor, detailColor style.Color) []ui.Span {
	return []ui.Span{
		{Text: name, Style: style.Of(style.FontSize(13.5), style.FontWeight(500), style.TextColor(nameColor))},
		{Text: " " + detail, Style: style.Of(style.FontSize(13.5), style.FontWeight(400), style.TextColor(detailColor))},
	}
}

// renameTabW is the width of a tab whose name is being edited.
const renameTabW = 220

// titleFree is how much of the title bar the tabs leave free, after
// them, to drag the window by.
const titleFree = 56

// tabItem draws a tab: the tiles of its panes' programs and its label.
func (a *App) tabItem(k *colors, t *Tab, width func() float32) {
	rev := a.revision()
	active := pane.Bool(rev, func() bool { return a.tab() == t })
	hovered, over, dragging := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	e := ui.Row().Key(t.ID).Style(style.Height(tabH), style.Basis(width), style.Shrink(1),
		style.MinWidth(func() float32 {
			rev.Track()
			if a.renaming == t {
				return renameTabW
			}
			return 64
		}), style.Padding(0, 10, 0, 6), style.Gap(9), style.Align(style.Center), style.Radius(tabH/2),
		style.When(func() bool { return !active() && hovered.Get() }, style.Background(k.hover)),
		style.When(over.Get, style.BorderWidth(1.5), style.BorderColor(k.busy.Alpha(0.6))),
		style.Opacity(func() float32 {
			if dragging.Get() {
				return 0.4
			}
			return 1
		}),
		ui.Animate(&ui.Transition{Colors: true, Position: true, Animation: ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}})).
		Role(ui.RoleTab).Checked(active) // Checked, not Selected: Selected paints the accent over it
	// The active tab is a pill of glass on the track.
	e.MaterialFunc(func() ui.Material {
		if active() {
			return glass.Glass{}
		}
		return nil
	})
	label := pane.Live(rev, func() string { name, detail := t.label(); return name + " " + detail })
	e.Label(label)
	e.OnHover(hovered.Set)
	e.Drag(t).OnDragging(dragging.Set)
	e.OnDragOver(func(_ *Tab, in bool) { over.Set(in) })
	e.OnDrop(func(dragged *Tab, _ ui.Point) {
		over.Set(false)
		if dragged != t {
			a.moveTab(dragged, slices.Index(a.tabs, t))
			a.bump()
		}
	})
	e.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind != ui.PointerPress || ev.Button != 0 {
			return
		}
		switch i := slices.Index(a.tabs, t); {
		case ev.Clicks == 2:
			a.selectTab(i)
			a.startRename()
		case a.tab() != t:
			a.selectTab(i)
		}
		a.bump()
	})
	e.ContextMenu(func(m *ui.Menu) { a.tabMenu(m, t) })
	e.Children(func() {
		a.tiles(k, t)
		ui.Show(pane.Bool(rev, func() bool { return a.renaming == t }), func() {
			name, _ := t.label()
			a.renameField(t, name)
		}, func() {
			lbl := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Height(18))
			lbl.Draw(func(p *ui.Painter, r ui.Rect) {
				name, detail := t.label()
				nameColor := k.text
				if a.tab() != t {
					nameColor = k.textMuted
				}
				fadeText(p, r, name, detail, nameColor, k.textFaint)
			})
			ui.Watch(pane.Live(rev, func() string { return label() + fmt.Sprint(a.tab() == t) }), func(string, string) { lbl.Repaint() })
			// The tab stays hovered while its close button is pressed,
			// which it shows then.
			type mark struct {
				close     bool
				attention int
				busy      bool
			}
			ui.DynamicOn(func() mark {
				h := hovered.Get()
				rev.Track()
				switch {
				case h && len(a.tabs) > 1:
					return mark{close: true}
				case a.tabAttention(t) > 0:
					return mark{attention: a.tabAttention(t)}
				}
				return mark{busy: a.tabBusy(t)}
			}, func(m mark) {
				switch {
				case m.close:
					x := iconButton(k, "x", "Close Tab", 18, 12).Tooltip("Close Tab")
					x.OnClick(func() {
						a.later(func() { a.requestCloseTabs([]*Tab{t}) })
					})
				case m.attention > 0:
					attentionMark(k, m.attention, 0)
				case m.busy:
					activityDot(k.busy, 5.5)
				}
			})
		})
	})
}

// renameField edits the name of a tab in place: Enter or moving the focus
// away keeps it, Escape goes back, and an empty name follows the panes
// again.
func (a *App) renameField(t *Tab, name string) {
	text := pane.Ptr(a.revision(), &a.renameText)
	in := ui.TextInput(text).Placeholder(name)
	compactField(in.Style(style.Grow(1), style.MinWidth(0)).AutoFocus().Label("Tab name"))
	done := func(keep bool) {
		if a.renaming != t {
			return
		}
		if keep {
			t.Name = strings.TrimSpace(a.renameText)
			a.changed()
		}
		a.renaming, a.renameFocus = nil, false
		a.focusReq = t.Focus
		a.bump()
	}
	in.OnShortcut(0, ui.KeyEscape, func() { done(false) })
	in.OnSubmit(func() { done(true) })
	in.OnFocus(func(focused bool) {
		if focused {
			a.renameFocus = true
		} else if a.renameFocus {
			done(true) // the focus went elsewhere
		}
	})
}

// boardProgram is the tile of a Task Board, and of a workspace.
var boardProgram = program{Name: "Task Board", Glyph: "users", TileBg: style.Hex("#3a2a14"), TileFg: style.Hex("#ffb547")}

// compactField fits a text field in a row as tall as a tab or a sidebar
// item, as renaming in place does: the field's own padding is for a
// taller one, and the row's text color, as a selected tab's, is not the
// one for the field's surface.
func compactField(in ui.Element) ui.Element {
	return in.Style(style.Height(24), style.Padding(3, 7), style.FontSize(13), style.TextColor(style.Palette.Text), style.Background(style.Palette.Surface))
}

// tabAttention is how many panes of the tab need the user.
func (a *App) tabAttention(t *Tab) int {
	n := 0
	for _, p := range t.panes() {
		if a.needsYou(p) {
			n++
		}
		if s := p.tasksState(); s != nil {
			n += a.workspaceWork(s.Workspace).waiting
		}
	}
	return n
}

// attentionMark is the dot of a tab or pane that needs the user, with the
// count when several panes do. right is where it sits when positioned by
// the caller's absolute layout; zero places it in the flow.
func attentionMark(k *colors, n int, right float32) {
	place := style.Margin(0, 5, 0, 0)
	if n > 1 {
		if right > 0 {
			place = style.Of(style.Position(style.Absolute), style.Right(right), style.Top(8))
		}
		pill := ui.Row().Style(style.Padding(0, 5), style.Height(15), style.Radius(8), style.Background(k.attention), style.Align(style.Center), style.Justify(style.Center), place).
			Tooltip(fmt.Sprintf("%d panes need you", n))
		pill.Children(func() {
			ui.Text(strconv.Itoa(n)).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(style.Hex("#1f1300")))
		})
		return
	}
	if right > 0 {
		place = style.Of(style.Position(style.Absolute), style.Right(right), style.Top(11))
	}
	ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(k.attention), place).Tooltip("Needs you")
}

func (a *App) tabBusy(t *Tab) bool {
	for _, p := range t.panes() {
		if a.statusOf(p) == statusRunning {
			return true
		}
	}
	return false
}

func (a *App) moveTab(t *Tab, to int) {
	from := slices.Index(a.tabs, t)
	if from < 0 || to == from {
		return
	}
	activeTab := a.tab()
	a.tabs = slices.Delete(a.tabs, from, from+1)
	a.tabs = slices.Insert(a.tabs, min(to, len(a.tabs)), t)
	a.active = slices.Index(a.tabs, activeTab)
	a.changed()
}

func (a *App) tabMenu(m *ui.Menu, t *Tab) {
	m.Item("Rename Tab…").OnClick(func() {
		a.bump()
		a.selectTab(slices.Index(a.tabs, t))
		a.startRename()
	})
	if t.Name != "" {
		m.Item("Reset Name").OnClick(func() {
			a.bump()
			t.Name = ""
			a.changed()
			a.bump()
		})
	}
	m.Separator()
	i := slices.Index(a.tabs, t)
	m.Item("Move Left").Disabled(i <= 0).OnClick(func() {
		a.bump()
		a.moveTab(t, i-1)
	})
	m.Item("Move Right").Disabled(i >= len(a.tabs)-1).OnClick(func() {
		a.bump()
		a.moveTab(t, i+1)
	})
	m.Separator()
	mods, key := ui.Cmd, ui.KeyT
	if runtime.GOOS != "darwin" {
		mods, key = cmdNewTab.Other.Mods, cmdNewTab.Other.Key
	}
	m.Item("New Tab").Shortcut(mods, key).OnClick(func() {
		a.bump()
		a.newTab(a.currentDir())
	})
	m.Item("Close Tab").OnClick(func() {
		a.bump()
		a.laterService(func() { a.requestCloseTabs([]*Tab{t}) })
	})
	m.Item("Close Other Tabs").Disabled(len(a.tabs) < 2).OnClick(func() {
		a.bump()
		a.laterService(func() {
			a.requestCloseTabs(slices.DeleteFunc(slices.Clone(a.tabs), func(o *Tab) bool { return o == t }))
		})
	})
}

// tiles draws the tiles of a tab's programs: the focused pane's in front,
// the others peeking out behind it.
func (a *App) tiles(k *colors, t *Tab) ui.Element {
	rev := a.revision()
	parts := func() (front *Pane, back []*Pane) {
		front = t.Focus
		for _, p := range t.panes() {
			if p != front {
				back = append(back, p)
			}
		}
		if len(back) > 2 {
			back = back[:2]
		}
		return front, back
	}
	box := ui.Box().Style(style.Width(func() float32 {
		rev.Track()
		_, back := parts()
		return float32(tileW + tileStep*len(back) + 2)
	}), style.Height(tileH+4), style.NoShrink(true))
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		front, back := parts()
		y := r.Y + 2
		for i := len(back) - 1; i >= 0; i-- {
			x := r.X + 1 + float32(tileStep*(i+1))
			inset := float32(i+1) * 0.8
			drawTile(p, k, ui.Rect{X: x, Y: y + inset, W: tileW, H: tileH - 2*inset}, paneProgram(back[i]), false)
		}
		if front != nil {
			drawTile(p, k, ui.Rect{X: r.X + 1, Y: y, W: tileW, H: tileH}, paneProgram(front), true)
		}
	})
	ui.Watch(pane.Live(rev, func() string {
		front, back := parts()
		key := ""
		for _, p := range append([]*Pane{front}, back...) {
			if p != nil {
				key += paneProgram(p).Glyph + "|" + paneProgram(p).Name + ";"
			}
		}
		return key
	}), func(string, string) { box.Repaint() })
	return box
}

func paneProgram(p *Pane) program {
	if p.empty {
		return emptyTile
	}
	if p.browserState() != nil {
		return kindTile("browser")
	}
	if p.databaseState() != nil {
		return kindTile("database")
	}
	if p.filesState() != nil {
		return kindTile("files")
	}
	if p.tasksState() != nil {
		return boardProgram
	}
	if p.info.Idle || p.info.Program == "" {
		return programOf(p.info.Shell)
	}
	return programOf(p.info.Program)
}

// kindTile is the tile a pane of a kind shows in tabs and the sidebar;
// a terminal's is its shell's.
func kindTile(kind string) program {
	switch kind {
	case "browser":
		return program{Name: "Browser", Glyph: "globe", TileBg: style.Hex("#17324d"), TileFg: style.Hex("#6cb2ff")}
	case "database":
		return program{Name: "Database", Glyph: "database", TileBg: style.Hex("#2d2450"), TileFg: style.Hex("#a98cff")}
	case "files":
		return program{Name: "Files", Glyph: "folder-open", TileBg: style.Hex("#183b34"), TileFg: style.Hex("#75d6b3")}
	case "tasks":
		return boardProgram
	}
	return shellTile
}

// drawTile draws a program's tile: a rounded card of its color with a
// light rim, and its glyph when it is in front.
func drawTile(p *ui.Painter, k *colors, r ui.Rect, prog program, glyph bool) {
	const rad = 4.5
	p.Shadow(r, rad, 0, 0.5, 1.5, 0, style.RGBA(0, 0, 0, 0.18))
	rim := ui.Rect{X: r.X - 1, Y: r.Y - 1, W: r.W + 2, H: r.H + 2}
	p.Fill(rim, k.tileRim, rad+1)
	p.Fill(r, prog.TileBg, rad)
	if prog.TileBorder {
		p.Border(r, style.RGBA(0, 0, 0, 0.12), 0.5, rad)
	}
	// A sheen along the top, as on the app icons of macOS.
	p.FillGradient(r, ui.LinearGradient{From: style.RGBA(255, 255, 255, 0.18), To: style.RGBA(255, 255, 255, 0), Angle: 180, End: 0.6}, rad)
	if !glyph {
		return
	}
	g := prog.TileGlyph
	if g == "" {
		g = prog.Glyph
	}
	s := float32(11)
	p.Icon(programIcon(g), ui.Rect{X: r.X + (r.W-s)/2, Y: r.Y + (r.H-s)/2, W: s, H: s}, prog.TileFg)
}

func programIcon(glyph string) *ui.SVG {
	if glyph == "larik" {
		return iconMark
	}
	return icon(glyph)
}

// fadeText draws a tab's label on a line, fading its end out when it does
// not fit, rather than cutting it with an ellipsis.
func fadeText(p *ui.Painter, r ui.Rect, name, detail string, nameColor, detailColor style.Color) {
	l := p.ShapeRichText(tabLabel(name, detail, nameColor, detailColor), style.Attr{}, 0)
	y := r.Y + (r.H-l.Height)/2
	split := utf8.RuneCountInString(name)
	if l.Width <= r.W {
		p.TextColored(l, r.X, y, nameColor, func(i int) (style.Color, bool) {
			if i < split {
				return nameColor, true
			}
			return detailColor, true
		})
		return
	}
	const fade = 30
	// The characters past the start of the fade lose their opacity as they
	// near the edge.
	p.TextColored(l, r.X, y, nameColor, func(i int) (style.Color, bool) {
		c := nameColor
		if i >= split {
			c = detailColor
		}
		x, _, _ := l.Caret(i)
		next, _, _ := l.Caret(i + 1)
		if mid := (x + next) / 2; mid > r.W-fade {
			f := max(1-(mid-(r.W-fade))/fade, 0)
			c = c.Alpha(f * f)
		}
		return c, true
	})
}

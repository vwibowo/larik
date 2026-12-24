package desktop

import (
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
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
	widths := make([]float32, len(a.tabs))
	total := float32(4 + max(len(a.tabs)-1, 0)) // the padding and separators
	for i, t := range a.tabs {
		widths[i] = tabWidth(t)
		if a.renaming == t {
			// Room to read the name being typed.
			widths[i] = max(widths[i], renameTabW)
		}
		total += widths[i]
	}
	// TODO(mygo 1.0): .Basis(total) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Basis(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Background(k.track) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(k.trackBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	track := ui.Row().Style(style.Basis(total), style.Shrink(1), style.MinWidth(0), style.Height(tabH+4), style.Padding(2), style.Radius((tabH+4)/2), style.Background(k.track), style.BorderWidth(0.5), style.BorderColor(k.trackBorder), style.Align(style.Center), style.Overflow(style.ClipX)).
		DragWindow().Role(ui.RoleTabList).Label("Tabs")
	tabs := slices.Clone(a.tabs)
	track.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, t := range tabs {
			if i > 0 {
				sep := ui.Box().Style(style.Width(1), style.Height(16), style.NoShrink(true))
				if i != a.active && i-1 != a.active {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					sep.Background(k.tabSep)
				}
			}
			a.tabItem(k, i, t, widths[i])
		}
	})
}

// tabWidth returns the width a tab takes when the title bar has room: its
// tiles and its label, the label faded out past tabMaxW, and room for its
// close button or its dot.
func tabWidth(t *Tab) float32 {
	c := ui.Current()
	name, detail := t.label()
	// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
	w, _ := c.MeasureText(0, tabLabel(name, detail, style.Color{}, style.Color{})...)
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
func (a *App) tabItem(k *colors, i int, t *Tab, width float32) {
	active := i == a.active
	minWidth := float32(64)
	if a.renaming == t {
		minWidth = renameTabW
	}
	e := ui.Row().Key(t.ID).Style(style.Height(tabH), style.Basis(width), style.Shrink(1), style.MinWidth(minWidth), style.Padding(0, 10, 0, 6), style.Gap(9), style.Align(style.Center), style.Radius(tabH/2)).Role(ui.RoleTab).Selected(active)
	name, detail := t.label()
	e.Label(name + " " + detail)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if active {
		// TODO(mygo 1.0): .Shadow is an attribute now: put s.Shadow(s.BoxShadow{X, Y, Blur, Spread, Color}) in the element's Style, given a signal or a function of the state; an element's shadows, outer and inset, are one s.Shadow(first, more…), in their order
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		e.Background(k.tabActive).Shadow(0, 1, 2, 0, k.shadow).Shadow(0, 2, 8, 0, k.shadow)
	} else if e.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		e.Background(k.hover)
	}
	// TODO(mygo 1.0): transitions are the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…), in 1.0
	// TODO(mygo 1.0): an element's transition is the attribute ui.Animate(&ui.Transition{…}), with s.Enter(…) and s.Exit(…) in 1.0: as the old one, name Position, Size, Colors and Shadow where it named nothing, and give it Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.EaseOut} where it had no Duration (see docs/ui/migration.md#animation)
	e.Transition(ui.ElementTransition{Colors: true, Position: true, Duration: 160 * time.Millisecond})
	e.Drag(t)
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if dragged, ok := ui.Drop[*Tab](e); ok && dragged != t {
		a.moveTab(dragged, i)
	}
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if _, over := ui.DragOver[*Tab](e); over {
		// TODO(mygo 1.0): .Border is an attribute now: put s.BorderWidth(…), s.BorderColor(…) in the element's Style, given a signal or a function of the state
		e.Border(1.5, k.busy.Alpha(0.6))
	}
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if e.Dragging() {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		e.Style(ui.LiveOpacity(0.4))
	}
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if e.Clicked() && !active {
		a.selectTab(i)
	}
	// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
	if e.DoubleClicked() {
		a.selectTab(i)
		a.startRename()
	}
	e.ContextMenu(func(m *ui.Menu) { a.tabMenu(m, t) })
	// The tab stays hovered while its close button is pressed, which it
	// shows then.
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	hovered := e.Hovered()
	e.Children(func() {
		a.tiles(k, t)
		if a.renaming == t {
			a.renameField(t, name)
			return
		}
		nameColor, detailColor := k.text, k.textFaint
		if !active {
			nameColor = k.textMuted
		}
		label := ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Height(18))
		label.Draw(func(p *ui.Painter, r ui.Rect) {
			fadeText(p, r, tabLabel(name, detail, nameColor, detailColor))
		})
		if hovered && len(a.tabs) > 1 {
			x := iconButton(k, "x", "Close Tab", 18, 12).Tooltip("Close Tab")
			x.OnClick(func() {
				a.later(func() { a.requestCloseTabs([]*Tab{t}) })
			})
		} else if n := a.tabAttention(t); n > 0 {
			attentionMark(k, n, 0)
		} else if a.tabBusy(t) {
			activityDot(k.busy, 5.5)
		}
	})
}

// renameField edits the name of a tab in place: Enter or moving the focus
// away keeps it, Escape goes back, and an empty name follows the panes
// again.
func (a *App) renameField(t *Tab, name string) {
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.renameText in a *ui.Signal and pass it
	in := compactField(ui.TextInput(&a.renameText).Placeholder(name).Style(style.Grow(1), style.MinWidth(0))).AutoFocus().Label("Tab name")
	done := func(keep bool) {
		if keep {
			t.Name = strings.TrimSpace(a.renameText)
			a.changed()
		}
		a.renaming, a.renameFocus = nil, false
		a.focusReq = t.Focus
	}
	// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	switch {
	case in.Shortcut(0, ui.KeyEscape):
		done(false)
	case in.Submitted():
		done(true)
	case in.Focused():
		a.renameFocus = true
	case a.renameFocus:
		done(true) // the focus went elsewhere
	}
}

// boardProgram is the tile of a Task Board, and of a workspace.
var boardProgram = program{Name: "Task Board", Glyph: "users", TileBg: style.Hex("#3a2a14"), TileFg: style.Hex("#ffb547")}

// compactField fits a text field in a row as tall as a tab or a sidebar
// item, as renaming in place does: the field's own padding is for a
// taller one, and the row's text color, as a selected tab's, is not the
// one for the field's surface.
func compactField(in ui.Element) ui.Element {
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .FontSize is an attribute now: put s.FontSize(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Height is an attribute now: put s.Height(…) in the element's Style, given a signal or a function of the state
	return in.Height(24).Padding(3, 7).FontSize(13).TextColor(style.Palette.Text).Background(style.Palette.Surface)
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
	if n > 1 {
		// TODO(mygo 1.0): .Background(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		pill := ui.Row().Style(style.Padding(0, 5), style.Height(15), style.Radius(8), style.Background(k.attention), style.Align(style.Center), style.Justify(style.Center), style.Margin(0, 5, 0, 0)).
			Tooltip(fmt.Sprintf("%d panes need you", n))
		if right > 0 {
			// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
			// TODO(mygo 1.0): .Absolute is an attribute now: put s.Position(s.Absolute) in the element's Style, given a signal or a function of the state
			pill.Absolute().Right(right).Top(8).Margin(0)
		}
		pill.Children(func() {
			ui.Text(strconv.Itoa(n)).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(style.Hex("#1f1300")))
		})
		return
	}
	// TODO(mygo 1.0): .Background(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	dot := ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(k.attention), style.Margin(0, 5, 0, 0)).Tooltip("Needs you")
	if right > 0 {
		// TODO(mygo 1.0): .Margin is an attribute now: put s.Margin(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Top is an attribute now: put s.Top(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Right is an attribute now: put s.Right(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Absolute is an attribute now: put s.Position(s.Absolute) in the element's Style, given a signal or a function of the state
		dot.Absolute().Right(right).Top(11).Margin(0)
	}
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
		a.selectTab(slices.Index(a.tabs, t))
		a.startRename()
	})
	// TODO(mygo 1.0): Chosen() is gone: run the code in .OnClick(func() { … })
	if t.Name != "" && m.Item("Reset Name").Chosen() {
		t.Name = ""
		a.changed()
	}
	m.Separator()
	i := slices.Index(a.tabs, t)
	m.Item("Move Left").Disabled(i <= 0).OnClick(func() {
		a.moveTab(t, i-1)
	})
	m.Item("Move Right").Disabled(i >= len(a.tabs)-1).OnClick(func() {
		a.moveTab(t, i+1)
	})
	m.Separator()
	mods, key := ui.Cmd, ui.KeyT
	if runtime.GOOS != "darwin" {
		mods, key = cmdNewTab.Other.Mods, cmdNewTab.Other.Key
	}
	m.Item("New Tab").Shortcut(mods, key).OnClick(func() {
		a.newTab(a.currentDir())
	})
	m.Item("Close Tab").OnClick(func() {
		a.laterService(func() { a.requestCloseTabs([]*Tab{t}) })
	})
	m.Item("Close Other Tabs").Disabled(len(a.tabs) < 2).OnClick(func() {
		a.laterService(func() {
			a.requestCloseTabs(slices.DeleteFunc(slices.Clone(a.tabs), func(o *Tab) bool { return o == t }))
		})
	})
}

// tiles draws the tiles of a tab's programs: the focused pane's in front,
// the others peeking out behind it.
func (a *App) tiles(k *colors, t *Tab) ui.Element {
	panes := t.panes()
	front := t.Focus
	var back []*Pane
	for _, p := range panes {
		if p != front {
			back = append(back, p)
		}
	}
	if len(back) > 2 {
		back = back[:2]
	}
	w := float32(tileW + tileStep*len(back) + 2)
	// TODO(mygo 1.0): .Size(w) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Box().Style(style.Width(w), style.Height(tileH+4), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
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

// fadeText draws spans on a line, fading the end out when they do not
// fit, rather than cutting them with an ellipsis.
func fadeText(p *ui.Painter, r ui.Rect, spans []ui.Span) {
	key := fmt.Sprintf("%.0f|%v", r.W, spans)
	f, ok := fades[key]
	if !ok {
		f = layoutFade(p, r.W, spans)
		if len(fades) > 512 {
			clear(fades)
		}
		fades[key] = f
	}
	p.RichText(r.X, r.Y+(r.H-f.h)/2, 0, f.spans...)
}

// fades caches the spans of faded texts, by their width and spans.
var fades = map[string]fadeLayout{}

type fadeLayout struct {
	spans []ui.Span
	h     float32
}

func layoutFade(p *ui.Painter, width float32, spans []ui.Span) fadeLayout {
	// TODO(mygo 1.0): MeasureText is gone: lay the text out with ui.ShapeText (p.ShapeText in a Draw), or its spans with ui.ShapeRichText, and read its Width and Height
	w, h := p.MeasureText(0, spans...)
	if w <= width {
		return fadeLayout{spans, h}
	}
	r := ui.Rect{W: width}
	const fade = 30
	// Characters are measured one by one; those past the start of the
	// fade lose their opacity as they near the edge.
	var out []ui.Span
	x := float32(0)
	for _, s := range spans {
		start := 0
		for i := 0; i < len(s.Text); {
			_, n := utf8.DecodeRuneInString(s.Text[i:])
			ch := s
			ch.Text = s.Text[i : i+n]
			cw, _ := p.MeasureText(0, ch)
			if x+cw > r.W-fade {
				if start < i {
					head := s
					head.Text = s.Text[start:i]
					out = append(out, head)
				}
				f := 1 - (x+cw/2-(r.W-fade))/fade
				// A color of no alpha is the text's own color: stop
				// before.
				ch.Color = ch.Color.Alpha(max(f, 0) * max(f, 0))
				if ch.Color.A < 4 {
					return fadeLayout{out, h}
				}
				out = append(out, ch)
				start = i + n
			}
			x += cw
			i += n
		}
		if start < len(s.Text) {
			tail := s
			tail.Text = s.Text[start:]
			out = append(out, tail)
		}
	}
	return fadeLayout{out, h}
}

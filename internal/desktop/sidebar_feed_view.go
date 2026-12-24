package desktop

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	ps "larik/internal/status"
)

var statusRed = s.Hex("#e5484d")

// twoLineItem is a row of the sidebar's top sections: a title, a line under
// it and, at the right, how long ago. glyph draws what sits at the left.
func twoLineItem(k *colors, id, title, detail, age, tip string, inset float32, glyph func()) ui.Element {
	// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	item := ui.SidebarItem(id, nil, title).Style(s.Height(42), s.MinWidth(0), s.Overflow(s.ClipX), s.Padding(6, 40, 0, inset), s.Align(s.Start), s.TextColor(k.text)).Tooltip(tip)
	item.Children(func() {
		glyph()
		if detail != "" {
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(detail).Style(s.Position(s.Absolute), s.InsetStart(inset), s.Right(8), s.Top(23), s.FontSize(11), s.TextColor(k.textMuted), s.SingleLine(true))
		}
		if age != "" {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(age).Style(s.Position(s.Absolute), s.Right(8), s.Top(8), s.FontSize(10), s.TextColor(k.textFaint), s.SingleLine(true))
		}
	})
	return item
}

// statusGlyph is the mark at the left of a row: the amber dot for what
// needs the user, a red one for a failure, a green ring for work, a check
// for what is done.
func statusGlyph(k *colors, r sidebarRow) {
	const size = 9
	if r.state == ps.Done && !r.unread {
		// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon("check")).Style(s.Position(s.Absolute), s.InsetStart(9), s.Top(8), s.Width(12), s.Height(12), s.TextColor(k.iconMuted))
		return
	}
	ui.Box().Style(s.Position(s.Absolute), s.InsetStart(10), s.Top(10), s.Width(size), s.Height(size)).Draw(func(p *ui.Painter, rc ui.Rect) {
		switch {
		case r.state == ps.Working:
			p.Border(rc, k.busy, 1.6, size/2)
		case r.state == ps.Error:
			p.Fill(rc, statusRed, size/2)
		default:
			p.Fill(rc, k.attention, size/2)
		}
	})
}

// feedItem is a row of Needs you.
func (a *App) feedItem(k *colors, row sidebarRow, now time.Time, targets map[string]sidebarTarget) {
	targets[row.id] = sidebarTarget{jump: row.open}
	title := row.title
	detail := row.detail
	if row.where != "" {
		if detail != "" {
			detail = row.where + " · " + detail
		} else {
			detail = row.where
		}
	}
	tip := strings.TrimSpace(row.title + " — " + row.status() + "\n" + detail)
	twoLineItem(k, row.id, title, detail, activityAge(now, row.at), tip, 28, func() { statusGlyph(k, row) })
}

// machineItem is the row of a connected machine other than the one shown.
func (a *App) machineItem(k *colors, m sidebarMachine, targets map[string]sidebarTarget) {
	id := "machine:" + m.id
	machineID := m.id
	targets[id] = sidebarTarget{jump: func() { a.switchMachine(machineID) }}
	twoLineItem(k, id, m.name, m.summary(), "", m.name+" — "+m.summary(), 28, func() {
		// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon("server")).Style(s.Position(s.Absolute), s.InsetStart(8), s.Top(7), s.Width(14), s.Height(14), s.TextColor(k.iconMuted))
		if m.needs > 0 {
			attentionMark(k, m.needs, 10)
		}
	})
}

// feedSections builds the sidebar's top: Needs you, the panes that wait for the
// user. The rows left are those the search matches.
func (a *App) feedSections(k *colors, f sidebarFeed, query string, now time.Time, targets map[string]sidebarTarget) {
	match := func(r sidebarRow) bool { return sidebarMatches(r.title, r.detail+" "+r.where, query) }
	var needs []sidebarRow
	for _, r := range f.needs {
		if match(r) {
			needs = append(needs, r)
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(needs) > 0 {
		ui.SidebarSection(fmt.Sprintf("Needs you · %d", len(needs)), a.sidebarSection("needs"), func() {
			for _, r := range needs {
				a.feedItem(k, r, now, targets)
			}
		})
	} else if a.sidebarNeedsOnly {
		// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Nothing needs you").Style(s.FontSize(12), s.TextColor(k.textMuted), s.Padding(10, 8))
	}
}

// machineSection is a connected machine other than the one shown, with
// its panes, to go to any of them from here.
func (a *App) machineSection(k *colors, m sidebarMachine, query string, now time.Time, targets map[string]sidebarTarget) {
	title := m.name
	switch {
	case m.needs > 0:
		title += fmt.Sprintf(" · %d need you", m.needs)
	case m.working > 0:
		title += fmt.Sprintf(" · %d working", m.working)
	}
	var rows []sidebarRow
	nameMatches := sidebarMatches(m.name, "", query)
	for _, r := range m.rows {
		if nameMatches || sidebarMatches(r.title, r.detail, query) {
			rows = append(rows, r)
		}
	}
	if query != "" && !nameMatches && len(rows) == 0 {
		return
	}
	ui.SidebarSection(title, a.sidebarSection("host:"+m.id), func() {
		if m.state != connReady {
			a.machineItem(k, m, targets)
			return
		}
		if len(rows) == 0 {
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("No panes").Style(s.FontSize(12), s.TextColor(k.textMuted), s.Padding(4, 28))
		}
		for _, r := range rows {
			a.sessionItem(k, r, now, targets)
		}
	})
}

// sessionItem is the row of a pane on another machine: its program's tile,
// and at the right what it does.
func (a *App) sessionItem(k *colors, row sidebarRow, now time.Time, targets map[string]sidebarTarget) {
	id := "pane" + strings.TrimPrefix(row.id, "feed")
	targets[id] = sidebarTarget{jump: row.open}
	tip := strings.TrimSpace(row.title + " on " + row.where + " — " + row.status() + "\n" + row.detail)
	prog := programOf(row.program)
	twoLineItem(k, id, row.title, row.detail, activityAge(now, row.at), tip, 36, func() {
		ui.Box().Style(s.Position(s.Absolute), s.InsetStart(8), s.Top(8), s.Width(tileW+2), s.Height(tileH+4)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawTile(p, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, prog, true)
		})
		if row.state != ps.Idle && row.state != ps.Done || row.unread {
			ui.Box().Style(s.Position(s.Absolute), s.InsetStart(8+tileW-3), s.Top(6), s.Width(8), s.Height(8)).Draw(func(p *ui.Painter, r ui.Rect) {
				switch {
				case row.state == ps.Working:
					p.Border(r, k.busy, 1.6, 4)
				case row.state == ps.Error:
					p.Fill(r, statusRed, 4)
				default:
					p.Fill(r, k.attention, 4)
				}
			})
		}
	})
}

// needsOnlyChip is the switch under the search that leaves the sidebar
// with what needs the user.
func (a *App) needsOnlyChip(k *colors, n int) {
	if n == 0 && !a.sidebarNeedsOnly {
		return
	}
	chip := ui.ButtonBase().Key("sidebar-needs-only").Style(s.Height(22), s.Padding(0, 9), s.Radius(11), s.Align(s.Center)).
		Label("Needs you only").Tooltip("Show only what needs you")
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case a.sidebarNeedsOnly:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		chip.Background(k.attention.Alpha(0.28))
	case chip.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		chip.Background(k.hover)
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		chip.Background(k.hover.Alpha(0.5))
	}
	chip.Children(func() {
		// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Needs you only").Style(s.FontSize(11), s.TextColor(k.text))
	})
	// TODO(mygo 1.0): this handler changes a.sidebarNeedsOnly, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	chip.OnClick(func() {
		a.sidebarNeedsOnly = !a.sidebarNeedsOnly
	})
}

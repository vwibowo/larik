package desktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	ps "larik/internal/status"
)

var statusRed = ui.Hex("#e5484d")

// twoLineItem is a row of the sidebar's top sections: a title, a line under
// it and, at the right, how long ago. glyph draws what sits at the left.
func twoLineItem(c *ui.Context, k *colors, id, title, detail, age, tip string, inset float32, glyph func()) ui.Element {
	item := ui.SidebarItem(c, id, nil, title).Height(42).MinWidth(0).ClipX().
		Padding(6, 40, 0, inset).AlignItems(ui.Start).TextColor(k.text).Tooltip(tip)
	item.Children(func() {
		glyph()
		if detail != "" {
			ui.Text(c, detail).Absolute().Start(inset).Right(8).Top(23).FontSize(11).TextColor(k.textMuted).SingleLine()
		}
		if age != "" {
			ui.Text(c, age).Absolute().Right(8).Top(8).FontSize(10).TextColor(k.textFaint).SingleLine()
		}
	})
	return item
}

// statusGlyph is the mark at the left of a row: the amber dot for what
// needs the user, a red one for a failure, a green ring for work, a check
// for what is done.
func statusGlyph(c *ui.Context, k *colors, r sidebarRow) {
	const size = 9
	if r.state == ps.Done && !r.unread {
		ui.Icon(c, icon("check")).Absolute().Start(9).Top(8).Size(12, 12).TextColor(k.iconMuted)
		return
	}
	ui.Box(c).Absolute().Start(10).Top(10).Size(size, size).Draw(func(p *ui.Painter, rc ui.Rect) {
		switch {
		case r.state == ps.Working:
			p.Stroke(rc, k.busy, size/2, 1.6)
		case r.state == ps.Error:
			p.Fill(rc, statusRed, size/2)
		default:
			p.Fill(rc, k.attention, size/2)
		}
	})
}

// feedItem is a row of Needs you.
func (a *App) feedItem(c *ui.Context, k *colors, row sidebarRow, now time.Time, targets map[string]sidebarTarget) {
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
	twoLineItem(c, k, row.id, title, detail, activityAge(now, row.at), tip, 28, func() { statusGlyph(c, k, row) })
}

// machineItem is the row of a connected machine other than the one shown.
func (a *App) machineItem(c *ui.Context, k *colors, m sidebarMachine, targets map[string]sidebarTarget) {
	id := "machine:" + m.id
	machineID := m.id
	targets[id] = sidebarTarget{jump: func() { a.switchMachine(machineID) }}
	twoLineItem(c, k, id, m.name, m.summary(), "", m.name+" — "+m.summary(), 28, func() {
		ui.Icon(c, icon("server")).Absolute().Start(8).Top(7).Size(14, 14).TextColor(k.iconMuted)
		if m.needs > 0 {
			attentionMark(c, k, m.needs, 10)
		}
	})
}

// feedSections builds the sidebar's top: Needs you, the panes that wait for the
// user. The rows left are those the search matches.
func (a *App) feedSections(c *ui.Context, k *colors, f sidebarFeed, query string, now time.Time, targets map[string]sidebarTarget) {
	match := func(r sidebarRow) bool { return sidebarMatches(r.title, r.detail+" "+r.where, query) }
	var needs []sidebarRow
	for _, r := range f.needs {
		if match(r) {
			needs = append(needs, r)
		}
	}
	if len(needs) > 0 {
		ui.SidebarSection(c, fmt.Sprintf("Needs you · %d", len(needs)), a.sidebarSection("needs"), func() {
			for _, r := range needs {
				a.feedItem(c, k, r, now, targets)
			}
		})
	} else if a.sidebarNeedsOnly {
		ui.Text(c, "Nothing needs you").FontSize(12).TextColor(k.textMuted).Padding(10, 8)
	}
}

// machineSection is a connected machine other than the one shown, with
// its panes, to go to any of them from here.
func (a *App) machineSection(c *ui.Context, k *colors, m sidebarMachine, query string, now time.Time, targets map[string]sidebarTarget) {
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
	ui.SidebarSection(c, title, a.sidebarSection("host:"+m.id), func() {
		if m.state != connReady {
			a.machineItem(c, k, m, targets)
			return
		}
		if len(rows) == 0 {
			ui.Text(c, "No panes").FontSize(12).TextColor(k.textMuted).Padding(4, 28)
		}
		for _, r := range rows {
			a.sessionItem(c, k, r, now, targets)
		}
	})
}

// sessionItem is the row of a pane on another machine: its program's tile,
// and at the right what it does.
func (a *App) sessionItem(c *ui.Context, k *colors, row sidebarRow, now time.Time, targets map[string]sidebarTarget) {
	id := "pane" + strings.TrimPrefix(row.id, "feed")
	targets[id] = sidebarTarget{jump: row.open}
	tip := strings.TrimSpace(row.title + " on " + row.where + " — " + row.status() + "\n" + row.detail)
	prog := programOf(row.program)
	twoLineItem(c, k, id, row.title, row.detail, activityAge(now, row.at), tip, 36, func() {
		ui.Box(c).Absolute().Start(8).Top(8).Size(tileW+2, tileH+4).Draw(func(p *ui.Painter, r ui.Rect) {
			drawTile(p, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, prog, true)
		})
		if row.state != ps.Idle && row.state != ps.Done || row.unread {
			ui.Box(c).Absolute().Start(8+tileW-3).Top(6).Size(8, 8).Draw(func(p *ui.Painter, r ui.Rect) {
				switch {
				case row.state == ps.Working:
					p.Stroke(r, k.busy, 4, 1.6)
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
func (a *App) needsOnlyChip(c *ui.Context, k *colors, n int) {
	if n == 0 && !a.sidebarNeedsOnly {
		return
	}
	chip := ui.ButtonBase(c.Key("sidebar-needs-only")).Height(22).Padding(0, 9).Radius(11).AlignItems(ui.Center).
		Label("Needs you only").Tooltip("Show only what needs you")
	switch {
	case a.sidebarNeedsOnly:
		chip.Background(k.attention.Alpha(0.28))
	case chip.Hovered():
		chip.Background(k.hover)
	default:
		chip.Background(k.hover.Alpha(0.5))
	}
	chip.Children(func() {
		ui.Text(c, "Needs you only").FontSize(11).TextColor(k.text)
	})
	if chip.Clicked() {
		a.sidebarNeedsOnly = !a.sidebarNeedsOnly
	}
}

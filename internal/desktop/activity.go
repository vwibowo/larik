package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	ps "larik/internal/status"
)

// The Activity view is the command palette listing what every pane is
// doing, in the order it matters to the user: programs waiting for them,
// then what finished or rang out of sight, then what works, then what is
// done and seen. Panes with nothing to tell, as shells at their prompt, are
// left out.

// activityGroup is where a pane goes in the Activity view.
type activityGroup int

const (
	activityNone activityGroup = iota
	activityWaiting
	activityUnread
	activityWorking
	activityDone
)

// activityGroups are the groups in the order the view shows them, with
// their headings.
var activityGroups = []struct {
	group activityGroup
	title string
}{
	{activityWaiting, "Waiting on you"},
	{activityUnread, "Needs a look"},
	{activityWorking, "Working"},
	{activityDone, "Done"},
}

// paneActivity says which group a pane belongs to now, and when what put
// it there happened.
func paneActivity(p *Pane, now time.Time) (activityGroup, time.Time) {
	rec, reported := p.agentStatus()
	switch {
	case p.blocked():
		return activityWaiting, rec.Updated
	case p.attention:
		return activityUnread, p.attentionAt
	case p.agentWorking():
		return activityWorking, rec.Updated
	}
	if !p.empty && p.terminalState() != nil && !p.info.Idle && p.info.Program != "" && !programOf(p.info.Program).Shell {
		if last := time.Unix(0, p.lastData.Load()); now.Sub(last) < activeFor {
			return activityWorking, last
		}
	}
	if reported && (rec.State == ps.Done || rec.State == ps.Error) {
		return activityDone, rec.Updated
	}
	return activityNone, time.Time{}
}

// activityItems are the rows of the Activity view, filtered by the
// palette's query.
func (a *App) activityItems(now time.Time) []paletteItem {
	type entry struct {
		tab  int
		t    *Tab
		p    *Pane
		at   time.Time
		item paletteItem
	}
	groups := map[activityGroup][]entry{}
	q := strings.ToLower(strings.TrimSpace(a.paletteQuery))
	for ti, t := range a.tabs {
		for _, p := range t.panes() {
			group, at := paneActivity(p, now)
			if group == activityNone {
				continue
			}
			name, detail := p.label()
			if rec, ok := p.agentStatus(); ok && group != activityWaiting && rec.Msg != "" {
				detail = rec.Msg
			}
			tabLabel := fmt.Sprintf("Tab %d", ti+1)
			if age := activityAge(now, at); age != "" {
				tabLabel += " · " + age
			}
			if q != "" && !fuzzy(strings.ToLower(name+" "+detail+" "+tabLabel), q) {
				continue
			}
			t, p := t, p
			groups[group] = append(groups[group], entry{tab: ti, t: t, p: p, at: at, item: paletteItem{
				title: name, detail: detail, glyph: paneProgram(p).Glyph, keys: tabLabel,
				run: func() { a.goToPane(t, p) },
			}})
		}
	}
	var items []paletteItem
	for _, g := range activityGroups {
		list := groups[g.group]
		// The newest first; panes left to right, tabs in order, for ties.
		slices.SortStableFunc(list, func(x, y entry) int { return y.at.Compare(x.at) })
		for i, e := range list {
			if i == 0 {
				e.item.section = g.title
			}
			items = append(items, e.item)
		}
	}
	return items
}

// activityAge is how long ago something happened, as the view shows it.
func activityAge(now, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	d := now.Sub(at)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

// openActivity opens the command palette as the Activity view.
func (a *App) openActivity() {
	a.openPalette()
	a.paletteMode = paletteActivity
}

// goToPane shows a pane: its tab, unzoomed if another pane fills it, and
// the pane focused.
func (a *App) goToPane(t *Tab, p *Pane) {
	i := slices.Index(a.tabs, t)
	if i < 0 || p.closed {
		return
	}
	if t.Zoom != nil && t.Zoom != p {
		t.Zoom = nil
	}
	a.selectTab(i)
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

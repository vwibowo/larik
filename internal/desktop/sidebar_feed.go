package desktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// The sidebar leads with what matters across machines: a Needs you section
// of panes that wait for the user or finished out of sight, then the tabs of the machine the window
// shows and a row for each other machine that is connected. The rows come
// from the panes of the shown machine and from what the watcher of every
// other machine knows of its sessions (see inbox.go).

// sidebarRow is a row of Needs you.
type sidebarRow struct {
	id      string
	title   string
	detail  string
	state   ps.State // Blocked, Error, Working or Done
	unread  bool     // a result nobody has seen
	at      time.Time
	machine string // the machine's id
	where   string // the machine's name, for a machine the window does not show
	program string // the program in the pane, for its tile
	open    func()
}

// sidebarMachine is a connected machine other than the one the window
// shows.
type sidebarMachine struct {
	id      string
	name    string
	state   connState
	err     string
	needs   int
	working int
	// rows are the machine's live sessions, what needs the user first.
	rows []sidebarRow
}

// sidebarFeed is what the sidebar's top sections and machine rows show.
type sidebarFeed struct {
	needs    []sidebarRow
	machines []sidebarMachine
}

// needsRank orders Needs you: waiting first, then failures, then results.
func (r sidebarRow) needsRank() int {
	switch r.state {
	case ps.Blocked:
		return 0
	case ps.Error:
		return 1
	case ps.Working:
		return 3
	case ps.Idle:
		return 4
	}
	return 2
}

// status is what a row says of its state, in a few words.
func (r sidebarRow) status() string {
	switch r.state {
	case ps.Blocked:
		return "Waiting for you"
	case ps.Error:
		return "Hit an error"
	case ps.Working:
		return "Working"
	case ps.Idle:
		return "Idle"
	}
	if r.unread {
		return "Finished, not seen"
	}
	return "Done"
}

// sidebarFeed gathers the rows for now. The panes of the shown machine are
// read directly, those of the others from their watchers.
func (a *App) sidebarFeed(now time.Time) sidebarFeed {
	var f sidebarFeed
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			t, p := t, p
			group, at := paneActivity(p, now)
			rec, reported := p.agentStatus()
			name, detail := p.baseLabel()
			if strings.TrimSpace(name) == "" {
				name = "Pane"
			}
			row := sidebarRow{
				id: fmt.Sprintf("feed:%s:%d", a.current, p.ID), title: name, detail: detail,
				at: at, machine: a.current,
				open: func() { a.goToPane(t, p) },
			}
			if reported && rec.Msg != "" {
				row.detail = rec.Msg
			}
			switch {
			case a.needsYou(p):
				if p.attention && p.attentionAt.After(row.at) {
					row.at = p.attentionAt
				}
				switch {
				case p.blocked():
					row.state, row.detail = ps.Blocked, waitingFor(rec)
				case reported && rec.State == ps.Error:
					row.state, row.unread = ps.Error, true
				default:
					row.state, row.unread = ps.Done, true
				}
				f.needs = append(f.needs, row)
			case group == activityWorking:
				row.state = ps.Working
			}
		}
	}
	ids := make([]string, 0, len(a.hosts))
	for id := range a.hosts {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		h := a.hosts[id]
		if id == a.current || h == nil {
			continue
		}
		switch h.state {
		case connReady, connConnecting, connFailed, connLost:
		default:
			continue
		}
		m := sidebarMachine{id: id, name: h.m.Name, state: h.state, err: h.err}
		if h.state == connReady {
			for _, in := range h.watch.sessions {
				if in.Exited {
					continue
				}
				rec, ok := urgentStatus(in.Status)
				row := a.sessionRow(h, in, rec, ok)
				_, unseen := h.watch.unseen[in.ID]
				if unseen && ok && (rec.State == ps.Done || rec.State == ps.Error) {
					row.unread = true
				}
				m.rows = append(m.rows, row)
				if !ok {
					continue
				}
				switch {
				case rec.State == ps.Blocked:
					m.needs++
					f.needs = append(f.needs, row)
				case row.unread:
					m.needs++
					f.needs = append(f.needs, row)
				case rec.State == ps.Working:
					m.working++
				}
			}
		}
		slices.SortStableFunc(m.rows, func(x, y sidebarRow) int {
			if c := cmp.Compare(x.needsRank(), y.needsRank()); c != 0 {
				return c
			}
			return strings.Compare(x.id, y.id)
		})
		f.machines = append(f.machines, m)
	}
	slices.SortStableFunc(f.needs, func(x, y sidebarRow) int {
		if c := cmp.Compare(x.needsRank(), y.needsRank()); c != 0 {
			return c
		}
		if c := y.at.Compare(x.at); c != 0 {
			return c
		}
		return strings.Compare(x.id, y.id)
	})
	return f
}

// sessionRow is the row of a session on a machine the window does not
// show; a click goes to its pane there. A session whose programs report
// nothing is Idle.
func (a *App) sessionRow(h *hostConn, in rex.SessionInfo, rec rex.ProgramStatus, reported bool) sidebarRow {
	title, detail, state := "", "", ps.Idle
	if reported {
		title, state = statusAgentName(in, rec), rec.State
		detail = rec.Msg
		if rec.State == ps.Blocked {
			detail = waitingFor(rec)
		}
		if detail == "" {
			detail = rec.Title
		}
	} else {
		title = programOf(in.Program).Name
		if title == "" {
			title = in.Program
		}
		if title == "" {
			title = in.Shell
		}
		if title == "" {
			title = "Pane"
		}
	}
	if dir := shortDirIn(in.Dir, h.hello.Host.Home); dir != "" {
		if detail != "" {
			detail += " · "
		}
		detail += dir
	}
	machine, sid := h.m.ID, in.ID
	return sidebarRow{
		id: "feed:" + machine + ":" + sid, title: title, detail: detail,
		state: state, at: rec.Updated, machine: machine, where: h.m.Name, program: in.Program,
		open: func() { a.openInboxItem(trayItem{machine: machine, sid: sid}) },
	}
}

// summary is the line under a machine's row.
func (m sidebarMachine) summary() string {
	switch m.state {
	case connConnecting:
		return "Connecting…"
	case connFailed:
		return "Failed · click to retry"
	case connLost:
		return "Lost · click to reconnect"
	}
	var parts []string
	if m.needs > 0 {
		parts = append(parts, fmt.Sprintf("%d need you", m.needs))
	}
	if m.working > 0 {
		parts = append(parts, fmt.Sprintf("%d working", m.working))
	}
	if len(parts) == 0 {
		return "Connected"
	}
	return strings.Join(parts, " · ")
}

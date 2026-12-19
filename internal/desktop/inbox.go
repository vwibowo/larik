package desktop

import (
	"slices"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// The inbox is what the tray lists: programs waiting on the user and
// results they have not looked at, on every machine Desktop is connected
// to. The machine the window shows tells it from its panes; the others,
// and every machine while the window is closed, from a watcher that asks
// their session servers.

type trayKind int

const (
	trayWaiting trayKind = iota // a program waits for the user
	trayUnread                  // a program finished or failed out of sight
)

// trayItem is a row of the tray's inbox.
type trayItem struct {
	machine     string // machine id
	machineName string
	sid         string
	kind        trayKind
	// title says who and what, as "Claude Code needs you"; detail what
	// for and where, as "needs permission · ~/larik".
	title, detail string
	at            time.Time
	// rec is the id of the program's record that made the row.
	rec string
}

// sessionWatch is what a machine's watcher knows of its sessions.
type sessionWatch struct {
	sessions map[string]rex.SessionInfo
	seeded   bool
	// unseen are the results that came while nobody looked, by session.
	unseen map[string]trayItem
}

// startWatch follows h's sessions for the inbox as long as its connection
// lasts, whether or not the window is open.
func (a *App) startWatch(h *hostConn) {
	if h.client == nil {
		return
	}
	a.teamConnected(h)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-h.client.Closed():
				return
			case <-tick.C:
			}
			infos, err := h.client.List()
			if err != nil {
				continue
			}
			a.onMain(func() {
				if a.hosts[h.m.ID] == h && h.state == connReady {
					a.noteSessions(h, infos)
				}
			})
		}
	}()
}

// windowShows tells that the open window shows machine id: its panes then
// tell what needs the user there.
func (a *App) windowShows(id string) bool { return a.win != nil && a.current == id }

// noteSessions takes what h's server said of its sessions: new waits and
// results on a machine no window shows go to the inbox and are notified.
func (a *App) noteSessions(h *hostConn, infos []rex.SessionInfo) {
	w := &h.watch
	if w.unseen == nil {
		w.unseen = map[string]trayItem{}
	}
	next := make(map[string]rex.SessionInfo, len(infos))
	for _, in := range infos {
		next[in.ID] = in
	}
	shown := a.windowShows(h.m.ID)
	if w.seeded && !shown {
		for _, in := range infos {
			a.noteSessionStatus(h, w.sessions[in.ID], in)
		}
	}
	for sid := range w.unseen {
		in, ok := next[sid]
		if !ok {
			delete(w.unseen, sid)
			continue
		}
		// The program at work again has moved on from its result; others
		// in the session, as the wrapper of a run, say nothing of it.
		it := w.unseen[sid]
		for _, rec := range in.Status {
			if rec.ID == it.rec && (rec.State == ps.Working || rec.State == ps.Blocked) {
				delete(w.unseen, sid)
			}
		}
	}
	w.sessions, w.seeded = next, true
	a.syncTray()
}

// noteSessionStatus notifies what a session's records newly say, as
// noteStatus does for a pane.
func (a *App) noteSessionStatus(h *hostConn, was, in rex.SessionInfo) {
	prev := make(map[string]rex.ProgramStatus, len(was.Status))
	for _, r := range was.Status {
		prev[r.ID] = r
	}
	for _, rec := range in.Status {
		old, had := prev[rec.ID]
		if had && old.State == rec.State && old.Kind == rec.Kind && old.Msg == rec.Msg && old.Title == rec.Title {
			continue
		}
		switch rec.State {
		case ps.Done, ps.Error:
			title, detail := sessionNote(in, rec, h.hello.Host.Home)
			h.watch.unseen[in.ID] = trayItem{machine: h.m.ID, machineName: h.m.Name, sid: in.ID, kind: trayUnread, title: title, detail: detail, at: time.Now(), rec: rec.ID}
		case ps.Blocked:
		default:
			continue
		}
		title, body := sessionNote(in, rec, h.hello.Host.Home)
		if h.m.remote() {
			title += " on " + h.m.Name
		}
		a.pushPane(h.m.ID, in.ID, title, body, string(rec.State), false, in.LastInput)
		if a.shouldNotifySession(in, rec) {
			showNotification(title, body)
		}
	}
}

// shouldNotifySession applies the notification setting to a session no
// window shows.
func (a *App) shouldNotifySession(in rex.SessionInfo, rec rex.ProgramStatus) bool {
	if prefs.AgentNotify == agentNotifyOff {
		return false
	}
	if rec.State != ps.Blocked && !in.LastInput.IsZero() && time.Since(in.LastInput) < 8*time.Second {
		return false
	}
	return true
}

// handOff gives the panes the window restored on h's machine the results
// that came while nobody looked, so that they show and count as unread.
func (a *App) handOff(h *hostConn) {
	if h == nil || len(h.watch.unseen) == 0 {
		return
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if it, ok := h.watch.unseen[p.SID]; ok && p.SID != "" {
				p.attention, p.attentionAt = true, it.at
				delete(h.watch.unseen, p.SID)
			}
		}
	}
	a.syncTray()
}

// inbox lists what needs the user on every machine, waiting programs
// first, the latest first, and counts the programs at work.
func (a *App) inbox() (items []trayItem, working int) {
	for id, h := range a.hosts {
		if h.state != connReady {
			continue
		}
		if a.win != nil && a.current == id {
			for _, t := range a.tabs {
				for _, p := range t.panes() {
					if g, _ := paneActivity(p, time.Now()); g == activityWorking {
						working++
					}
					if !a.needsYou(p) {
						continue
					}
					it := trayItem{machine: id, machineName: h.m.Name, sid: p.SID, at: p.attentionAt}
					name, where := p.baseLabel()
					rec, reported := p.agentStatus()
					switch {
					case p.blocked():
						it.kind = trayWaiting
						it.at = rec.Updated
						it.title, it.detail = agentNote(p, rec)
					case reported && (rec.State == ps.Done || rec.State == ps.Error):
						it.kind = trayUnread
						it.title, it.detail = agentNote(p, rec)
					default:
						it.kind = trayUnread
						it.title, it.detail = name, where
					}
					items = append(items, it)
				}
			}
			continue
		}
		for _, in := range h.watch.sessions {
			rec, ok := urgentStatus(in.Status)
			if !ok || in.Exited {
				continue
			}
			switch rec.State {
			case ps.Working:
				working++
			case ps.Blocked:
				title, detail := sessionNote(in, rec, h.hello.Host.Home)
				items = append(items, trayItem{machine: id, machineName: h.m.Name, sid: in.ID, kind: trayWaiting, title: title, detail: detail, at: rec.Updated})
			}
		}
		for _, it := range h.watch.unseen {
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(x, y trayItem) int {
		if x.kind != y.kind {
			return int(x.kind) - int(y.kind)
		}
		if c := y.at.Compare(x.at); c != 0 {
			return c
		}
		if x.machine != y.machine {
			if x.machine < y.machine {
				return -1
			}
			return 1
		}
		if x.sid < y.sid {
			return -1
		}
		if x.sid > y.sid {
			return 1
		}
		return 0
	})
	return items, working
}

// openInboxItem shows the pane of an inbox row: the window opens, on the
// row's machine, at that pane, which counts as seen.
func (a *App) openInboxItem(it trayItem) {
	if h := a.hosts[it.machine]; h != nil {
		delete(h.watch.unseen, it.sid)
	}
	a.pendingJump = &trayItem{machine: it.machine, sid: it.sid}
	if a.win == nil {
		a.current = it.machine
		a.open()
		return
	}
	if a.current != it.machine {
		a.switchMachine(it.machine)
		return
	}
	a.jumpPending()
}

// jumpPending goes to the pane an inbox row asked for, once the window
// shows its machine.
func (a *App) jumpPending() {
	j := a.pendingJump
	if j == nil || j.machine != a.current {
		return
	}
	a.pendingJump = nil
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.SID == j.sid && j.sid != "" {
				a.goToPane(t, p)
				if a.win != nil {
					a.win.Show()
					a.win.Focus()
				}
				return
			}
		}
	}
}

package desktop

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// What Desktop shows of an agent comes from OSC 7501 records the session
// server keeps (see rex.ProgramStatus): a program says whether it works,
// waits for you, or is done, and Desktop turns that into a ring, a dot and
// a notification. Programs that don't report still ring the bell or ask
// for a notification (OSC 9, 777), which marks the pane the same way.

// Notification settings of Settings > Agents.
const (
	agentNotifyInactive = ""       // when the window is not the one in front (default)
	agentNotifyAlways   = "always" // whenever the pane is out of sight
	agentNotifyOff      = "off"
)

// Limits on how many records a pane's own terminal keeps for a server that
// doesn't track them, as the server does.
const maxLocalStatus = 16

// statusRank orders what a pane shows when programs in it report several
// things: waiting for you first, then a failure, then work, then a result.
func statusRank(s ps.State) int {
	switch s {
	case ps.Blocked:
		return 5
	case ps.Error:
		return 4
	case ps.Working:
		return 3
	case ps.Done:
		return 2
	case ps.Idle:
		return 1
	}
	return 0
}

// urgentStatus is the record a pane shows: the highest rank, the newest of
// those.
func urgentStatus(recs []rex.ProgramStatus) (rex.ProgramStatus, bool) {
	var best rex.ProgramStatus
	found := false
	for _, r := range recs {
		if !found || statusRank(r.State) > statusRank(best.State) ||
			statusRank(r.State) == statusRank(best.State) && r.Updated.After(best.Updated) {
			best, found = r, true
		}
	}
	return best, found
}

// agentStatus is what the programs in the pane say they are doing.
func (p *Pane) agentStatus() (rex.ProgramStatus, bool) { return urgentStatus(p.statuses) }

// blocked tells that a program in the pane waits for the user.
func (p *Pane) blocked() bool {
	r, ok := p.agentStatus()
	return ok && r.State == ps.Blocked
}

// agentWorking tells that a program in the pane reports work in progress.
func (p *Pane) agentWorking() bool {
	r, ok := p.agentStatus()
	return ok && r.State == ps.Working
}

// waitingText is what a blocked pane waits for, in a line.
func (p *Pane) waitingText() string {
	r, ok := p.agentStatus()
	if !ok {
		return ""
	}
	return waitingFor(r)
}

// waitingFor is what a blocked program waits for, in a line.
func waitingFor(r rex.ProgramStatus) string {
	if r.State != ps.Blocked {
		return ""
	}
	if r.Msg != "" {
		return r.Msg
	}
	switch r.Kind {
	case ps.Question:
		return "has a question for you"
	case ps.Auth:
		return "needs you to sign in"
	}
	return "is waiting for you"
}

// localStatusList is the records the pane's own terminal saw, for servers
// that don't keep them.
func (p *Pane) localStatusList() []rex.ProgramStatus {
	out := make([]rex.ProgramStatus, 0, len(p.localStatus))
	for _, r := range p.localStatus {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b rex.ProgramStatus) int {
		if c := a.Updated.Compare(b.Updated); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// localStatusPayload takes an OSC 7501 sequence the pane's terminal saw. A
// server that tracks records has them already, and the pane follows it.
func (a *App) localStatusPayload(p *Pane, payload string) {
	rec, clear, ok := rex.ParseStatus(payload, time.Now())
	if !ok {
		return
	}
	if clear {
		delete(p.localStatus, rec.ID)
	} else {
		if p.localStatus == nil {
			p.localStatus = map[string]rex.ProgramStatus{}
		}
		if _, known := p.localStatus[rec.ID]; known || len(p.localStatus) < maxLocalStatus {
			p.localStatus[rec.ID] = rec
		}
	}
	a.followLocalStatus(p)
}

// localStatusEnd forgets what a program said it was doing once the shell
// is back at its prompt (live records only) or the screen reset (all).
func (a *App) localStatusEnd(p *Pane, all bool) {
	for id, r := range p.localStatus {
		if all || r.State.Live() {
			delete(p.localStatus, id)
		}
	}
	a.followLocalStatus(p)
}

func (a *App) followLocalStatus(p *Pane) {
	if p.info.StatusTracked || p.closed {
		return
	}
	a.setStatuses(p, p.localStatusList())
}

// setStatuses takes the records a pane now has and raises what changed.
func (a *App) setStatuses(p *Pane, next []rex.ProgramStatus) {
	old, seeded := p.statuses, p.statusSeeded
	p.statuses, p.statusSeeded = next, true
	if !seeded || p.Tab == nil {
		return // what was there when Desktop first looked is not news
	}
	a.noteStatus(p, old, next)
}

// noteStatus marks the pane and notifies for what the records newly say: a
// program that now waits, or has finished or failed.
func (a *App) noteStatus(p *Pane, old, next []rex.ProgramStatus) {
	prev := make(map[string]rex.ProgramStatus, len(old))
	for _, r := range old {
		prev[r.ID] = r
	}
	for _, rec := range next {
		was, had := prev[rec.ID]
		if had && was.State == rec.State && was.Kind == rec.Kind && was.Msg == rec.Msg && was.Title == rec.Title {
			continue // the program said it again
		}
		switch rec.State {
		case ps.Blocked, ps.Done, ps.Error:
			a.alert(p, rec)
			a.queueReport(p, rec)
		}
	}
}

// inView tells that the user is looking at the pane now.
func (a *App) inView(p *Pane) bool {
	t := p.Tab
	if t == nil || !a.focusedWin {
		return false
	}
	return a.tab() == t && t.Focus == p
}

// alert marks a pane that has something for the user, unless they are
// looking at it, and tells them when they are not.
func (a *App) alert(p *Pane, rec rex.ProgramStatus) {
	seen := a.inView(p)
	if !seen {
		p.attention = true
		p.attentionAt = time.Now()
	}
	title, body := agentNote(p, rec)
	// Paired phones have their own rule: the person may have walked away
	// from a window that still has focus.
	a.pushPane(a.current, p.SID, title, body, string(rec.State), seen, p.info.LastInput)
	if !a.shouldNotify(p, rec, seen) {
		return
	}
	showNotification(title, body)
}

// showNotification posts a system notification; tests replace it.
var showNotification = func(title, body string) {
	mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body}).Show()
}

// shouldNotify applies the notification setting. A result the user asked
// for a moment ago is not worth a banner; a program that waits always is.
func (a *App) shouldNotify(p *Pane, rec rex.ProgramStatus, seen bool) bool {
	switch prefs.AgentNotify {
	case agentNotifyOff:
		return false
	case agentNotifyAlways:
		if seen {
			return false
		}
	default:
		if a.focusedWin {
			return false
		}
	}
	if rec.State != ps.Blocked && !p.info.LastInput.IsZero() && time.Since(p.info.LastInput) < 8*time.Second {
		return false
	}
	return true
}

// agentName is what to call the program that reported.
func agentName(p *Pane, rec rex.ProgramStatus) string { return statusAgentName(p.info, rec) }

// statusAgentName is what to call the program of a session that reported.
func statusAgentName(info rex.SessionInfo, rec rex.ProgramStatus) string {
	if rec.App != "" {
		if n := programOf(rec.App).Name; n != "" && n != rec.App {
			return n
		}
		return strings.ToUpper(rec.App[:1]) + rec.App[1:]
	}
	if n := programOf(info.Program).Name; n != "" && !programOf(info.Program).Shell {
		return n
	}
	return "An agent"
}

// agentNote is a notification's title and text for a record.
func agentNote(p *Pane, rec rex.ProgramStatus) (title, body string) {
	return sessionNote(p.info, rec, homeDir())
}

// sessionNote is a notification's title and text for a record of a
// session, on a machine whose home is home.
func sessionNote(info rex.SessionInfo, rec rex.ProgramStatus, home string) (title, body string) {
	name := statusAgentName(info, rec)
	switch rec.State {
	case ps.Blocked:
		title, body = name+" needs you", waitingFor(rec)
	case ps.Error:
		title, body = name+" hit an error", rec.Msg
	default:
		title, body = name+" finished", rec.Msg
	}
	if body == "" && rec.Title != "" {
		body = rec.Title
	}
	if dir := shortDirIn(info.Dir, home); dir != "" {
		if body != "" {
			body += " · "
		}
		body += dir
	}
	return title, body
}

// needsYou tells that a pane has something for the user: it waits for
// them, or finished out of sight.
func (a *App) needsYou(p *Pane) bool {
	if p.attention {
		return true
	}
	return p.blocked() && !a.inView(p)
}

// attentionCount is how many panes need the user, for the badge on the
// application's icon.
func (a *App) attentionCount() int {
	n := a.teamNeedsYou()
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if a.needsYou(p) {
				n++
			}
		}
	}
	return n
}

// syncBadge shows the count of panes that need the user on the Dock icon.
func (a *App) syncBadge() {
	a.syncTray()
	n := a.attentionCount()
	if n == a.badge || a.win == nil {
		return
	}
	a.badge = n
	mygo.App.SetBadgeCount(n)
}

// latestUnread is the pane that most recently asked for the user, a
// waiting one first: the one that holds a program back.
func (a *App) latestUnread() (*Tab, *Pane) {
	var bestTab *Tab
	var best *Pane
	better := func(p *Pane) bool {
		if best == nil {
			return true
		}
		if p.blocked() != best.blocked() {
			return p.blocked()
		}
		return p.attentionAt.After(best.attentionAt)
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if a.needsYou(p) && better(p) {
				bestTab, best = t, p
			}
		}
	}
	return bestTab, best
}

// jumpToLatestUnread goes to the pane that most recently asked for the user.
func (a *App) jumpToLatestUnread() {
	if t, p := a.latestUnread(); p != nil {
		a.goToPane(t, p)
	}
}

package desktop

import (
	"errors"
	"sync"
	"time"
)

// Desktop keeps a short log of what changes in its panes, for agents and
// scripts that follow it (`larik desktop control events`) rather than ask
// over and over. The log is built by comparing the panes with what they
// were the last time it looked, every time the window hears from the
// session server, so no path that opens, closes or changes a pane can
// slip past it.

// maxEvents is how many events the log keeps.
const maxEvents = 1024

// Limits on how long an events request waits for one.
const (
	defaultEventsWait = 30 * time.Second
	maxEventsWait     = 60 * time.Second
)

// controlEvent is an entry of the log.
type controlEvent struct {
	Seq  int64     `json:"seq"`
	Time time.Time `json:"time"`
	// Type is pane.opened, pane.closed, pane.kind (an empty pane became a
	// terminal, a browser…), pane.status, pane.attention, pane.program,
	// focus, or gap (events were missed).
	Type string `json:"type"`
	Tab  int    `json:"tab,omitempty"`
	Pane int    `json:"pane,omitempty"`
	Kind string `json:"kind,omitempty"`
	// Reason is why a pane closed: user, exit or control.
	Reason    string            `json:"reason,omitempty"`
	Program   string            `json:"program,omitempty"`
	Status    *controlledStatus `json:"status,omitempty"`
	Attention *bool             `json:"attention,omitempty"`
}

// eventLog is the log. Its lock lets requests wait off the window's
// thread.
type eventLog struct {
	mu   sync.Mutex
	seq  int64
	ring []controlEvent
	// wake closes when an event is added.
	wake chan struct{}
	// last is the panes as the log last saw them; focus the pane in front.
	last  map[int]paneSeen
	focus int
}

// paneSeen is what the log compares of a pane.
type paneSeen struct {
	tab       int
	kind      string
	state     string
	status    *controlledStatus
	attention bool
	program   string
}

func (l *eventLog) add(e controlEvent) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seq++
	e.Seq = l.seq
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	l.ring = append(l.ring, e)
	if len(l.ring) > maxEvents {
		l.ring = append(l.ring[:0], l.ring[len(l.ring)-maxEvents:]...)
	}
	if l.wake != nil {
		close(l.wake)
		l.wake = nil
	}
}

// after returns the events after seq, those of a pane when pane is set,
// with a gap event first when some were dropped since; the seq to ask
// after next time; and a channel that closes when another event comes.
func (l *eventLog) after(seq int64, pane int) (events []controlEvent, next int64, wake <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ring) > 0 && seq < l.ring[0].Seq-1 {
		events = append(events, controlEvent{Seq: l.ring[0].Seq - 1, Time: l.ring[0].Time, Type: "gap"})
	}
	for _, e := range l.ring {
		if e.Seq > seq && (pane == 0 || e.Pane == pane) {
			events = append(events, e)
		}
	}
	if l.wake == nil {
		l.wake = make(chan struct{})
	}
	return events, max(l.seq, seq), l.wake
}

// wait returns the events after seq as soon as there are any, or none when
// the time is up, and the seq to ask after next. A negative seq starts at
// the end of the log: what happens from now.
func (l *eventLog) wait(seq int64, pane int, timeout time.Duration) ([]controlEvent, int64) {
	l.mu.Lock()
	if seq < 0 || seq > l.seq {
		seq = l.seq
	}
	l.mu.Unlock()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		events, next, wake := l.after(seq, pane)
		if len(events) > 0 {
			return events, next
		}
		// Events of other panes are passed over.
		seq = next
		select {
		case <-wake:
		case <-deadline.C:
			return nil, seq
		}
	}
}

// syncEvents compares the panes with what the log last saw of them and
// logs what changed. The first look only takes note.
func (a *App) syncEvents() {
	l := &a.events
	now := map[int]paneSeen{}
	focus := 0
	if t := a.tab(); t != nil && t.Focus != nil {
		focus = t.Focus.ID
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			seen := paneSeen{tab: t.ID, kind: paneKind(p), attention: a.needsYou(p)}
			if rec, ok := p.agentStatus(); ok {
				seen.state, seen.status = string(rec.State), controlStatusOf(rec)
			}
			if p.terminalState() != nil && !p.info.Idle {
				seen.program = p.info.Program
			}
			now[p.ID] = seen
		}
	}
	l.mu.Lock()
	first, last, lastFocus := l.last == nil, l.last, l.focus
	l.last, l.focus = now, focus
	l.mu.Unlock()
	if first {
		return
	}
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			seen := now[p.ID]
			was, ok := last[p.ID]
			ev := controlEvent{Tab: seen.tab, Pane: p.ID, Kind: seen.kind}
			if !ok {
				ev.Type, ev.Status, ev.Program = "pane.opened", seen.status, seen.program
				l.add(ev)
				continue
			}
			if seen.kind != was.kind {
				ev.Type = "pane.kind"
				l.add(ev)
			}
			if seen.state != was.state {
				ev.Type, ev.Status = "pane.status", seen.status
				if ev.Status == nil {
					ev.Status = &controlledStatus{State: "idle"}
				}
				l.add(ev)
				ev.Status = nil
			}
			if seen.program != was.program {
				ev.Type, ev.Program = "pane.program", seen.program
				l.add(ev)
				ev.Program = ""
			}
			if seen.attention != was.attention {
				attention := seen.attention
				ev.Type, ev.Attention = "pane.attention", &attention
				l.add(ev)
			}
		}
	}
	for id, was := range last {
		if _, ok := now[id]; !ok {
			reason := a.closeReasons[id]
			delete(a.closeReasons, id)
			l.add(controlEvent{Type: "pane.closed", Tab: was.tab, Pane: id, Kind: was.kind, Reason: reason.String()})
		}
	}
	if focus != lastFocus && focus != 0 {
		tab := 0
		if t := a.tab(); t != nil {
			tab = t.ID
		}
		l.add(controlEvent{Type: "focus", Tab: tab, Pane: focus})
	}
}

// noteClose remembers why a pane closes, for its pane.closed event. A
// pane that opened since the log last looked is logged first, so one that
// opens and closes between two looks still has both events.
func (a *App) noteClose(p *Pane, why closeReason) {
	a.events.mu.Lock()
	_, seen := a.events.last[p.ID]
	looked := a.events.last != nil
	a.events.mu.Unlock()
	if looked && !seen {
		a.syncEvents()
	}
	if a.closeReasons == nil {
		a.closeReasons = map[int]closeReason{}
	}
	a.closeReasons[p.ID] = why
}

// controlEvents answers an events request: it waits off the window's
// thread, for up to the request's timeout.
func (a *App) controlEvents(request controlRequest) controlResponse {
	timeout := defaultEventsWait
	if request.Timeout < 0 {
		return controlError(errors.New("--timeout must not be negative"))
	}
	if request.Timeout > 0 {
		timeout = min(time.Duration(request.Timeout)*time.Second, maxEventsWait)
	}
	events, next := a.events.wait(request.Since, request.Pane, timeout)
	if events == nil {
		events = []controlEvent{}
	}
	return controlResponse{Data: map[string]any{"events": events, "next": next}}
}

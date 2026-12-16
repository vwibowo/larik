package desktop

import (
	"testing"
	"time"

	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

func TestEventLogWaitsAndFilters(t *testing.T) {
	var l eventLog
	l.add(controlEvent{Type: "focus", Pane: 1})

	// From now: what was there is not news, and nothing comes in time.
	events, next := l.wait(-1, 0, 20*time.Millisecond)
	if len(events) != 0 || next != 1 {
		t.Fatalf("from now: %+v next=%d", events, next)
	}
	// From the start: everything kept.
	if events, _ := l.wait(0, 0, time.Millisecond); len(events) != 1 || events[0].Seq != 1 {
		t.Fatalf("from start: %+v", events)
	}

	// A waiter wakes when an event comes, and a pane filter passes over
	// the others.
	got := make(chan []controlEvent, 1)
	go func() {
		events, _ := l.wait(next, 2, 5*time.Second)
		got <- events
	}()
	time.Sleep(20 * time.Millisecond)
	l.add(controlEvent{Type: "pane.status", Pane: 3})
	l.add(controlEvent{Type: "pane.status", Pane: 2})
	select {
	case events := <-got:
		if len(events) != 1 || events[0].Pane != 2 || events[0].Seq != 3 {
			t.Fatalf("woke with %+v", events)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter did not wake")
	}

	// Asking after events that fell off the log says so.
	for range maxEvents + 5 {
		l.add(controlEvent{Type: "focus"})
	}
	events, next = l.wait(1, 0, time.Millisecond)
	if events[0].Type != "gap" || len(events) != maxEvents+1 || next != int64(maxEvents+8) {
		t.Fatalf("first %+v, %d events, next %d", events[0], len(events), next)
	}
}

func TestSyncEventsLogsWhatChanged(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{focusedWin: true}
	a.newTab(t.TempDir())
	first := a.tab().Focus
	a.syncEvents() // the first look only takes note
	if _, next, _ := a.events.after(0, 0); next != 0 {
		t.Fatalf("first look logged %d events", next)
	}

	a.split(false)
	second := a.tab().Focus
	second.empty, second.instance, second.SID = false, &terminalplugin.State{}, "s2"
	second.info = rex.SessionInfo{Program: "claude"}
	second.statuses = []rex.ProgramStatus{{ID: "x", App: "claude", State: ps.Blocked, Kind: ps.Permission, Msg: "needs you"}}
	a.syncEvents()
	types := func() map[string]controlEvent {
		events, _, _ := a.events.after(0, 0)
		m := map[string]controlEvent{}
		for _, e := range events {
			m[e.Type] = e
		}
		return m
	}
	got := types()
	if e := got["pane.opened"]; e.Pane != second.ID || e.Kind != "terminal" || e.Status == nil || e.Status.State != "blocked" || e.Program != "claude" {
		t.Errorf("pane.opened = %+v", e)
	}
	if e := got["focus"]; e.Pane != second.ID {
		t.Errorf("focus = %+v", e)
	}

	// Its status and its attention change, then the user closes it.
	a.tab().setFocus(first)
	second.statuses = []rex.ProgramStatus{{ID: "x", App: "claude", State: ps.Done}}
	second.attention = true
	a.syncEvents()
	got = types()
	if e := got["pane.status"]; e.Pane != second.ID || e.Status.State != "done" {
		t.Errorf("pane.status = %+v", e)
	}
	if e := got["pane.attention"]; e.Pane != second.ID || e.Attention == nil || !*e.Attention {
		t.Errorf("pane.attention = %+v", e)
	}
	second.SID = "" // no server to end it in
	a.closePane(second, closeUser)
	a.syncEvents()
	if e := types()["pane.closed"]; e.Pane != second.ID || e.Reason != "user" || e.Kind != "terminal" {
		t.Errorf("pane.closed = %+v", e)
	}
	if len(a.closeReasons) != 0 {
		t.Error("close reasons kept after they were logged")
	}
}

// A pane that opens and closes between two looks still has both events.
func TestSyncEventsKeepsQuickPanes(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{focusedWin: true}
	a.newTab(t.TempDir())
	a.syncEvents()
	a.split(true)
	quick := a.tab().Focus
	a.closePane(quick, closeUser)
	a.syncEvents()
	events, _, _ := a.events.after(0, quick.ID)
	var types []string
	for _, e := range events {
		if e.Type != "focus" {
			types = append(types, e.Type+"/"+e.Reason)
		}
	}
	if len(types) != 2 || types[0] != "pane.opened/" || types[1] != "pane.closed/user" {
		t.Fatalf("events of the quick pane = %v", types)
	}
}

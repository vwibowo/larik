package tui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// fakeTerm records the reports the interface asks for, one line each.
type fakeTerm struct{ sent []string }

func (f *fakeTerm) Status(state, kind, msg string) string {
	f.sent = append(f.sent, strings.Join(strings.Fields("status "+state+" "+kind+" "+msg), " "))
	return "S"
}
func (f *fakeTerm) Resume() string            { f.sent = append(f.sent, "resume"); return "R" }
func (f *fakeTerm) Quit(byPerson bool) string { return "" }

func (f *fakeTerm) take() []string { s := f.sent; f.sent = nil; return s }

func TestTerminalReportsFollowTheTurn(t *testing.T) {
	m, ch, pr := newTestModel(t)
	ft := &fakeTerm{}
	m.opt.Term = ft
	m.Update(tea.FocusMsg{})
	if got := strings.Join(ft.take(), "|"); got != "status idle|resume" {
		t.Fatalf("at start: %q", got)
	}
	m.Update(tea.FocusMsg{})
	if got := ft.take(); len(got) != 0 {
		t.Fatalf("nothing changed, yet sent %q", got)
	}
	typeEnter(m, "hi")
	if got := ft.take(); len(got) != 1 || !strings.HasPrefix(got[0], "status working") {
		t.Fatalf("turn start: %q", got)
	}
	reply := make(chan bool, 1)
	m.Update(permissionMsg{desc: "rm -rf\nbuild", reply: reply})
	if got := strings.Join(ft.take(), "|"); got != "status blocked permission wants to run: rm -rf build" {
		t.Fatalf("permission: %q", got)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}) // allow
	if !<-reply {
		t.Fatal("not allowed")
	}
	if got := ft.take(); len(got) != 1 || !strings.HasPrefix(got[0], "status working") {
		t.Fatalf("after the answer: %q", got)
	}
	close(pr.release)
	m.Update(waitFor[doneMsg](t, ch))
	// The session now has a conversation, so its resume command changes.
	if got := strings.Join(ft.take(), "|"); got != "status done reply ready|resume" {
		t.Fatalf("turn end: %q", got)
	}
	m.Update(tea.FocusMsg{}) // the person looked
	if got := strings.Join(ft.take(), "|"); got != "status idle" {
		t.Fatalf("after focus: %q", got)
	}
	m.running = true
	m.Update(doneMsg{errors.New("boom")})
	if got := strings.Join(ft.take(), "|"); got != "status working|status error boom" && got != "status error boom" {
		t.Fatalf("failed turn: %q", got)
	}
}

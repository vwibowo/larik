package desktop

import (
	"strings"
	"testing"

	databasepane "larik/internal/desktop/plugins/database"
	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
)

// stubAskClose answers the close question with ok and dontAsk, and keeps
// the questions asked.
func stubAskClose(t *testing.T, ok, dontAsk bool) *[]closeQuestion {
	t.Helper()
	var asked []closeQuestion
	old := askClose
	askClose = func(_ *App, q closeQuestion, then func(bool, bool)) {
		asked = append(asked, q)
		then(ok, dontAsk)
	}
	t.Cleanup(func() { askClose = old })
	return &asked
}

// busyTab is a tab of two terminal panes, the second running program.
func busyTab(t *testing.T, program string) (*App, []*Pane) {
	t.Helper()
	a, ps := moveTestApp(t)
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	ps = ps[:2]
	a.closePane(a.tab().panes()[2], closeExit)
	for i, p := range ps {
		p.empty, p.instance, p.SID = false, &terminalplugin.State{}, "s"+string(rune('1'+i))
		p.info = rex.SessionInfo{Program: "zsh", Idle: true}
	}
	if program != "" {
		ps[1].info = rex.SessionInfo{Program: program}
	}
	return a, ps
}

func TestCloseAsksOnlyWhenProgramsRun(t *testing.T) {
	asked := stubAskClose(t, false, false)
	a, ps := busyTab(t, "claude")

	// An idle shell closes at once.
	a.tab().setFocus(ps[0])
	cmdClosePane.Run(a)
	if !ps[0].closed || len(*asked) != 0 {
		t.Fatalf("idle shell: closed %v, asked %d", ps[0].closed, len(*asked))
	}
	// A running program asks, and Cancel keeps the pane.
	cmdClosePane.Run(a)
	if ps[1].closed || len(*asked) != 1 || !strings.Contains((*asked)[0].detail, "claude is still running") {
		t.Fatalf("busy pane: closed %v, asked %v", ps[1].closed, *asked)
	}
	// Close, with Don't ask again, closes it and turns the question off.
	stubAskClose(t, true, true)
	cmdCloseTab.Run(a)
	if !ps[1].closed || !prefs.CloseNoConfirm {
		t.Fatalf("Close and don't ask: closed %v, setting %v", ps[1].closed, prefs.CloseNoConfirm)
	}
}

func TestCloseTabsAsksOnce(t *testing.T) {
	asked := stubAskClose(t, true, false)
	a, ps := busyTab(t, "npm")
	ps[0].info = rex.SessionInfo{Program: "claude"}
	first := a.tab()
	second := a.newTab(t.TempDir())
	a.requestCloseTabs([]*Tab{first, second})
	if len(*asked) != 1 || (*asked)[0].message != "Close 2 tabs?" || !strings.Contains((*asked)[0].detail, "claude and npm are still running") {
		t.Fatalf("asked %+v", *asked)
	}
	if len(a.tabs) != 0 {
		t.Fatalf("%d tabs left", len(a.tabs))
	}
}

func TestCloseQuestionNamesUndoClose(t *testing.T) {
	prefs = defaultSettings()
	q := closeQuestionFor("this pane", []string{"claude", "npm", "ssh"})
	if !strings.HasPrefix(q.detail, "claude, npm and ssh are still running") || !strings.Contains(q.detail, "Reopen Closed Pane") {
		t.Fatalf("detail %q", q.detail)
	}
	prefs.UndoCloseSeconds = 0
	if q := closeQuestionFor("this pane", []string{"claude"}); q.detail != "claude is still running there and will be stopped." {
		t.Fatalf("detail without Undo Close %q", q.detail)
	}
}

func TestUncommittedDatabaseEditsAskBeforeClosingAndQuitting(t *testing.T) {
	a, ps := busyTab(t, "")
	d := databasepane.NewState()
	defer d.Close()
	d.Edits.AddRow(0)
	ps[1].instance = d

	// Closing the pane asks even with the programs question turned off.
	prefs.CloseNoConfirm = true
	t.Cleanup(func() { prefs.CloseNoConfirm = false })
	asked := stubAskClose(t, false, false)
	a.requestClosePane(ps[1])
	if ps[1].closed || len(*asked) != 1 || (*asked)[0].button != "Discard" || !(*asked)[0].noDontAsk {
		t.Fatalf("pane close: closed %v, asked %+v", ps[1].closed, *asked)
	}

	// Quitting asks once; "Discard and Quit" quits again with the answer kept.
	prevented, proceeded := 0, 0
	if a.guardDatabaseEdits("Discard and Quit", func() { prevented++ }, func() { proceeded++ }) || prevented != 1 || proceeded != 0 {
		t.Fatalf("cancelled quit went ahead: prevented %d proceeded %d", prevented, proceeded)
	}
	stubAskClose(t, true, false)
	if a.guardDatabaseEdits("Discard and Quit", func() { prevented++ }, func() { proceeded++ }) || proceeded != 1 || !a.editsDiscardOK {
		t.Fatalf("discard: proceeded %d ok %v", proceeded, a.editsDiscardOK)
	}
	if !a.guardDatabaseEdits("Discard and Close", func() { prevented++ }, func() {}) {
		t.Fatal("window close asked again after the quit was confirmed")
	}
}

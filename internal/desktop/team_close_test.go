package desktop

import (
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"larik/internal/desktop/team"
)

func TestTeamWorkSaysWhatIsLeft(t *testing.T) {
	for w, want := range map[teamWork]string{
		{running: 1}:                        "1 task is running",
		{queued: 3}:                         "3 tasks are queued",
		{running: 2, queued: 3, waiting: 1}: "2 tasks are running, 3 are queued and 1 needs you",
		{running: 1, waiting: 2}:            "1 task is running and 2 need you",
		{}:                                  "",
	} {
		if got := w.String(); got != want {
			t.Errorf("%+v = %q, want %q", w, got, want)
		}
	}
}

// workspaceApp has a terminal tab and a Workspace tab, and a queued task.
func workspaceApp(t *testing.T) (*App, *Tab) {
	t.Helper()
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{team: testTeam(t)}
	a.newTab(t.TempDir())
	a.openWorkspace()
	tab, _ := a.workspaceTab()
	if _, err := a.team.Add(team.NewTask{Title: "Plan", Role: "planner", Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	return a, tab
}

func TestClosingTheWorkspaceAsksWhileTheTeamWorks(t *testing.T) {
	a, tab := workspaceApp(t)
	asked := stubAskClose(t, false, false)
	a.requestCloseTabs([]*Tab{tab})
	if len(*asked) != 1 || (*asked)[0].message != "Close the Workspace?" || !strings.Contains((*asked)[0].detail, "1 task is queued") {
		t.Fatalf("asked %+v", *asked)
	}
	if !strings.Contains((*asked)[0].detail, "keep going in the background") {
		t.Errorf("the question doesn't say the work goes on: %q", (*asked)[0].detail)
	}
	if w, _ := a.workspaceTab(); w != tab {
		t.Fatal("the Workspace closed although the user canceled")
	}
	stubAskClose(t, true, true)
	a.requestCloseTabs([]*Tab{tab})
	if w, _ := a.workspaceTab(); w != nil {
		t.Fatal("the Workspace stayed open although the user agreed")
	}
	if !prefs.TeamNoConfirm {
		t.Fatal("Don't ask again was not kept")
	}
	// The work itself went on.
	if n := a.team.Board().Counts()[team.Open]; n != 1 {
		t.Fatalf("closing the board touched the tasks: %d open", n)
	}
}

func TestClosingAnIdleWorkspaceDoesNotAsk(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{team: testTeam(t)}
	a.newTab(t.TempDir())
	a.openWorkspace()
	tab, _ := a.workspaceTab()
	asked := stubAskClose(t, false, false)
	a.requestCloseTabs([]*Tab{tab})
	if len(*asked) != 0 {
		t.Fatalf("asked %+v with nothing to do", *asked)
	}
	if w, _ := a.workspaceTab(); w != nil {
		t.Fatal("the idle Workspace did not close")
	}
}

func TestClosingAWorkerPaneDoesNotWarnOfStopping(t *testing.T) {
	a, ps := busyTab(t, "claude")
	a.team = testTeam(t)
	a.team.SetRunner(&stubRunner{})
	if _, err := a.team.Add(team.NewTask{Title: "Plan", Role: "planner", Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	a.team.Tick()
	task := a.team.Board().Snapshot()[0]
	ps[1].SID = task.SID
	asked := stubAskClose(t, false, false)
	a.requestClosePane(ps[1])
	if len(*asked) != 0 {
		t.Fatalf("asked %+v before closing a worker's pane", *asked)
	}
	if !ps[1].closed {
		t.Fatal("the worker's pane did not close")
	}
}

func TestQuitAsksWhileTheTeamWorks(t *testing.T) {
	a, _ := workspaceApp(t)
	var choices []string
	old := askQuit
	t.Cleanup(func() { askQuit = old })
	askQuit = func(_ *App, w teamWork, _ bool, then func(string)) {
		choices = append(choices, w.String())
		then("cancel")
	}
	e := &mygo.QuitEvent{}
	if a.confirmQuit(e) || !e.DefaultPrevented() {
		t.Fatal("the quit went on without asking")
	}
	if len(choices) != 1 || choices[0] != "1 task is queued" || a.confirming {
		t.Fatalf("asked %v, confirming %v", choices, a.confirming)
	}
	// The system ending the session can't be held back.
	if !a.confirmQuit(&mygo.QuitEvent{SessionEnding: true}) {
		t.Fatal("a session ending was held back")
	}
	prefs.TeamNoConfirm = true
	if !a.confirmQuit(&mygo.QuitEvent{}) {
		t.Fatal("asked although the user turned the question off")
	}
}

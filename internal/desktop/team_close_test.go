package desktop

import (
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

// workspaceApp has a terminal tab and a Workspace tab, and a queued task
// in the Workspace.
func workspaceApp(t *testing.T) (*App, *Tab) {
	t.Helper()
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{team: testTeam(t)}
	a.newTab(t.TempDir())
	dir := t.TempDir()
	a.createWorkspace(dir)
	tab := a.tab()
	ws := tab.Focus.tasksState().Workspace
	if _, err := a.team.Add(team.NewTask{Title: "Plan", Role: "planner", Dir: dir, Workspace: ws}); err != nil {
		t.Fatal(err)
	}
	return a, tab
}

func TestClosingAWorkspaceTabKeepsTheWorkspaceWithoutAsking(t *testing.T) {
	a, tab := workspaceApp(t)
	ws := tab.Focus.tasksState().Workspace
	asked := stubAskClose(t, false, false)
	a.requestCloseTabs([]*Tab{tab})
	if len(*asked) != 0 {
		t.Fatalf("asked %+v before closing a board", *asked)
	}
	if len(a.workspaceBoards(ws)) != 0 {
		t.Fatal("the board's tab stayed open")
	}
	if _, ok := a.workspace(ws); !ok {
		t.Fatal("closing the tab deleted the Workspace")
	}
	if n := a.team.Board().Counts()[team.Open]; n != 1 {
		t.Fatalf("closing the board touched the tasks: %d open", n)
	}
	// The sidebar's row brings it back.
	a.openWorkspaceID(ws)
	if boards := a.workspaceBoards(ws); len(boards) != 1 || a.tab() != boards[0].Tab {
		t.Fatal("the Workspace did not open again")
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

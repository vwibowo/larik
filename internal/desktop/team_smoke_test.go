package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/team"
)

// This goes through a real PTY/session server and OSC status parser, not a
// fake Runner. Gates are test-owned files, never real agent permission prompts.
func TestTeamSmokePermissionWaitRetainsWorkerInRealSession(t *testing.T) {
	client := startTestServer(t)
	gates := t.TempDir()
	t.Setenv("LARIK_SMOKE_GATES", gates)
	command := `if [ "$LARIK_TASK_TITLE" = First ]; then
 printf '\033]7501;id=smoke:app=FakeAgent:state=blocked:kind=permission\007'
 while [ ! -f "$LARIK_SMOKE_GATES/allow" ]; do sleep 0.05; done
 printf '\033]7501;id=smoke:app=FakeAgent:state=working\007'
 while [ ! -f "$LARIK_SMOKE_GATES/finish" ]; do sleep 0.05; done
 fi`
	cfg := team.Config{Workers: 1, Roles: []team.Role{{Name: "Planner", Handle: "planner", Agent: "custom", Command: command}}}
	board, err := team.OpenBoard(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := team.NewDispatcher(team.Options{Board: board, Config: func(string) team.Config { return cfg }})
	d.SetRunner(teamRunner{client})
	dir := t.TempDir()
	w, err := board.AddWorkspace("Smoke", dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.Add(team.NewTask{Title: "First", Role: "planner", Dir: dir, Workspace: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	next, err := d.Add(team.NewTask{Title: "Second", Role: "planner", Dir: t.TempDir(), Workspace: w.ID})
	if err != nil {
		t.Fatal(err)
	}
	await := func(label string, ready func() bool) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			d.Tick()
			if ready() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s; board=%+v", label, board.Snapshot())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	state := func(id int) team.Task {
		task, ok := board.Get(id)
		if !ok {
			t.Fatalf("missing task %d", id)
		}
		return task
	}
	await("permission prompt", func() bool { return state(first.ID).State == team.NeedsYou })
	for range 5 {
		d.Tick()
		if got := state(next.ID); got.State != team.Open || got.SID != "" {
			t.Fatalf("queued task started while worker waited: %+v", got)
		}
	}
	if _, ok := d.Claim("planner", "external"); ok {
		t.Fatal("claim oversubscribed waiting worker")
	}
	a := &App{team: d}
	tab := a.newTab(dir)
	p := tab.Focus
	a.startTasksIn(p, w, dir)
	tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 1000, 800)
	if !tt.HasText("Needs you") || !tt.HasText("FakeAgent needs permission") || !tt.HasText("Queued") ||
		!tt.HasText("Worker limit reached — 1 of 1 slots occupied") {
		t.Fatalf("board hid permission/queue state: %v", tt.Texts())
	}
	t.Log("real OSC permission status reached Needs you; second task and external claim stayed blocked")
	if err := os.WriteFile(filepath.Join(gates, "allow"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	await("working after permission", func() bool { return state(first.ID).State == team.Running && !state(first.ID).Waiting })
	if state(next.ID).State != team.Open {
		t.Fatal("answering permission oversubscribed worker")
	}
	if err := os.WriteFile(filepath.Join(gates, "finish"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	await("both tasks complete", func() bool { return state(first.ID).State == team.Done && state(next.ID).State == team.Done })
	t.Log("first worker resumed and completed, then second worker ran and completed")
}

func TestTeamSmokeReviewRetryAndApproveThroughUI(t *testing.T) {
	for _, kanban := range []bool{false, true} {
		t.Run(map[bool]string{false: "list", true: "kanban"}[kanban], func(t *testing.T) {
			sidebarTestPrefs(t)
			prefs.TaskBoardKanban = kanban
			a := &App{team: testTeam(t)}
			dir := t.TempDir()
			tab := a.newTab(dir)
			a.createWorkspace(dir)
			tab = a.tab()
			p := tab.Focus
			s := p.tasksState()
			task, err := a.team.Add(team.NewTask{Title: "Smoke review", Instructions: "Write a plan", Role: "planner", Dir: dir, Workspace: s.Workspace})
			if err != nil {
				t.Fatal(err)
			}
			claimed, ok := a.team.Claim("planner", "smoke")
			if !ok || claimed.ID != task.ID {
				t.Fatal("could not claim smoke task")
			}
			if _, err := a.team.Do(task.ID, "done", "ready for review"); err != nil {
				t.Fatal(err)
			}
			tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 1600, 1100)
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
			}
			state := func() team.Task { got, _ := a.team.Board().Get(task.ID); return got }
			click(fmt.Sprintf("Task %d: Smoke review. Show details", task.ID))
			click("Review notes")
			const feedback = "Include a rollback plan"
			tt.Type(feedback)
			tt.Frame()
			click("Send it back with these notes")
			if got := state(); got.State != team.Open || !strings.Contains(got.Instructions, feedback) || s.Notes != "" {
				t.Fatalf("review UI lost feedback: %+v, notes %q", got, s.Notes)
			}
			claimed, ok = a.team.Claim("planner", "smoke")
			if !ok || !strings.Contains(claimed.Instructions, feedback) {
				t.Fatal("next worker did not receive feedback")
			}
			if _, err := a.team.Do(task.ID, "fail", "needs human input"); err != nil {
				t.Fatal(err)
			}
			a.team.Tick()
			tt.Frame()
			if state().State != team.Failed {
				t.Fatal("explicit failure retried automatically")
			}
			click("Retry: run it again")
			if got := state(); got.State != team.Open || got.Attempts != 0 {
				t.Fatalf("retry UI failed: %+v", got)
			}
			if _, ok := a.team.Claim("planner", "smoke"); !ok {
				t.Fatal("manual retry not claimable")
			}
			if _, err := a.team.Do(task.ID, "done", "finished after retry"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			click("Approve: the work is ready; its branch stays for you to merge")
			if state().State != team.Done {
				t.Fatal("approval UI did not finish task")
			}
			t.Log("review feedback, external worker handoff, terminal failure, manual Retry, and Approve passed")
		})
	}
}

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/team"
)

func TestTaskQueueReasonsMatchListKanbanAndControl(t *testing.T) {
	for _, kanban := range []bool{false, true} {
		layout := map[bool]string{false: "list", true: "kanban"}[kanban]
		for _, code := range []string{"paused", "session-server", "worker-limit", "project-limit", "role-limit", "repository-busy"} {
			t.Run(layout+"/"+code, func(t *testing.T) {
				sidebarTestPrefs(t)
				prefs.TaskBoardKanban = kanban
				cfg := team.DefaultConfig()
				cfg.Workers = 3
				switch code {
				case "paused":
					cfg.Paused = true
				case "worker-limit":
					cfg.Workers = 1
				case "role-limit":
					cfg.Roles[0].Max = 1
				}
				b, err := team.OpenBoard(filepath.Join(t.TempDir(), "board.json"))
				if err != nil {
					t.Fatal(err)
				}
				opts := team.Options{Board: b, Config: func(string) team.Config { return cfg }}
				if code == "project-limit" {
					opts.ConfigScope = func(string) string { return "project" }
					opts.Config = func(dir string) team.Config {
						c := cfg
						if dir != "" {
							c.Workers = 1
						}
						return c
					}
				}
				d := team.NewDispatcher(opts)
				runner := &stubRunner{}
				if code != "session-server" {
					d.SetRunner(runner)
				}
				a := &App{team: d}
				dir := t.TempDir()
				if code == "repository-busy" {
					gitIn(t, dir, "init", "-q", "-b", "main")
					if err := os.WriteFile(filepath.Join(dir, "README"), []byte("test\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					gitIn(t, dir, "add", ".")
					gitIn(t, dir, "commit", "-q", "-m", "initial")
				}
				a.createWorkspace(dir)
				tab := a.tab()
				p := tab.Focus
				s := p.tasksState()
				var first team.Task
				if code != "paused" && code != "session-server" {
					first, err = d.Add(team.NewTask{Title: "First", Role: "planner", Dir: dir, Workspace: s.Workspace})
					if err != nil {
						t.Fatal(err)
					}
					d.Tick()
				}
				if code != "repository-busy" {
					dir = t.TempDir()
				}
				next, err := d.Add(team.NewTask{Title: "Next", Instructions: "Keep these instructions", Role: "planner", Dir: dir, Workspace: s.Workspace})
				if err != nil {
					t.Fatal(err)
				}
				d.Tick()
				resp := a.controlTask(controlRequest{Op: "task.list", Task: next.ID, Workspace: s.Workspace, Role: "planner"})
				if resp.Error != "" {
					t.Fatal(resp.Error)
				}
				list := resp.Data.([]controlledTask)
				if len(list) != 1 || list[0].Queue == nil || list[0].Queue.Code != code || list[0].Instructions != "Keep these instructions" {
					t.Fatalf("control reason mismatch: %+v", list)
				}
				reason := *list[0].Queue
				if code == "repository-busy" && reason.BlockingTask != first.ID {
					t.Fatalf("missing blocker ID: %+v", reason)
				}
				encoded, err := json.Marshal(list)
				if err != nil {
					t.Fatal(err)
				}
				var raw []map[string]any
				if err := json.Unmarshal(encoded, &raw); err != nil {
					t.Fatal(err)
				}
				queue, ok := raw[0]["queue"].(map[string]any)
				if !ok || queue["code"] != code || queue["message"] != reason.Message {
					t.Fatalf("JSON missing queue schema: %s", encoded)
				}
				tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 1600, 1000)
				if !tt.HasText(reason.Message) {
					t.Fatalf("%s UI lacks control's queue reason %q: %v", layout, reason.Message, tt.Texts())
				}
				// Release precisely the gate the explanation reported.
				switch code {
				case "paused":
					cfg.Paused = false
				case "session-server":
					d.SetRunner(runner)
				default:
					if _, err := d.Cancel(first.ID); err != nil {
						t.Fatal(err)
					}
				}
				d.Tick()
				tt.Frame()
				if tt.HasText(reason.Message) {
					t.Fatalf("%s UI retained cleared blocker %q", layout, reason.Message)
				}
				got, _ := b.Get(next.ID)
				if got.State != team.Running {
					t.Fatalf("clearing blocker did not start task: %+v", got)
				}
				resp = a.controlTask(controlRequest{Op: "task.list", Task: next.ID})
				item := resp.Data.([]controlledTask)[0]
				if item.Queue != nil {
					t.Fatalf("running task retained queue: %+v", item)
				}
				encoded, _ = json.Marshal(item)
				var object map[string]any
				json.Unmarshal(encoded, &object)
				if _, ok := object["queue"]; ok {
					t.Fatalf("running task JSON includes queue: %s", encoded)
				}
			})
		}
	}
}

func TestTaskListPendingReasonBeforeDispatch(t *testing.T) {
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	a.createWorkspace(dir)
	s := a.tab().Focus.tasksState()
	task, err := a.team.Add(team.NewTask{Title: "New", Role: "planner", Dir: dir, Workspace: s.Workspace})
	if err != nil {
		t.Fatal(err)
	}
	list := a.controlTask(controlRequest{Op: "task.list"}).Data.([]controlledTask)
	if len(list) != 1 || list[0].ID != task.ID || list[0].Queue == nil || list[0].Queue.Code != "pending" {
		t.Fatalf("new task has no pending explanation: %+v", list)
	}
}

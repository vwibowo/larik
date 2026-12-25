package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	tasksplugin "larik/internal/desktop/plugins/tasks"
	"larik/internal/desktop/team"
)

func writeEditorProject(t *testing.T, dir string, handles ...string) {
	t.Helper()
	roles := make([]team.Role, 0, len(handles))
	for _, handle := range handles {
		roles = append(roles, team.Role{Name: handle, Handle: handle, Agent: "custom", Command: "true"})
	}
	data, err := json.Marshal(team.Config{Roles: roles})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, team.ProjectFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func projectEditor(t *testing.T, kanban bool) (*App, *ui.Tester, *Pane, team.Task, string) {
	t.Helper()
	sidebarTestPrefs(t)
	prefs.TaskBoardKanban = kanban
	root := t.TempDir()
	source := filepath.Join(root, "source")
	writeEditorProject(t, source, "writer", "reviewer")
	writeEditorProject(t, filepath.Join(root, "target"), "qa")
	b, err := team.OpenBoard(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := team.NewDispatcher(team.Options{Board: b, Config: teamFor, ConfigScope: teamScope})
	a := &App{team: d}
	a.createWorkspace(root)
	tab := a.tab()
	p := tab.Focus
	task, err := d.Add(team.NewTask{Title: "Review cross-project roles", Instructions: "Keep this draft", Role: "writer", Dir: source, Workspace: p.tasksState().Workspace})
	if err != nil {
		t.Fatal(err)
	}
	return a, boardTester(a, tab, p), p, task, root
}

func enterEditorFolder(t *testing.T, tt *ui.Tester, folder string) {
	t.Helper()
	clickOrFail(t, tt, "Task folder")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(folder)
	tt.Frame()
	waitTaskEditRoles(t, tt)
}

func TestEditorRolesComeFromTaskFolderNotComposer(t *testing.T) {
	for _, kanban := range []bool{false, true} {
		t.Run(map[bool]string{false: "list", true: "kanban"}[kanban], func(t *testing.T) {
			a, tt, p, task, _ := projectEditor(t, kanban)
			clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
			for _, handle := range []string{"writer", "reviewer"} {
				if _, ok := tt.AccessNamed("Role @" + handle); !ok {
					t.Fatalf("missing task-project role @%s", handle)
				}
			}
			if _, ok := tt.AccessNamed("Role @planner"); ok {
				t.Fatal("composer role leaked into editor")
			}
			clickOrFail(t, tt, "Role @reviewer")
			clickOrFail(t, tt, "Save the task")
			got, _ := a.team.Board().Get(task.ID)
			if got.Role != "reviewer" || got.Dir != task.Dir || p.tasksState().EditID != 0 {
				t.Fatalf("project role edit failed: %+v", got)
			}
		})
	}
}

func TestEditorFolderChangeRefreshesRolesAndSavesTogether(t *testing.T) {
	for _, kanban := range []bool{false, true} {
		t.Run(map[bool]string{false: "list", true: "kanban"}[kanban], func(t *testing.T) {
			a, tt, p, task, root := projectEditor(t, kanban)
			clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
			enterEditorFolder(t, tt, "target") // Same relative base as Save.
			if _, ok := tt.AccessNamed("Role @qa"); !ok {
				t.Fatalf("target role unavailable: %v", tt.Texts())
			}
			if _, ok := tt.AccessNamed("Role @writer"); ok {
				t.Fatal("old project's role remained selectable")
			}
			if p.tasksState().EditRole != "writer" {
				t.Fatal("folder lookup silently reassigned role")
			}
			clickOrFail(t, tt, "Role @qa")
			clickOrFail(t, tt, "Save the task")
			got, _ := a.team.Board().Get(task.ID)
			target, err := filepath.EvalSymlinks(filepath.Join(root, "target"))
			if err != nil {
				t.Fatal(err)
			}
			if got.Role != "qa" || got.Dir != target || got.Instructions != task.Instructions {
				t.Fatalf("cross-project save failed: %+v", got)
			}
		})
	}
}

func TestEditorInvalidFolderClearsRolesAndPreservesDraft(t *testing.T) {
	a, tt, p, task, _ := projectEditor(t, false)
	clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
	enterEditorFolder(t, tt, "missing-folder")
	s := p.tasksState()
	if len(s.EditRoles) != 0 || s.EditRolesErr == "" || s.EditText != task.Instructions {
		t.Fatalf("invalid folder retained roles or lost draft: %+v", s)
	}
	clickOrFail(t, tt, "Save the task")
	if s.EditID != task.ID || s.EditErr == "" {
		t.Fatal("bad-folder save did not retain editor")
	}
	got, _ := a.team.Board().Get(task.ID)
	if got.Dir != task.Dir {
		t.Fatal("invalid folder changed task")
	}
	enterEditorFolder(t, tt, "target")
	if s.EditRolesErr != "" || s.EditErr != "" || !slices.Equal(s.EditRoles, []string{"qa"}) {
		t.Fatalf("valid folder did not recover: %+v", s)
	}
}

func TestEditorRoleCacheDoesNotReadConfigPerFrameAndSaveRevalidates(t *testing.T) {
	a, tt, p, task, root := projectEditor(t, false)
	clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
	enterEditorFolder(t, tt, "target")
	clickOrFail(t, tt, "Role @qa")
	writeEditorProject(t, filepath.Join(root, "target"), "ops")
	for range 5 {
		tt.Frame()
	}
	if !slices.Equal(p.tasksState().EditRoles, []string{"qa"}) {
		t.Fatal("rendering reread the project's configuration")
	}
	clickOrFail(t, tt, "Save the task")
	s := p.tasksState()
	if !strings.Contains(s.EditErr, "no role @qa") || s.EditID != task.ID || s.EditRole != "qa" {
		t.Fatalf("save trusted stale roles or discarded draft: %+v", s)
	}
	got, _ := a.team.Board().Get(task.ID)
	if got.Role != task.Role || got.Dir != task.Dir {
		t.Fatal("rejected save partially changed task")
	}
}

func takeRoleCompletion(t *testing.T, a *App) func() {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.postMu.Lock()
		if len(a.posted) > 0 {
			fn := a.posted[0]
			a.posted = a.posted[1:]
			a.postMu.Unlock()
			return fn
		}
		a.postMu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for role lookup completion")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestEditorIgnoresOutOfOrderAndCanceledRoleLoads(t *testing.T) {
	sidebarTestPrefs(t)
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	writeEditorProject(t, source, "writer")
	writeEditorProject(t, target, "qa")
	a := &App{}
	s := &tasksplugin.State{Dir: root}
	task := team.Task{ID: 1, Title: "Task", Role: "writer", Dir: source, State: team.Open}
	startTaskEdit(s, task)
	a.loadTaskEditRoles(s)
	old := takeRoleCompletion(t, a)
	s.EditDir = target
	a.loadTaskEditRoles(s)
	latest := takeRoleCompletion(t, a)
	latest()
	old()
	if !slices.Equal(s.EditRoles, []string{"qa"}) || s.EditRolesLoading {
		t.Fatalf("old completion replaced target roles: %+v", s)
	}
	a.loadTaskEditRoles(s)
	canceled := takeRoleCompletion(t, a)
	clearTaskEdit(s)
	startTaskEdit(s, task) // Same task ID, but a new editor generation.
	canceled()
	if len(s.EditRoles) != 0 || s.EditRolesLoading || s.EditRolesErr != "" {
		t.Fatal("completion from canceled editor changed reopened draft")
	}
}

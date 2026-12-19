package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	tasksplugin "larik/internal/desktop/plugins/tasks"
	"larik/internal/desktop/team"
)

func stubAskDeleteWorkspace(t *testing.T, ok bool) *[]string {
	t.Helper()
	var asked []string
	old := askDeleteWorkspace
	askDeleteWorkspace = func(_ *App, w team.Workspace, tasks int, work teamWork, then func(bool)) {
		asked = append(asked, w.Name+": "+work.String())
		then(ok)
	}
	t.Cleanup(func() { askDeleteWorkspace = old })
	return &asked
}

func TestSidebarListsWorkspacesWithTheirWork(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{team: testTeam(t)}
	a.newTab(t.TempDir())
	api, _ := a.team.Board().AddWorkspace("API", t.TempDir())
	a.team.Board().AddWorkspace("Web", t.TempDir())
	if _, err := a.team.Add(team.NewTask{Title: "Plan", Role: "planner", Dir: api.Dir, Workspace: api.ID}); err != nil {
		t.Fatal(err)
	}
	tt := ui.NewTester(a.view, 1100, 700)
	for _, want := range []string{"Workspaces", "API", "1 queued", "Web", "New Workspace…"} {
		if !tt.HasText(want) {
			t.Fatalf("sidebar lacks %q: %v", want, tt.Texts())
		}
	}
	// A row opens its board, and closing the board leaves the row.
	tt.Click("API")
	if boards := a.workspaceBoards(api.ID); len(boards) != 1 || a.tab() != boards[0].Tab {
		t.Fatalf("clicking the row opened no board: %d tabs", len(a.tabs))
	}
	a.closeTab(a.tab(), closeUser)
	tt.Frame()
	if !tt.HasText("API") {
		t.Fatal("the Workspace left the sidebar with its tab")
	}
	// The search narrows them too.
	a.sidebarSearch = "web"
	tt.Frame()
	if tt.HasText("API") || !tt.HasText("Web") {
		t.Fatalf("search shows %v", tt.Texts())
	}
}

func TestDeletingAWorkspaceAsksThenClosesItsBoard(t *testing.T) {
	a, tab := workspaceApp(t)
	ws := tab.Focus.tasksState().Workspace
	asked := stubAskDeleteWorkspace(t, false)
	a.confirmDeleteWorkspace(ws)
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "1 task is queued") {
		t.Fatalf("asked %v", *asked)
	}
	if _, ok := a.workspace(ws); !ok {
		t.Fatal("the Workspace went although the user canceled")
	}
	stubAskDeleteWorkspace(t, true)
	a.confirmDeleteWorkspace(ws)
	if _, ok := a.workspace(ws); ok {
		t.Fatal("the Workspace stayed")
	}
	if len(a.workspaceBoards(ws)) != 0 || len(a.tabs) != 1 {
		t.Fatalf("its board stayed open: %d tabs", len(a.tabs))
	}
	if n := len(a.team.Board().Snapshot()); n != 0 {
		t.Fatalf("%d tasks stayed on the board", n)
	}
}

func TestRenamingAWorkspaceRenamesItsTab(t *testing.T) {
	a, tab := workspaceApp(t)
	ws := tab.Focus.tasksState().Workspace
	a.renameWorkspace(ws, "Billing")
	if w, _ := a.workspace(ws); w.Name != "Billing" || tab.Name != "Billing" {
		t.Fatalf("workspace %q, tab %q", w.Name, tab.Name)
	}
	// An empty name is the folder's.
	a.renameWorkspace(ws, " ")
	if w, _ := a.workspace(ws); w.Name != filepath.Base(w.Dir) {
		t.Fatalf("workspace %q after clearing the name", w.Name)
	}
}

func TestBoardShowsOnlyItsWorkspace(t *testing.T) {
	a := &App{team: testTeam(t)}
	one, _ := a.team.Board().AddWorkspace("One", t.TempDir())
	two, _ := a.team.Board().AddWorkspace("Two", t.TempDir())
	a.team.Add(team.NewTask{Title: "first thing", Role: "planner", Dir: one.Dir, Workspace: one.ID})
	a.team.Add(team.NewTask{Title: "second thing", Role: "planner", Dir: two.Dir, Workspace: two.ID})
	a.openWorkspaceID(one.ID)
	tab := a.tab()
	p := tab.Focus
	tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 900, 600)
	if !tt.HasText("first thing") || tt.HasText("second thing") || !tt.HasText("One") {
		t.Fatalf("board of One shows %v", tt.Texts())
	}
	// A task added there goes to its workspace.
	s := p.tasksState()
	s.Draft = "@engineer third thing"
	a.addDraftTask(s, team.DefaultConfig())
	for _, task := range a.team.Board().Snapshot() {
		if task.Title == "third thing" && task.Workspace != one.ID {
			t.Fatalf("the draft went to workspace %d", task.Workspace)
		}
	}
	// Once deleted, a board brought back says so.
	a.team.DeleteWorkspace(one.ID)
	tt.Frame()
	if !tt.HasText("This Workspace was deleted") {
		t.Fatalf("deleted board shows %v", tt.Texts())
	}
}

func TestTaskBoardSavedBeforeWorkspacesFindsOne(t *testing.T) {
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	tab := a.newTab(dir)
	a.startTasks(tab.Focus, &tasksplugin.Saved{Dir: dir})
	s := tab.Focus.tasksState()
	ws := a.workspaces()
	if s == nil || len(ws) != 1 || s.Workspace != ws[0].ID || ws[0].Dir != dir {
		t.Fatalf("board %+v, workspaces %+v", s, ws)
	}
	// Another board of the folder takes the same one.
	other := a.newTab(dir)
	a.startTasks(other.Focus, nil)
	if got := other.Focus.tasksState().Workspace; got != ws[0].ID || len(a.workspaces()) != 1 {
		t.Fatalf("second board in workspace %d, %d workspaces", got, len(a.workspaces()))
	}
}

func TestControlTaskAddFindsTheWorkspace(t *testing.T) {
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	w, _ := a.team.Board().AddWorkspace("App", dir)
	sub := filepath.Join(dir, "web")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	resp := a.controlTask(controlRequest{Op: "task.add", Title: "Fix", Role: "engineer", Base: sub})
	if got, ok := resp.Data.(controlledTask); !ok || got.Workspace != w.ID {
		t.Fatalf("task in a subfolder = %+v", resp)
	}
	// A folder outside every workspace makes one.
	elsewhere := t.TempDir()
	resp = a.controlTask(controlRequest{Op: "task.add", Title: "Other", Role: "engineer", Base: elsewhere})
	got, ok := resp.Data.(controlledTask)
	if !ok || got.Workspace == w.ID || got.Workspace == 0 {
		t.Fatalf("task elsewhere = %+v", resp)
	}
	if resp := a.controlTask(controlRequest{Op: "task.add", Title: "x", Role: "engineer", Base: dir, Workspace: 99}); resp.Error == "" {
		t.Fatal("a task went to a missing workspace")
	}
	list := a.controlTask(controlRequest{Op: "task.list", Workspace: w.ID}).Data.([]controlledTask)
	if len(list) != 1 || list[0].Title != "Fix" {
		t.Fatalf("list of the workspace = %+v", list)
	}
	spaces := a.controlTask(controlRequest{Op: "task.workspaces"}).Data.([]controlledWorkspace)
	if len(spaces) != 2 || spaces[0].Name != "App" || spaces[0].Tasks != 1 {
		t.Fatalf("workspaces = %+v", spaces)
	}
}

func TestBoardSwitchesBetweenListAndKanban(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	a.newTab(dir)
	a.createWorkspace(dir)
	ws := a.tab().Focus.tasksState().Workspace
	a.team.Add(team.NewTask{Title: "Upgrade the deps", Role: "engineer", Dir: dir, Workspace: ws})
	tt := ui.NewTester(a.view, 1400, 760)
	if tt.HasText("In review") || !tt.HasText("Queued") {
		t.Fatalf("the list shows %v", tt.Texts())
	}
	tt.Click("Show as a kanban")
	tt.Frame()
	if !prefs.TaskBoardKanban {
		t.Fatal("the choice was not kept")
	}
	for _, want := range []string{"Queued", "Running", "Needs you", "In review", "Done", "Upgrade the deps"} {
		if !tt.HasText(want) {
			t.Fatalf("the kanban lacks %q: %v", want, tt.Texts())
		}
	}
	// A card opens its details as a row does.
	tt.Click("Task 1: Upgrade the deps. Show details")
	tt.Frame()
	if !tt.HasText("History") {
		t.Fatal("the card did not open its details")
	}
	tt.Click("Show as a list")
	tt.Frame()
	if prefs.TaskBoardKanban || tt.HasText("In review") {
		t.Fatal("the list did not come back")
	}
}

// Renaming in place, a tab or a workspace, shows a field that fits its
// row and is wide enough to read the name.
func TestRenameFieldsFitTheirRows(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	a.newTab(dir)
	a.createWorkspace(dir)
	tt := ui.NewTester(a.view, 1200, 500)
	a.startRename()
	tt.Frame()
	field, ok := tt.Find("Tab name")
	if !ok {
		t.Fatal("no tab name field")
	}
	if field.H > tabH || field.W < 150 || field.Y < 0 {
		t.Fatalf("tab name field %v does not fit a tab of height %v", field, tabH)
	}
	a.renaming = nil
	a.renamingWorkspace = a.workspaces()[0].ID
	tt.Frame()
	field, ok = tt.Find("Workspace name")
	if !ok {
		t.Fatal("no workspace name field")
	}
	row, _ := tt.Find(fmt.Sprintf("ws:%d", a.renamingWorkspace))
	if field.H > 30 || field.W < 150 || row.H > 0 && (field.Y < row.Y || field.Y+field.H > row.Y+row.H) {
		t.Fatalf("workspace name field %v does not fit its row %v", field, row)
	}
}

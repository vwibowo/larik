package desktop

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	tasksplugin "larik/internal/desktop/plugins/tasks"
	"larik/internal/desktop/team"
)

// stubRunner starts sessions that run until told otherwise.
type stubRunner struct {
	mu sync.Mutex
	n  int
}

func (r *stubRunner) Start(team.WorkerSpec) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	return "w" + string(rune('0'+r.n)), nil
}

func (r *stubRunner) Sessions() ([]team.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []team.Session
	for i := 1; i <= r.n; i++ {
		out = append(out, team.Session{ID: "w" + string(rune('0'+i)), Status: []team.Status{{ID: team.RunRecord, State: "working"}}})
	}
	return out, nil
}

func (r *stubRunner) Kill(string) error { return nil }

func testTeam(t *testing.T) *team.Dispatcher {
	t.Helper()
	board, err := team.OpenBoard(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	return team.NewDispatcher(team.Options{Board: board, Config: func(string) team.Config { return team.DefaultConfig() }, Control: "larik desktop control --agent team"})
}

func TestParseDraft(t *testing.T) {
	cfg := team.DefaultConfig()
	for _, tc := range []struct {
		draft, role, title string
		bad                bool
	}{
		{draft: "@engineer upgrade the deps", role: "engineer", title: "upgrade the deps"},
		{draft: "upgrade every repo in ~/Code", role: "planner", title: "upgrade every repo in ~/Code"},
		{draft: "@TechLead review the auth change\nwith care", role: "techlead", title: "review the auth change"},
		{draft: "@nobody do it", bad: true},
		{draft: "@engineer", bad: true},
		{draft: "   ", bad: true},
	} {
		role, title, _, err := parseDraft(tc.draft, cfg)
		if tc.bad {
			if err == nil {
				t.Errorf("parseDraft(%q) succeeded", tc.draft)
			}
			continue
		}
		if err != nil || role != tc.role || title != tc.title {
			t.Errorf("parseDraft(%q) = %q %q %v, want %q %q", tc.draft, role, title, err, tc.role, tc.title)
		}
	}
	long := "@engineer " + strings.Repeat("word ", 40)
	if _, title, _, _ := parseDraft(long, cfg); len(title) > 84 || !strings.HasSuffix(title, "…") {
		t.Errorf("long title = %q", title)
	}
}

func TestWorkspaceOpensOneTaskBoardTab(t *testing.T) {
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	sub := filepath.Join(dir, "web")
	os.Mkdir(sub, 0o755)
	a.newTab(sub)
	a.createWorkspace(dir)
	ws := a.workspaces()
	if len(ws) != 1 || ws[0].Name != filepath.Base(dir) {
		t.Fatalf("workspaces = %+v", ws)
	}
	tab := a.tab()
	board := tab.Focus
	if s := board.tasksState(); s == nil || s.Workspace != ws[0].ID || tab.Name != ws[0].Name {
		t.Fatalf("no board of the Workspace: %+v", a.tabs)
	}
	// The Workspace button, from a folder inside it, opens the same tab.
	a.selectTab(0)
	a.openWorkspace()
	if len(a.tabs) != 2 || a.tab() != tab {
		t.Fatalf("second open made %d tabs, active %v", len(a.tabs), a.tab() == tab)
	}
	if s := board.tasksState(); s == nil || !s.Focus {
		t.Fatal("the task line is not focused")
	}
}

func TestTaskBoardAddsADraftAndRenders(t *testing.T) {
	a := &App{team: testTeam(t)}
	tab := a.newTab(t.TempDir())
	p := tab.Focus
	a.startTasks(p, nil)
	view := func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }
	tt := ui.NewTester(view, 900, 600)
	if !tt.HasText("Give your AI team work") {
		t.Fatal("empty board shows no guide")
	}
	s := p.tasksState()
	s.Draft = "@engineer bump the Go version"
	a.addDraftTask(s, team.DefaultConfig())
	if s.Draft != "" || s.Err != "" {
		t.Fatalf("draft = %q, err = %q", s.Draft, s.Err)
	}
	tasks := a.team.Board().Snapshot()
	if len(tasks) != 1 || tasks[0].Role != "engineer" || tasks[0].Dir != p.startDir {
		t.Fatalf("tasks = %+v", tasks)
	}
	tt = ui.NewTester(view, 900, 600)
	if !tt.HasText("bump the Go version") || !tt.HasText("Queued") || !tt.HasText("@engineer") {
		t.Fatal("the board does not show the new task")
	}
	s.Draft = "@ghost haunt"
	a.addDraftTask(s, team.DefaultConfig())
	if !strings.Contains(s.Err, "no role @ghost") {
		t.Fatalf("err = %q", s.Err)
	}
}

func TestControlTaskCommands(t *testing.T) {
	a := &App{team: testTeam(t)}
	dir := t.TempDir()
	resp := a.controlTask(controlRequest{Op: "task.add", Title: "Plan the upgrade", Role: "planner", Text: "all repos", Base: dir})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	if resp := a.controlTask(controlRequest{Op: "task.add", Title: "x", Role: "planner", Dir: "missing", Base: dir}); resp.Error == "" {
		t.Fatal("a task in a missing folder was added")
	}
	list := a.controlTask(controlRequest{Op: "task.list"}).Data.([]controlledTask)
	if len(list) != 1 || list[0].State != "open" || list[0].Instructions != "" {
		t.Fatalf("list = %+v", list)
	}
	one := a.controlTask(controlRequest{Op: "task.list", Task: list[0].ID}).Data.([]controlledTask)
	if len(one) != 1 || one[0].Instructions != "all repos" {
		t.Fatalf("task in full = %+v", one)
	}
	claimed := a.controlTask(controlRequest{Op: "task.claim", Role: "planner", Agent: "codex"})
	if got, ok := claimed.Data.(controlledTask); !ok || got.State != "running" {
		t.Fatalf("claim = %+v", claimed)
	}
	if resp := a.controlTask(controlRequest{Op: "task.do", Task: list[0].ID, Action: "done", Text: "added 3 tasks"}); resp.Error != "" {
		t.Fatal(resp.Error)
	}
	if got, _ := a.team.Board().Get(list[0].ID); got.State != team.Review {
		t.Fatalf("claimed task after done = %s", got.State)
	}
	if resp := a.controlTask(controlRequest{Op: "task.do", Task: list[0].ID, Action: "explode"}); resp.Error == "" {
		t.Fatal("unknown action accepted")
	}
	roles := a.controlTask(controlRequest{Op: "task.roles"}).Data.([]controlledRole)
	if len(roles) != 3 || roles[1].Handle != "engineer" || !roles[1].Branch {
		t.Fatalf("roles = %+v", roles)
	}
}

func TestClosingAWorkerPaneKeepsItsTaskRunning(t *testing.T) {
	a := &App{team: testTeam(t)}
	a.team.SetRunner(&stubRunner{})
	task, err := a.team.Add(team.NewTask{Title: "Plan", Role: "planner", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	a.team.Tick()
	got, _ := a.team.Board().Get(task.ID)
	if got.State != team.Running || got.SID == "" {
		t.Fatalf("task = %s %q", got.State, got.SID)
	}
	if !a.teamWorking(got.SID) || !a.teamOwns(got.SID) {
		t.Fatal("the running task's session is not the team's")
	}
	if a.teamWorking("someone-else") {
		t.Fatal("a stranger's session counts as the team's")
	}
	if _, err := a.team.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if a.teamWorking(got.SID) {
		t.Fatal("a canceled task's session still counts as working")
	}
}

func TestPublishTeamKeepsTheLastValidTeam(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old; publishTeam() })
	prefs = defaultSettings()
	cfg := team.DefaultConfig()
	cfg.Roles = cfg.Roles[1:2]
	prefs.Team = &cfg
	publishTeam()
	if got := globalTeam(); len(got.Roles) != 1 || got.Roles[0].Handle != "engineer" {
		t.Fatalf("published = %+v", got.Roles)
	}
	prefs.Team.Roles[0].Handle = "Not Valid"
	publishTeam()
	if got := globalTeam(); got.Roles[0].Handle != "engineer" {
		t.Fatalf("an invalid team replaced the valid one: %+v", got.Roles)
	}
}

func TestRunningFor(t *testing.T) {
	for d, want := range map[time.Duration]string{20 * time.Second: "just started", 3*time.Minute + 40*time.Second: "for 3m", 65 * time.Minute: "for 1h 5m"} {
		if got := runningFor(d); got != want {
			t.Errorf("runningFor(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestUnreadableTaskBoardDisablesTeamAndShowsRecoveryError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	boardPath := filepath.Join(dir, "team", "board.json")
	if err := os.MkdirAll(filepath.Dir(boardPath), 0o700); err != nil {
		t.Fatal(err)
	}
	const broken = `{"tasks":`
	if err := os.WriteFile(boardPath, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.startTeam()
	if a.team != nil || !strings.Contains(a.err, "Task Board unavailable") || !strings.Contains(a.teamError, "board.last_good.json") {
		t.Fatalf("startup failed open: team=%v err=%q", a.team, a.err)
	}
	if resp := a.controlTask(controlRequest{Op: "task.list"}); resp.Error != a.teamError {
		t.Fatalf("control hid load error: %+v", resp)
	}
	tab := a.newTab(t.TempDir())
	p := tab.Focus
	a.startTasks(p, nil)
	tt := ui.NewTester(func(c *ui.Context) { a.tasksView(c, &lightColors, tab, p) }, 900, 600)
	if !tt.HasText("Task Board unavailable") || tt.HasText("Give your AI team work") {
		t.Fatal("failed board displayed as empty board")
	}
	a.createWorkspace(t.TempDir())
	after, err := os.ReadFile(boardPath)
	if err != nil || string(after) != broken {
		t.Fatal("failed board was overwritten")
	}
}

func TestTeamScopeUsesNearestValidProjectAndCanonicalPath(t *testing.T) {
	dir := t.TempDir()
	configDir := filepath.Join(dir, ".larik")
	if err := os.Mkdir(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(configDir, "workspace.json")
	if err := os.WriteFile(path, []byte(`{"workers":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := teamScope(sub); got != canonical {
		t.Fatalf("scope %q, want %q", got, canonical)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if got := teamScope(filepath.Join(alias, "sub")); got != canonical {
		t.Fatalf("alias scope %q", got)
	}
	if err := os.WriteFile(path, []byte(`{"unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := teamScope(sub); got != "" {
		t.Fatalf("invalid config acquired project scope %q", got)
	}
}

// editBoard is a Task Board pane with one queued task, ready to edit.
func editBoard(t *testing.T) (*App, *Tab, *Pane, team.Task) {
	t.Helper()
	a := &App{team: testTeam(t)}
	tab := a.newTab(t.TempDir())
	p := tab.Focus
	a.startTasks(p, nil)
	task, err := a.team.Add(team.NewTask{Title: "Fix teh typo", Instructions: "in the docs", Role: "planner", Dir: p.startDir, Workspace: p.tasksState().Workspace})
	if err != nil {
		t.Fatal(err)
	}
	return a, tab, p, task
}

func boardTester(a *App, tab *Tab, p *Pane) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) { a.runPosted(); a.tasksView(c, &lightColors, tab, p) }, 1400, 900)
}

func clickOrFail(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	// Tests may change a draft directly; settle its layout and role lookup
	// before locating the button, just as typing does in the real view.
	tt.Frame()
	waitTaskEditRoles(t, tt)
	if err := tt.Click(name); err != nil {
		t.Fatalf("click %q: %v\n%q", name, err, tt.Texts())
	}
	tt.Frame()
	waitTaskEditRoles(t, tt)
}

func waitTaskEditRoles(t *testing.T, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for tt.HasText("Loading roles…") {
		if time.Now().After(deadline) {
			t.Fatal("timed out loading editor roles")
		}
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
}

func TestTaskBoardEditsAQueuedTask(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	for _, kanban := range []bool{false, true} {
		prefs.TaskBoardKanban = kanban
		a, tab, p, task := editBoard(t)
		tt := boardTester(a, tab, p)
		clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
		s := p.tasksState()
		if s.EditID != task.ID || s.Open != task.ID || s.EditTitle != task.Title || s.EditRole != "planner" || s.EditDir != task.Dir {
			t.Fatalf("kanban=%v: editor not filled: %+v", kanban, s)
		}
		if _, ok := tt.Access("Role @engineer"); !ok {
			t.Fatalf("kanban=%v: no role choice for a never-started task", kanban)
		}
		if _, ok := tt.Access("Task folder"); !ok {
			t.Fatalf("kanban=%v: no folder field for a never-started task", kanban)
		}
		s.EditTitle = "Fix the typo"
		clickOrFail(t, tt, "Role @engineer")
		clickOrFail(t, tt, "Save the task")
		got, _ := a.team.Board().Get(task.ID)
		if got.Title != "Fix the typo" || got.Role != "engineer" {
			t.Fatalf("kanban=%v: board = %+v", kanban, got)
		}
		if s.EditID != 0 || s.EditErr != "" || s.EditTitle != "" {
			t.Fatalf("kanban=%v: editor not cleared: %+v", kanban, s)
		}
		tt = boardTester(a, tab, p)
		if !tt.HasText("Fix the typo") || tt.HasText("Fix teh typo") {
			t.Fatalf("kanban=%v: board shows %q", kanban, tt.Texts())
		}
	}
}

func TestTaskBoardEditCancelChangesNothing(t *testing.T) {
	a, tab, p, task := editBoard(t)
	before, _ := a.team.Board().Get(task.ID)
	tt := boardTester(a, tab, p)
	clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
	s := p.tasksState()
	s.EditTitle, s.EditText, s.EditRole, s.EditDir = "Something else", "other", "engineer", t.TempDir()
	clickOrFail(t, tt, "Cancel editing")
	after, _ := a.team.Board().Get(task.ID)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("cancel changed the task:\n%+v\n%+v", before, after)
	}
	if s.EditID != 0 || s.EditTitle != "" || s.EditDir != "" {
		t.Fatalf("cancel kept the draft: %+v", s)
	}
}

func TestTaskBoardEditKeepsTheDraftOnError(t *testing.T) {
	for name, mutate := range map[string]func(s *tasksplugin.State){
		"empty title":    func(s *tasksplugin.State) { s.EditTitle = "  " },
		"unknown role":   func(s *tasksplugin.State) { s.EditRole = "ghost" },
		"missing folder": func(s *tasksplugin.State) { s.EditDir = "no/such/folder" },
	} {
		a, tab, p, task := editBoard(t)
		before, _ := a.team.Board().Get(task.ID)
		tt := boardTester(a, tab, p)
		clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
		s := p.tasksState()
		s.EditText = "new text"
		mutate(s)
		draft := *s
		clickOrFail(t, tt, "Save the task")
		if s.EditErr == "" {
			t.Fatalf("%s: no error", name)
		}
		if s.EditID != task.ID || s.EditTitle != draft.EditTitle || s.EditText != "new text" || s.EditRole != draft.EditRole || s.EditDir != draft.EditDir {
			t.Fatalf("%s: draft lost: %+v", name, s)
		}
		if !tt.HasText(s.EditErr) {
			t.Fatalf("%s: error %q not shown", name, s.EditErr)
		}
		if after, _ := a.team.Board().Get(task.ID); !reflect.DeepEqual(before, after) {
			t.Fatalf("%s: task changed", name)
		}
	}
}

func TestTaskBoardEditOfATaskThatStarted(t *testing.T) {
	a, tab, p, task := editBoard(t)
	tt := boardTester(a, tab, p)
	clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
	s := p.tasksState()
	s.EditTitle = "Too late"
	a.team.SetRunner(&stubRunner{})
	a.team.Tick()
	before, _ := a.team.Board().Get(task.ID)
	if before.State != team.Running {
		t.Fatalf("task = %s", before.State)
	}
	tt.Frame()
	if !tt.HasText("No longer queued: it is running now, so it can't be edited.") {
		t.Fatalf("editor does not say the task left the queue: %q", tt.Texts())
	}
	if _, ok := tt.Access("Edit: change its title, instructions, role or folder"); ok {
		t.Fatal("a running task offers Edit")
	}
	clickOrFail(t, tt, "Save the task")
	if !strings.Contains(s.EditErr, "can no longer be edited") || s.EditTitle != "Too late" || s.EditID != task.ID {
		t.Fatalf("save of a running task: %+v", s)
	}
	if after, _ := a.team.Board().Get(task.ID); !reflect.DeepEqual(before, after) {
		t.Fatal("running task changed")
	}
}

func TestTaskBoardEditLocksRoleAndFolderOfAStartedTask(t *testing.T) {
	a, tab, p, task := editBoard(t)
	a.team.SetRunner(&stubRunner{})
	a.team.Tick()
	// It ran and was sent back: in the queue again, with a run behind it.
	if _, err := a.team.Do(task.ID, "done", "planned"); err != nil {
		t.Fatal(err)
	}
	a.team.Tick()
	if got, _ := a.team.Board().Get(task.ID); got.State != team.Done {
		t.Fatalf("task = %s", got.State)
	}
	a.team.SetRunner(nil)
	if _, err := a.team.Do(task.ID, "reopen", "plan more"); err != nil {
		t.Fatal(err)
	}
	reopened, _ := a.team.Board().Get(task.ID)
	if reopened.State != team.Open || reopened.Started.IsZero() {
		t.Fatalf("reopened = %+v", reopened)
	}
	tt := boardTester(a, tab, p)
	clickOrFail(t, tt, "Edit: change its title, instructions, role or folder")
	if _, ok := tt.Access("Role @engineer"); ok {
		t.Fatal("role choice shown for a started task")
	}
	if _, ok := tt.Access("Task folder"); ok {
		t.Fatal("folder field shown for a started task")
	}
	if !tt.HasText("Role and folder are locked: the task already has a branch or a run.") {
		t.Fatal("no lock hint")
	}
	p.tasksState().EditTitle = "Plan more"
	clickOrFail(t, tt, "Save the task")
	if got, _ := a.team.Board().Get(task.ID); got.Title != "Plan more" || got.Role != reopened.Role || got.Dir != reopened.Dir {
		t.Fatalf("edited = %+v", got)
	}
}

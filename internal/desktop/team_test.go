package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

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

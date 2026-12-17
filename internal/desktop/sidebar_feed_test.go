package desktop

import (
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// feedApp is a window on this machine with a pane waiting for the user, one
// at work and one that finished, and a second machine with its own.
func feedApp(t *testing.T) *App {
	t.Helper()
	a, front, back, _ := attentionApp(t)
	a.setStatuses(back, nil)
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "approve the edit?", int(time.Now().Unix()-120))})
	a.setStatuses(front, []rex.ProgramStatus{rec("larik", ps.Working, "refactoring", int(time.Now().Unix()))})
	a.hosts = map[string]*hostConn{
		localMachine: {m: machine{ID: localMachine, Name: "This Mac"}, state: connReady},
		"ssh:prod": {m: machine{ID: "ssh:prod", Name: "prod-box", Target: "prod"}, state: connReady,
			watch: sessionWatch{sessions: map[string]rex.SessionInfo{
				"r1": {ID: "r1", Program: "claude", Dir: "/srv/api", Status: []rex.ProgramStatus{rec("larik", ps.Blocked, "deploy?", int(time.Now().Unix()-300))}},
				"r2": {ID: "r2", Program: "claude", Dir: "/srv/web", Status: []rex.ProgramStatus{rec("larik", ps.Working, "", int(time.Now().Unix()-5))}},
				"r3": {ID: "r3", Program: "zsh", Shell: "zsh", Dir: "/srv", Idle: true},
				"r4": {ID: "r4", Program: "vim", Dir: "/srv", Exited: true},
			}}},
		"ssh:dev": {m: machine{ID: "ssh:dev", Name: "dev-vm", Target: "dev"}, state: connLost},
	}
	a.current = localMachine
	return a
}

func TestSidebarFeedGroupsAcrossMachines(t *testing.T) {
	a := feedApp(t)
	f := a.sidebarFeed(time.Now())
	if len(f.needs) != 2 || f.needs[0].machine != localMachine && f.needs[0].machine != "ssh:prod" {
		t.Fatalf("needs = %+v", f.needs)
	}
	if f.needs[0].state != ps.Blocked || f.needs[1].state != ps.Blocked {
		t.Fatalf("waiting rows first: %+v", f.needs)
	}
	if f.needs[0].at.Before(f.needs[1].at) {
		t.Fatalf("latest first: %v %v", f.needs[0].at, f.needs[1].at)
	}
	if len(f.machines) != 2 || f.machines[0].id != "ssh:dev" || f.machines[1].needs != 1 || f.machines[1].working != 1 {
		t.Fatalf("machines = %+v", f.machines)
	}
	if got := f.machines[1].summary(); got != "1 need you · 1 working" {
		t.Fatalf("summary = %q", got)
	}
}

func TestSidebarFeedRowsJump(t *testing.T) {
	sidebarTestPrefs(t)
	a := feedApp(t)
	f := a.sidebarFeed(time.Now())
	tt := ui.NewTester(a.view, 1100, 700)
	if !tt.HasText("Needs you · 2") || !tt.HasText("prod-box · 1 need you") {
		t.Fatal("sections missing")
	}
	// A click on a pane of this machine goes to it.
	back := a.tabs[1].Focus
	if err := tt.Click("Larik needs you"); err == nil && a.tab() != a.tabs[1] {
		t.Fatalf("a row of Needs you did not go to its pane (tab %d, focus %v)", a.active, back)
	}
	if err := tt.Click("dev-vm"); err != nil {
		t.Fatal(err)
	}
	// Every live pane of a connected machine is listed, not the exited.
	if rows := f.machines; len(rows) != 2 || len(rows[1].rows) != 3 || rows[1].rows[0].state != ps.Blocked || rows[1].rows[2].state != ps.Idle {
		t.Fatalf("remote panes = %+v", f.machines)
	}
}

func TestSidebarNeedsOnly(t *testing.T) {
	sidebarTestPrefs(t)
	a := feedApp(t)
	tt := ui.NewTester(a.view, 1100, 700)
	if err := tt.Click("Needs you only"); err != nil {
		t.Fatal(err)
	}
	if tt.HasText("dev-vm") || tt.HasText("This Mac") {
		t.Fatal("the filter left other sections")
	}
	if err := tt.Click("Needs you only"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("dev-vm") {
		t.Fatal("machines missing after the filter was off")
	}
}

// TestSidebarFeedScreenshot writes the sidebar to $LARIK_SIDEBAR_PNG, to look at.
func TestSidebarFeedScreenshot(t *testing.T) {
	path := os.Getenv("LARIK_SIDEBAR_PNG")
	if path == "" {
		t.Skip("set LARIK_SIDEBAR_PNG")
	}
	sidebarTestPrefs(t)
	a := feedApp(t)
	tt := ui.NewTester(a.view, 1100, 700)
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

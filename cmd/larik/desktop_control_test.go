package main

import (
	"path/filepath"
	"strings"
	"testing"

	"larik/internal/desktop"
)

func TestDesktopControlRejectsUnknownPaneKindBeforeConnecting(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	err := runDesktopControl([]string{"pane", "open", "missing"})
	if err == nil || !strings.Contains(err.Error(), "unknown pane kind") {
		t.Fatalf("unexpected result: %v", err)
	}
}

func TestDesktopControlPaneIDCannotBeOverriddenByFlag(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	err := runDesktopControl([]string{"pane", "7", "read", "--pane", "8"})
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -pane") {
		t.Fatalf("pane ID override was accepted: %v", err)
	}
}

func TestDesktopControlRunAndWaitFlagsAreCheckedBeforeConnecting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	// Desktop's own terminals set this to their window's socket; a test
	// must never reach a window the user has open.
	t.Setenv("LARIK_DESKTOP_CONTROL", filepath.Join(dir, "none.sock"))
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"pane", "open", "browser", "--run", "ls"}, "--run only works with: pane open terminal"},
		{[]string{"pane", "7", "send", "--run", "ls"}, "--run only works with: pane open terminal"},
		{[]string{"pane", "7", "read", "--until", "done"}, "only work with: pane <id> wait"},
		{[]string{"pane", "open", "terminal", "--timeout", "5"}, "only work with: pane <id> wait"},
		{[]string{"pane", "7", "status", "--new"}, "only work with: pane <id> wait"},
		{[]string{"pane", "7", "query", "--sql", "SELECT 1", "--execute"}, "--execute only works with: pane <id> draft"},
		{[]string{"pane", "7", "query", "--result", "data"}, "--result only works with: pane <id> results"},
		{[]string{"pane", "7", "draft", "--sql", "SELECT 1", "--timeout", "5"}, "only work with: pane <id> wait"},
	} {
		err := runDesktopControl(c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.args, err, c.want)
		}
	}
	// Valid forms get past the checks and only then fail to find a window.
	for _, args := range [][]string{
		{"pane", "open", "terminal", "--run", "ls"},
		{"pane", "7", "wait", "--until", "blocked", "--timeout", "5", "--new"},
		{"pane", "7", "status"},
	} {
		err := runDesktopControl(args)
		if err == nil || strings.Contains(err.Error(), "only work") || strings.Contains(err.Error(), "only works") {
			t.Errorf("%v: valid flags rejected: %v", args, err)
		}
	}
}

func TestDesktopControlReportToIsCheckedBeforeConnecting(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	t.Setenv("LARIK_DESKTOP_CONTROL", filepath.Join(dir, "none.sock"))
	t.Setenv("LARIK_DESKTOP_SESSION", "")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"pane", "open", "terminal", "--report-to", "3"}, "--report-to only works with"},
		{[]string{"pane", "7", "send", "--report-to", "3"}, "--report-to only works with"},
		{[]string{"pane", "open", "terminal", "--run", "ls", "--report-to", "abc"}, "needs a pane ID or self"},
		{[]string{"pane", "open", "terminal", "--run", "ls", "--report-to", "0"}, "needs a pane ID or self"},
		{[]string{"pane", "open", "terminal", "--run", "ls", "--report-to", "self"}, "needs a command run in a Larik Desktop terminal"},
	} {
		err := runDesktopControl(c.args)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: got %v, want %q", c.args, err, c.want)
		}
	}
	t.Setenv("LARIK_DESKTOP_SESSION", "abc123")
	for _, args := range [][]string{
		{"pane", "open", "terminal", "--run", "ls", "--report-to", "3"},
		{"pane", "open", "terminal", "--run", "ls", "--report-to", "self"},
	} {
		err := runDesktopControl(args)
		if err == nil || strings.Contains(err.Error(), "--report-to") {
			t.Errorf("%v: valid flags rejected: %v", args, err)
		}
	}
}

// pane <id> close|focus are workspace close|focus --pane <id>, and the ID
// in the command cannot be changed by a flag.
func TestDesktopControlPaneCloseAndFocus(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	t.Setenv("LARIK_DESKTOP_CONTROL", filepath.Join(dir, "none.sock"))
	for _, action := range []string{"close", "focus"} {
		err := runDesktopControl([]string{"pane", "7", action})
		if err == nil || strings.Contains(err.Error(), "unknown pane action") {
			t.Errorf("pane 7 %s: %v", action, err)
		}
		err = runDesktopControl([]string{"pane", "7", action, "--pane", "8"})
		if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -pane") {
			t.Errorf("pane 7 %s --pane 8 was accepted: %v", action, err)
		}
		err = runDesktopControl([]string{"workspace", action, "--pane", "8"})
		if err == nil || strings.Contains(err.Error(), "flag provided") {
			t.Errorf("workspace %s --pane 8: %v", action, err)
		}
	}
}

func TestParseTaskCommand(t *testing.T) {
	t.Setenv("LARIK_TASK_ID", "7")
	for _, tc := range []struct {
		args   []string
		op     string
		task   int
		action string
		bad    bool
	}{
		{args: []string{"list"}, op: "task.list"},
		{args: []string{"add", "--role", "engineer"}, op: "task.add"},
		{args: []string{"done", "--text", "ok"}, op: "task.do", task: 7, action: "done"},
		{args: []string{"3", "approve"}, op: "task.do", task: 3, action: "approve"},
		{args: []string{"3", "remove"}, op: "task.remove", task: 3},
		{args: []string{"3", "show"}, op: "task.list", task: 3},
		{args: []string{"3", "explode"}, bad: true},
		{args: []string{"x", "done"}, bad: true},
		{args: nil, bad: true},
	} {
		req := desktop.ControlRequest{}
		op, _, err := parseTaskCommand(&req, tc.args)
		if tc.bad {
			if err == nil {
				t.Errorf("%v: no error", tc.args)
			}
			continue
		}
		if err != nil || op != tc.op || req.Task != tc.task || req.Action != tc.action {
			t.Errorf("%v: op %q task %d action %q err %v", tc.args, op, req.Task, req.Action, err)
		}
	}
	t.Setenv("LARIK_TASK_ID", "")
	if _, _, err := parseTaskCommand(&desktop.ControlRequest{}, []string{"done"}); err == nil {
		t.Error("done with no task ID passed")
	}
}

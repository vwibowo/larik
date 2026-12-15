package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"larik/internal/agent"
	"larik/internal/lsp"
	"larik/internal/mcp"
)

// say runs a command handler, returning what it said and whether it
// failed.
func say(run func(info, fail func(string) tea.Cmd) tea.Cmd) (string, bool) {
	var out string
	failed := false
	run(func(s string) tea.Cmd { out = s; return nil }, func(s string) tea.Cmd { out, failed = s, true; return nil })
	return plain(out), failed
}

func TestMCPMarksEveryState(t *testing.T) {
	seen := map[string]mcp.State{}
	for _, s := range []mcp.State{mcp.StateConnecting, mcp.StateConnected, mcp.StateFailed, mcp.StateNeedsApproval, mcp.StateNeedsAuth, mcp.StateDisabled} {
		mark := mcpMark(s)
		if mark == "·" {
			t.Errorf("%s has no mark of its own", s)
		}
		if other, dup := seen[mark]; dup {
			t.Errorf("%s and %s share the mark %q", s, other, mark)
		}
		seen[mark] = s
	}
}

func TestLSPShowsEachServersLog(t *testing.T) {
	m := testModel(t)
	logs := filepath.Join(t.TempDir(), "elsewhere", "logs")
	m.opts.LSP = lsp.NewManager(map[string]lsp.ServerConfig{"fake": {Command: []string{"sh"}, Extensions: []string{".fake"}}}, t.TempDir(), "", logs)
	out, _ := say(func(info, _ func(string) tea.Cmd) tea.Cmd { return m.lspCommand(info) })
	if !strings.Contains(out, "log: "+tildePath(filepath.Join(logs, "lsp-fake.log"))) {
		t.Errorf("no log path of the manager's log dir:\n%s", out)
	}
	if strings.Contains(out, "lsp-<name>.log") {
		t.Errorf("still names a fixed log path:\n%s", out)
	}
}

func TestTasksShowsAResult(t *testing.T) {
	m := testModel(t)
	release := make(chan struct{})
	slow, err := m.agent.StartBackground("slow job", func(ctx context.Context, _ func(agent.Event)) (string, bool) {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)
	done, err := m.agent.StartBackground("quick job", func(context.Context, func(agent.Event)) (string, bool) {
		return "found 3 call sites", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.agent.WaitBackground(context.Background(), []string{done}); err != nil {
		t.Fatal(err)
	}
	tasks := func(args ...string) (string, bool) {
		return say(func(info, fail func(string) tea.Cmd) tea.Cmd { return m.tasksCommand(args, info, fail) })
	}

	if out, _ := tasks(); !strings.Contains(out, "/tasks show <id>") {
		t.Errorf("list has no hint:\n%s", out)
	}
	if out, failed := tasks("show", done); failed || !strings.Contains(out, "found 3 call sites") || !strings.Contains(out, "quick job") {
		t.Errorf("show done: failed=%v\n%s", failed, out)
	}
	if out, failed := tasks("show", slow); failed || !strings.Contains(out, "still running") {
		t.Errorf("show running: failed=%v\n%s", failed, out)
	}
	if _, failed := tasks("show", "nope"); !failed {
		t.Error("show of an unknown task did not fail")
	}
	if _, failed := tasks("bogus"); !failed {
		t.Error("an unknown subcommand did not fail")
	}
}

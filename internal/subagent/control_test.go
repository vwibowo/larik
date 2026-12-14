package subagent

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"larik/internal/agent"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
)

type controlProvider struct {
	scenario         string
	mu               sync.Mutex
	step             int
	id, review, root string
	t                *testing.T
}

func (*controlProvider) Name() string { return "fake" }
func (p *controlProvider) Stream(ctx context.Context, req llm.Request) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		p.mu.Lock()
		defer p.mu.Unlock()
		var msg llm.Message
		if strings.Contains(req.System, "Return a concise final report") {
			if len(toolResults(req)) == 0 {
				msg = replyTool("bash", `{"command":"printf child > a.txt"}`)
			} else {
				msg = text("child complete")
			}
		} else {
			results := toolResults(req)
			switch p.step {
			case 0:
				msg = replyTool("task", `{"action":"spawn","kind":"build","prompt":"Change a.txt"}`)
			case 1:
				for _, r := range results {
					if strings.HasPrefix(r.Content, "Started ") {
						p.id = strings.TrimPrefix(r.Content, "Started ")
					}
				}
				msg = replyTool("task", fmt.Sprintf(`{"action":"wait","id":%q}`, p.id))
			case 2:
				if b, _ := os.ReadFile(filepath.Join(p.root, "a.txt")); string(b) != "dirty parent\n" {
					p.t.Error("writer changed parent before review")
				}
				msg = replyTool("task", fmt.Sprintf(`{"action":"diff","id":%q}`, p.id))
			case 3:
				for _, r := range results {
					if strings.HasPrefix(r.Content, "Review: ") {
						p.review = strings.Fields(r.Content)[1]
					}
				}
				if p.scenario == "stale" {
					p.review = "stale"
				}
				if p.scenario == "conflict" {
					os.WriteFile(filepath.Join(p.root, "a.txt"), []byte("human change"), 0644)
				}
				msg = replyTool("task", fmt.Sprintf(`{"action":"integrate","id":%q,"review":%q}`, p.id, p.review))
			default:
				msg = text("done")
			}
			p.step++
		}
		stop := llm.StopEnd
		if len(msg.ToolUses()) > 0 {
			stop = llm.StopToolUse
		}
		yield(llm.StreamEvent{Type: llm.EventDone, Message: msg, StopReason: stop, Usage: llm.Usage{Input: 3, Output: 1}}, nil)
	}
}
func replyTool(name, input string) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockToolUse, ID: llm.NewCallID("call"), Name: name, Input: json.RawMessage(input)}}}
}
func TestControlWriterReviewAndIntegration(t *testing.T) {
	for _, scenario := range []string{"integrate", "stale", "conflict"} {
		t.Run(scenario, func(t *testing.T) { testControlWriter(t, scenario) })
	}
}
func testControlWriter(t *testing.T, scenario string) {
	root := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("%v: %s", e, out)
		}
	}
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("dirty parent\n"), 0644)
	os.WriteFile(filepath.Join(root, "untouched.txt"), []byte("untracked"), 0644)
	s, e := session.Create(t.TempDir(), session.Meta{Cwd: root, Model: "m"})
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := &controlProvider{root: root, t: t, scenario: scenario}
	supervisor := &Control{Root: root, WorktreeRoot: t.TempDir(), StatePath: s.Path + ".tasks.json"}
	a := agent.New(agent.Options{Provider: p, Model: "m", Cwd: root, Session: s, Tools: agent.CoreTools(nil), TaskControl: supervisor, Perms: permission.NewChecker(permission.ModeBuild, permission.Rules{}, root), NoAutoCompact: true})
	defer a.StopAllBackground()
	failures := 0
	for ev := range a.Run(context.Background(), "implement") {
		if ev.Kind == agent.EvPermission {
			ev.Reply <- agent.PermissionReply{}
		}
		if ev.Kind == agent.EvToolEnd && ev.IsError {
			failures++
			if scenario == "integrate" {
				t.Errorf("tool failed: %s", ev.Output)
			}
		}
	}
	if p.review == "" {
		t.Fatal("no review hash")
	}
	expected := "child"
	if scenario == "stale" {
		expected = "dirty parent\n"
	}
	if scenario == "conflict" {
		expected = "human change"
	}
	if scenario != "integrate" && failures != 1 {
		t.Fatalf("expected one rejected integration, got %d", failures)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != expected {
		t.Fatalf("integration: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "untouched.txt")); string(b) != "untracked" {
		t.Fatal("parent untracked file lost")
	}
	st, e := session.Load(s.Path)
	if e != nil {
		t.Fatal(e)
	}
	if st.DelegatedTasks != 1 || st.Delegated.Input != 6 {
		t.Fatalf("delegated accounting: %d %+v", st.DelegatedTasks, st.Delegated)
	}
}

func TestMalformedTaskStateNeverPublishesPartialState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tasks.json")
	os.WriteFile(path, []byte(`{"bg-1":`), 0600)
	c := &Control{StatePath: path}
	for i := 0; i < 2; i++ {
		if e := c.load(); e == nil {
			t.Fatal("invalid task state accepted")
		}
		if c.changes != nil {
			t.Fatal("partial state published")
		}
	}
	os.WriteFile(path, []byte(`{}`), 0600)
	if e := c.load(); e != nil {
		t.Fatal(e)
	}
}

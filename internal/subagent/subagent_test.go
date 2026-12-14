package subagent

import (
	"context"
	"encoding/json"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"larik/internal/agent"
	"larik/internal/checkpoint"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/tools"
)

// funcProvider answers each request with respond(req), so parallel
// children get deterministic replies regardless of scheduling.
type funcProvider struct {
	respond func(req llm.Request) llm.Message
	// gate, if set, blocks child requests until it closes or ctx ends,
	// the way a slow real provider would honor cancellation.
	gate chan struct{}
	mu   sync.Mutex
	reqs []llm.Request
}

func (f *funcProvider) Name() string { return "fake" }
func (f *funcProvider) Stream(ctx context.Context, req llm.Request) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		if f.gate != nil && isChild(req) {
			select {
			case <-f.gate:
			case <-ctx.Done():
				yield(llm.StreamEvent{}, ctx.Err())
				return
			}
		}
		msg := f.respond(req)
		msg.Role, msg.Model = llm.RoleAssistant, req.Model
		stop := llm.StopEnd
		if len(msg.ToolUses()) > 0 {
			stop = llm.StopToolUse
		}
		yield(llm.StreamEvent{Type: llm.EventDone, Message: msg, StopReason: stop, Usage: llm.Usage{Input: 10, Output: 5}}, nil)
	}
}

func (f *funcProvider) requests() []llm.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.Request(nil), f.reqs...)
}

// parentRequests leaves out subagents' requests, which interleave with the
// parent's when a background child is running.
func (f *funcProvider) parentRequests() []llm.Request {
	var out []llm.Request
	for _, r := range f.requests() {
		if !isChild(r) {
			out = append(out, r)
		}
	}
	return out
}

func use(id, name, input string) llm.Block {
	return llm.Block{Type: llm.BlockToolUse, ID: id, Name: name, Input: json.RawMessage(input)}
}

func text(s string) llm.Message { return llm.Message{Blocks: []llm.Block{llm.TextBlock(s)}} }

func toolResults(req llm.Request) []llm.Block {
	last := req.Messages[len(req.Messages)-1]
	var out []llm.Block
	for _, b := range last.Blocks {
		if b.Type == llm.BlockToolResult {
			out = append(out, b)
		}
	}
	return out
}

// isChild tells a task child's request from the parent's by the line
// Control adds to every child's system prompt.
func isChild(req llm.Request) bool {
	return strings.Contains(req.System, "Return a concise final report")
}

// newParent takes any llm.Provider, so a test that needs the provider to
// fail a request can supply its own instead of funcProvider.
func newParent(t *testing.T, fp llm.Provider, mode permission.Mode) (*agent.Agent, string, *session.Session) {
	t.Helper()
	dir := t.TempDir()
	sess, err := session.Create(filepath.Join(dir, "sessions"), session.Meta{Cwd: dir, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	a := agent.New(agent.Options{
		Provider:    fp,
		Model:       "m",
		Cwd:         dir,
		Tools:       tools.NewRegistry(tools.Bash{}, agent.ContextTool{}, &Control{}),
		Perms:       permission.NewChecker(mode, permission.Rules{}, dir),
		Session:     sess,
		Checkpoints: checkpoint.New(filepath.Join(dir, "ckpt"), dir),
	})
	return a, dir, sess
}

func drain(ch <-chan agent.Event, allow bool) []agent.Event {
	var evs []agent.Event
	for e := range ch {
		if e.Kind == agent.EvPermission {
			e.Reply <- agent.PermissionReply{Allow: allow}
		}
		evs = append(evs, e)
	}
	return evs
}

func TestDefinitions(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		os.MkdirAll(root, 0o755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0o644)
	}
	write("reviewer.md", "---\nname: reviewer\ndescription: Reviews diffs for bugs\ntools: Read, Grep, Glob, mcp__github\nmodel: sonnet\n---\nYou review code.\n")
	write("explore.md", "---\ndescription: My explore override\ntools: [read]\n---\nCustom explore.\n")
	write("nodesc.md", "---\nname: nodesc\n---\nx\n")
	write("notes.txt", "ignored")
	set := Discover([]string{root})

	r, ok := set.Get("reviewer")
	if !ok || r.Model != "sonnet" || r.Prompt != "You review code." || strings.Join(r.Tools, "|") != "Read|Grep|Glob|mcp__github" {
		t.Fatalf("reviewer = %+v", r)
	}
	for tool, want := range map[string]bool{"read": true, "grep": true, "bash": false, "mcp__github__get_issue": true, "mcp__githubx__a": false} {
		if got := r.toolAllowed(tool); got != want {
			t.Errorf("toolAllowed(%s)=%v", tool, got)
		}
	}
	editor := Definition{Tools: []string{"Read", "Edit"}}
	claude := Definition{Tools: []string{"MultiEdit"}}
	if !editor.toolAllowed("multi_edit") || !claude.toolAllowed("multi_edit") || claude.toolAllowed("edit") {
		t.Error("Edit should allow multi_edit, and MultiEdit should name it")
	}
	if e, _ := set.Get("explore"); e.Description != "My explore override" || strings.Join(e.Tools, ",") != "read" {
		t.Errorf("user definition should override builtin: %+v", e)
	}
	if _, ok := set.Get("general-purpose"); !ok {
		t.Error("builtin missing")
	}
	if len(set.Warnings) != 1 || !strings.Contains(set.Warnings[0], "description is required") {
		t.Errorf("warnings = %v", set.Warnings)
	}
}

// namedTool is a do-nothing tool with a given name.
type namedTool string

func (n namedTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: string(n), Schema: json.RawMessage(`{"type":"object"}`)}
}
func (namedTool) ReadOnly() bool { return true }
func (namedTool) Run(context.Context, *tools.Env, json.RawMessage) tools.Result {
	return tools.Result{}
}

func TestChildToolsDoNotSpecialCaseBrowserTools(t *testing.T) {
	// memory and ask_user are the main agent's alone, whatever the
	// definition lists.
	parent := tools.NewRegistry(namedTool("read"), namedTool("browser_navigate"), namedTool("browser_click"), namedTool("memory"), namedTool("ask_user"))
	names := func(def Definition) string {
		var out []string
		for _, s := range Tools(parent, def).Specs() {
			out = append(out, s.Name)
		}
		slices.Sort(out)
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		tools []string
		want  string
	}{
		{[]string{"read"}, "read"},
		{[]string{"*"}, "browser_click,browser_navigate,read"},
		{[]string{"read", "browser"}, "read"},
		{[]string{"browser_navigate"}, "browser_navigate"},
	} {
		if got := names(Definition{Tools: c.tools}); got != c.want {
			t.Errorf("tools %v: got %s, want %s", c.tools, got, c.want)
		}
	}
}

func TestChildToolsCarryAllowedDeferredTools(t *testing.T) {
	parent := tools.NewRegistry(namedTool("read")).Defer(namedTool("mcp__github__create_issue"), namedTool("mcp__slack__send"))
	specs := func(def Definition) (string, int) {
		reg := Tools(parent, def)
		var out []string
		for _, s := range reg.Specs() {
			out = append(out, s.Name)
		}
		slices.Sort(out)
		return strings.Join(out, ","), len(reg.Deferred())
	}
	// No tool list: everything, still deferred.
	if got, n := specs(Definition{}); got != "call_tool,read,tool_search" || n != 2 {
		t.Errorf("default definition: %s, %d deferred", got, n)
	}
	// Only one server allowed: just its tools are searchable.
	reg := Tools(parent, Definition{Tools: []string{"read", "mcp__github"}})
	if len(reg.Deferred()) != 1 || !reg.IsDeferred("mcp__github__create_issue") {
		t.Errorf("a definition naming one server: %d deferred", len(reg.Deferred()))
	}
	if _, ok := reg.Get("mcp__slack__send"); ok {
		t.Error("a tool the definition doesn't allow must not be reachable through call_tool")
	}
	// No MCP tools allowed: no search tools either.
	if got, n := specs(Definition{Tools: []string{"read"}}); got != "read" || n != 0 {
		t.Errorf("a definition without MCP tools: %s, %d deferred", got, n)
	}
}

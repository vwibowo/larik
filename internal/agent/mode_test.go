package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

type modeProvider struct {
	fake
	requests []provider.Request
}

func (f *modeProvider) Send(ctx context.Context, r provider.Request, text func(string)) (*provider.Response, error) {
	f.requests = append(f.requests, r)
	return f.fake.Send(ctx, r, text)
}

func TestPlanReadOnlyLoopAndBuildTransition(t *testing.T) {
	work, state := t.TempDir(), t.TempDir()
	t.Setenv("LARIK_ROOK_HOME", state)
	if err := os.WriteFile(filepath.Join(work, "source.txt"), []byte("existing code"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := session.Open(filepath.Join(state, "session"))
	if err != nil {
		t.Fatal(err)
	}
	p := &modeProvider{fake: fake{script: []*provider.Response{
		{Calls: []provider.Call{
			{ID: "read", Name: "read_file", Arguments: `{"path":"source.txt"}`},
			{ID: "write", Name: "bash", Arguments: `{"command":"touch forbidden"}`},
			{ID: "spawn", Name: "subagents", Arguments: `{}`},
			{ID: "mcp", Name: "mcp", Arguments: `{}`},
		}},
		{Reply: "Here is the plan."},
		{Calls: []provider.Call{{ID: "build", Name: "bash", Arguments: `{"command":"printf built > built.txt"}`}}},
		{Reply: "Implemented."},
	}}}
	cfg := config.Default()
	cfg.Workdir, cfg.Mode, cfg.Subagents.Enabled = work, "plan", true
	a := New(cfg, p, s, "system")
	snap := &slowSnap{done: make(chan struct{})}
	a.Snap = snap
	if _, err := a.Submit(context.Background(), "inspect and plan"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-snap.done:
		t.Fatal("Plan must not checkpoint the workspace")
	default:
	}
	if a.planWorkspace != nil {
		t.Fatal("workspace handle retained after turn")
	}
	if len(p.requests) != 2 {
		t.Fatal(len(p.requests))
	}
	for _, req := range p.requests {
		if !strings.Contains(req.Instructions, "Current mode: PLAN") {
			t.Fatal(req.Instructions)
		}
		if len(req.Tools) != 3 {
			t.Fatalf("unexpected tools: %+v", req.Tools)
		}
		for _, tool := range req.Tools {
			if tool.Name != "read_file" && tool.Name != "list_files" && tool.Name != "search_files" {
				t.Fatal(tool.Name)
			}
		}
	}
	transcript := ""
	for _, item := range s.Items {
		transcript += string(item)
	}
	for _, want := range []string{"existing code", "tool bash is not permitted", "tool subagents is not permitted", "tool mcp is not permitted"} {
		if !strings.Contains(transcript, want) {
			t.Fatalf("missing %q in %s", want, transcript)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "forbidden")); !os.IsNotExist(err) {
		t.Fatal("Plan executed bash")
	}
	a.Snap = nil
	if err := a.SetMode("build"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Submit(context.Background(), "implement"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.requests[2].Instructions, "Current mode: BUILD") || p.requests[2].Tools[0].Name != "bash" {
		t.Fatal(p.requests[2])
	}
	if data, err := os.ReadFile(filepath.Join(work, "built.txt")); err != nil || string(data) != "built" {
		t.Fatalf("%q %v", data, err)
	}
}

func TestModeValidationAndDelegatedRejection(t *testing.T) {
	a, _ := newAgent(t, &delegate{})
	if err := a.SetMode("plan"); err == nil {
		t.Fatal("delegated Plan accepted")
	}
	if err := a.SetMode("invalid"); err == nil {
		t.Fatal("invalid mode accepted")
	}
	a.Cfg.Mode = "plan"
	if _, err := a.Submit(context.Background(), "go"); err == nil || !strings.Contains(err.Error(), "delegated") {
		t.Fatal(err)
	}
	a.Cfg.Mode = "build"
	a.taskContext = context.Background()
	if err := a.SetMode("plan"); err == nil {
		t.Fatal("changed mode during task")
	}
}

func TestPlanDispatchFailsClosedWithoutWorkspace(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.Cfg.Mode = "plan"
	if got := a.runCall(context.Background(), 1, provider.Call{Name: "bash", Arguments: `{"command":"exit 0"}`}); !strings.Contains(got, "not permitted") {
		t.Fatal(got)
	}
	if got := a.runCall(context.Background(), 1, provider.Call{Name: "read_file", Arguments: `{"path":"x"}`}); !strings.Contains(got, "unavailable") {
		t.Fatal(got)
	}
}

func TestPlanWorkspaceBoundaries(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.Cfg.Mode = "plan"
	t.Setenv("LARIK_ROOK_HOME", t.TempDir())
	for name, text := range map[string]string{"ok.txt": "visible", "blocked.txt": "DENIED_MARKER", ".env": "SECRET_MARKER"} {
		if err := os.WriteFile(filepath.Join(a.Cfg.Workdir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a.Cfg.Sandbox.DenyRead = []string{filepath.Join(a.Cfg.Workdir, "blocked.txt")}
	if err := os.Symlink("ok.txt", filepath.Join(a.Cfg.Workdir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	w, err := a.openPlanWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	a.planWorkspace = w
	for _, args := range []string{`{"path":"blocked.txt"}`, `{"path":".env"}`, `{"path":"../ok.txt"}`, `{"path":"link.txt"}`} {
		got := a.runCall(context.Background(), 1, provider.Call{Name: "read_file", Arguments: args})
		if !strings.HasPrefix(got, "read-only tool:") {
			t.Fatalf("path was not rejected: %s: %s", args, got)
		}
	}
	got := a.runCall(context.Background(), 1, provider.Call{Name: "search_files", Arguments: `{"query":"MARKER"}`})
	if strings.Contains(got, "DENIED_MARKER") || strings.Contains(got, "SECRET_MARKER") {
		t.Fatal(got)
	}
	if err := a.SetMode("build"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetMode("plan"); err != nil {
		t.Fatal(err)
	}
	if got := a.runCall(context.Background(), 1, provider.Call{Name: "read_file", Arguments: `{"path":"ok.txt"}`}); !strings.Contains(got, "visible") {
		t.Fatal(got)
	}
}

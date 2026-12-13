package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"larik/internal/checkpoint"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/tools"
)

func TestFreehandPlanBashAndUndo(t *testing.T) {
	dir, configDir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tracked.txt"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "tracked.txt"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	for path, instructions := range map[string]string{
		filepath.Join(dir, "AGENTS.md"):       "Project instructions.",
		filepath.Join(configDir, "AGENTS.md"): "Personal instructions.",
	} {
		if err := os.WriteFile(path, []byte(instructions), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	p := &fakeProvider{script: []llm.Message{
		assistant(
			toolUse("read", "read", `{"path":"tracked.txt"}`),
			toolUse("blocked", "bash", `{"command":"printf banned > tracked.txt"}`),
			toolUse("write", "write", `{"path":"other.txt","content":"banned"}`),
		),
		assistant(toolUse("plan", "exit_plan_mode", `{"plan":"Update the tracked file."}`)),
		assistant(toolUse("approved", "bash", `{"command":"printf updated > tracked.txt"}`)),
		assistant(toolUse("denied", "bash", `{"command":"printf bypassed > tracked.txt"}`)),
		assistant(llm.TextBlock("done")),
	}}
	perms := permission.NewChecker(permission.ModePlan, permission.Rules{}, dir)
	registry := FreehandTools(nil)
	a := New(Options{
		Freehand: true, Provider: p, Model: "m", Cwd: dir,
		Tools: registry, System: BuildFreehandPrompt(dir, dir, configDir),
		Perms: perms, Execution: tools.ExecTools,
		Checkpoints: checkpoint.New(t.TempDir(), dir),
	})

	var asks []string
	for ev := range a.Run(context.Background(), "change tracked.txt") {
		if ev.Kind == EvPermission {
			asks = append(asks, ev.ToolName)
			ev.Reply <- PermissionReply{Allow: len(asks) <= 2, Mode: permission.ModeDefault}
		}
	}
	if got := strings.Join(asks, ","); got != "exit_plan_mode,bash,bash" {
		t.Errorf("permission prompts = %q", got)
	}
	for _, id := range []string{"blocked", "write", "denied"} {
		if r := resultOf(p, id); !r.IsError {
			t.Errorf("result for %s = %+v", id, r)
		}
	}
	if r := resultOf(p, "read"); r.IsError || !strings.Contains(r.Content, "original") {
		t.Errorf("plan-mode read = %+v", r)
	}
	if got := a.Execution(); got != tools.ExecTools {
		t.Errorf("execution = %s, want direct tools", got)
	}
	first := p.requests[0]
	for _, req := range p.requests {
		if req.System != first.System || !reflect.DeepEqual(req.Tools, first.Tools) {
			t.Fatal("prompt prefix changed after Plan mode approval")
		}
	}
	if !reflect.DeepEqual(first.Tools, registry.Specs()) {
		t.Errorf("tools = %q, want %q", declaredNames(first.Tools), declaredNames(registry.Specs()))
	}
	if !strings.Contains(first.System, "Project instructions.") || !strings.Contains(first.System, "Personal instructions.") ||
		strings.Contains(first.System, instructionsNote) || strings.Contains(first.System, "Using tools") {
		t.Errorf("system prompt = %q", first.System)
	}

	path := filepath.Join(dir, "tracked.txt")
	if b, err := os.ReadFile(path); err != nil || string(b) != "updated" {
		t.Fatalf("file after run = %q, %v", b, err)
	}
	if _, err := a.Undo(); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "original" {
		t.Fatalf("file after undo = %q, %v", b, err)
	}
}

func TestFreehandRecoversTruncatedBashOutputWithTokenSaverOff(t *testing.T) {
	dir := t.TempDir()
	sess, err := session.Create(t.TempDir(), session.Meta{Cwd: dir, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	p := &fakeProvider{script: []llm.Message{
		assistant(toolUse("short", "bash", `{"command":"printf short"}`)),
		assistant(toolUse("long", "bash", `{"command":"printf x >> runs; printf '%040000dMIDDLE%040000d' 1 2"}`)),
		assistant(toolUse("middle", "raw_output", `{"tool_call_id":"long","offset":40000,"limit":6}`)),
		assistant(llm.TextBlock("done")),
	}}
	a := New(Options{
		Freehand: true,
		Cwd:      dir,
		Model:    "m",
		Provider: p,
		Tools:    FreehandTools(tools.Addons{tools.AddonRawOutput}),
		Perms:    permission.NewChecker(permission.ModeDefault, permission.Rules{}, dir),
		Session:  sess,
	})
	drain(a.Run(context.Background(), "inspect the middle of the long command's output"), PermissionReply{Allow: true})

	if r := resultOf(p, "long"); r.IsError || strings.Contains(r.Content, "MIDDLE") ||
		!strings.Contains(r.Content, "raw_output tool_call_id=long") {
		t.Fatalf("long Bash preview did not truncate and point to raw output (size=%d, error=%v)", len(r.Content), r.IsError)
	}
	if r := resultOf(p, "middle"); r.IsError || !strings.Contains(r.Content, "MIDDLE\n[next_offset=40006]") {
		t.Fatalf("raw output = %+v", r)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "runs")); err != nil || string(got) != "x" {
		t.Fatalf("long command should run once: %q, %v", got, err)
	}
	if _, err := os.Stat(session.RawPath(sess.Path, "short")); !os.IsNotExist(err) {
		t.Fatalf("short output should not leave a capture file: %v", err)
	}
}

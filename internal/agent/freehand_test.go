package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/tools"
)

func TestFreehandPlanBashAndUndo(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	os.WriteFile(path, []byte("original"), 0600)
	p := &fakeProvider{script: []llm.Message{assistant(toolUse("read", "bash", `{"command":"cat file.txt"}`), toolUse("blocked", "bash", `{"command":"echo changed > file.txt"}`)), assistant(llm.TextBlock("plan"))}}
	a := New(Options{Provider: p, Model: "m", Cwd: dir, Tools: CoreTools(nil), Perms: permission.NewChecker(permission.ModePlan, permission.Rules{}, dir)})
	drain(a.Run(context.Background(), "plan a change"), PermissionReply{})
	if got, _ := os.ReadFile(path); string(got) != "original" {
		t.Fatal("plan changed the file")
	}
	if a.Perms().Mode() != permission.ModePlan {
		t.Fatal("model changed mode")
	}
	if r := resultOf(p, "read"); r.IsError || !strings.Contains(r.Content, "original") {
		t.Fatalf("read: %+v", r)
	}
	if r := resultOf(p, "blocked"); !r.IsError {
		t.Fatal("write was not denied")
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
		Cwd:      dir,
		Model:    "m",
		Provider: p,
		Tools:    CoreTools(tools.Addons{tools.AddonRawOutput}),
		Perms:    permission.NewChecker(permission.ModeBuild, permission.Rules{}, dir),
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

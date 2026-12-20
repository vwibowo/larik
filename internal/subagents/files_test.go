package subagents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"larik-rook/internal/provider"
)

func fixtureWorkspace(t *testing.T) (*Workspace, string) {
	t.Helper()
	root := t.TempDir()
	if e := os.WriteFile(filepath.Join(root, "source.go"), []byte("package fixture\n// needle evidence\n"), 0o600); e != nil {
		t.Fatal(e)
	}
	w, e := NewWorkspace(root, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { w.Close() })
	return w, root
}
func TestReadOnlyCapabilitiesAndLineReferences(t *testing.T) {
	w, root := fixtureWorkspace(t)
	before, _ := os.ReadFile(filepath.Join(root, "source.go"))
	for _, tc := range []struct{ name, args, want string }{{"read_file", `{"path":"source.go","start_line":2,"lines":1}`, "2: // needle evidence"}, {"list_files", `{}`, "source.go"}, {"search_files", `{"query":"needle"}`, "source.go:2:"}, {"bash", `{"command":"rm source.go"}`, "not permitted"}, {"write_file", `{"path":"source.go","content":"changed"}`, "not permitted"}, {"subagents", `{}`, "not permitted"}} {
		got := w.Execute(context.Background(), provider.Call{Name: tc.name, Arguments: tc.args})
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
	after, _ := os.ReadFile(filepath.Join(root, "source.go"))
	if string(after) != string(before) {
		t.Fatal("worker modified a file")
	}
}
func TestPathsSecretsLinksAndSpecialFilesAreDenied(t *testing.T) {
	w, root := fixtureWorkspace(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("SENSITIVE-SENTINEL"), 0o600)
	_ = os.WriteFile(filepath.Join(root, ".env"), []byte("SENSITIVE-SENTINEL"), 0o600)
	_ = os.MkdirAll(filepath.Join(root, ".git"), 0o700)
	_ = os.WriteFile(filepath.Join(root, ".git", "config"), []byte("SENSITIVE-SENTINEL"), 0o600)
	_ = os.Symlink(outside, filepath.Join(root, "outside-link"))
	_ = os.Symlink(".env", filepath.Join(root, "inside-link"))
	_ = os.Symlink(".git", filepath.Join(root, "linked-dir"))
	_ = os.Link(filepath.Join(root, ".env"), filepath.Join(root, "hard-link"))
	_ = syscall.Mkfifo(filepath.Join(root, "pipe"), 0o600)
	for _, p := range []string{"../secret.txt", outside, ".env", ".git/config", "inside-link", "outside-link", "linked-dir/config", "hard-link", "pipe"} {
		start := time.Now()
		text := w.Execute(context.Background(), provider.Call{Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q}`, p)})
		if !strings.Contains(text, "read-only tool:") || strings.Contains(text, "SENSITIVE-SENTINEL") {
			t.Fatalf("read allowed protected path %q: %q", p, text)
		}
		if time.Since(start) > time.Second {
			t.Fatal("special file blocked the worker")
		}
	}
	result := w.Execute(context.Background(), provider.Call{Name: "search_files", Arguments: `{"query":"SENSITIVE-SENTINEL"}`})
	if strings.Contains(result, "SENSITIVE-SENTINEL") {
		t.Fatal("search leaked a protected file")
	}
}
func TestAdditionalParentReadDenyIsInherited(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private")
	_ = os.Mkdir(private, 0o700)
	_ = os.WriteFile(filepath.Join(private, "data.txt"), []byte("SENSITIVE-SENTINEL"), 0o600)
	w, e := NewWorkspace(root, []string{private})
	if e != nil {
		t.Fatal(e)
	}
	defer w.Close()
	got := w.Execute(context.Background(), provider.Call{Name: "read_file", Arguments: `{"path":"private/data.txt"}`})
	if strings.Contains(got, "SENSITIVE-SENTINEL") || !strings.Contains(got, "protected") {
		t.Fatal(got)
	}
	if _, e := NewWorkspace(private, []string{private}); e == nil {
		t.Fatal("protected state folder accepted as workspace")
	}
}
func TestOutputAndSearchAreBounded(t *testing.T) {
	w, root := fixtureWorkspace(t)
	_ = os.WriteFile(filepath.Join(root, "large.txt"), []byte(strings.Repeat("needle ", 10000)), 0o600)
	result := w.Execute(context.Background(), provider.Call{Name: "read_file", Arguments: `{"path":"large.txt"}`})
	if len(result) > MaxToolOutput+30 || !strings.Contains(result, "truncated") {
		t.Fatal("unbounded output")
	}
	_ = os.WriteFile(filepath.Join(root, "oversized.txt"), make([]byte, MaxFileBytes+1), 0o600)
	result = w.Execute(context.Background(), provider.Call{Name: "read_file", Arguments: `{"path":"oversized.txt"}`})
	if !strings.Contains(result, "512 KiB") {
		t.Fatal(result)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := w.Execute(ctx, provider.Call{Name: "search_files", Arguments: `{"query":"needle"}`}); !strings.Contains(got, "cancelled") {
		t.Fatal(got)
	}
}

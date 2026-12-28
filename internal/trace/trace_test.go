package trace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNilWriterIsSafe(t *testing.T) {
	w, err := Open(t.TempDir(), Off, 0, "t", nil)
	if err != nil || w != nil {
		t.Fatalf("%v %v", w, err)
	}
	w.Emit(Event{Type: "x"})
	if w.Full() || w.NewSpan() != "" || w.Close() != nil {
		t.Fatal("nil writer did something")
	}
	if _, err := Open(t.TempDir(), "loud", 0, "t", nil); err == nil {
		t.Fatal("bad level accepted")
	}
}

func TestScrubAndMeta(t *testing.T) {
	t.Setenv("SOME_API_KEY", "env-secret-value-123")
	AddSecret("registered-key-abcdef")
	dir := t.TempDir()
	w, err := Open(dir, Full, 0, "t1", []string{"explicit-secret-999"})
	if err != nil {
		t.Fatal(err)
	}
	w.Emit(Event{Type: "tool_end", Data: map[string]any{
		"result": "a env-secret-value-123 b registered-key-abcdef c explicit-secret-999",
		"raw":    json.RawMessage(`{"k":"registered-key-abcdef"}`),
		"short":  "1"}})
	w.Close()
	b, _ := os.ReadFile(filepath.Join(dir, File))
	for _, s := range []string{"env-secret-value-123", "registered-key-abcdef", "explicit-secret-999"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("not scrubbed: %s in %s", s, b)
		}
	}
	if !json.Valid(b[:len(b)-1]) || strings.Count(string(b), "[redacted]") != 4 {
		t.Fatalf("line = %s", b)
	}

	dir = t.TempDir()
	w, _ = Open(dir, Meta, 0, "t2", nil)
	w.Emit(Event{Type: "tool_start", Data: map[string]any{"name": "bash", "command": "rm -rf secret-dir",
		"items": []map[string]any{{"role": "user", "text": "hello there"}}, "n": 3}})
	w.Close()
	b, _ = os.ReadFile(filepath.Join(dir, File))
	if strings.Contains(string(b), "secret-dir") || strings.Contains(string(b), "hello there") ||
		!strings.Contains(string(b), `"name":"bash"`) || !strings.Contains(string(b), `"role":"user"`) || !strings.Contains(string(b), `"n":3`) {
		t.Fatalf("meta line = %s", b)
	}
}

func TestRotationAndRead(t *testing.T) {
	dir := t.TempDir()
	w, _ := Open(dir, Full, 1, "t", nil)
	big := strings.Repeat("x", 300<<10)
	for range 5 {
		w.Emit(Event{Type: "tool_end", Data: map[string]any{"result": big}})
	}
	w.Close()
	if _, err := os.Stat(filepath.Join(dir, Rotated)); err != nil {
		t.Fatal("did not rotate")
	}
	st, _ := os.Stat(filepath.Join(dir, File))
	if st.Size() > 1<<20 {
		t.Fatalf("trace is %d bytes", st.Size())
	}
	p, err := Read(dir, 0)
	if err != nil || len(p.Events) == 0 || p.Next != st.Size() {
		t.Fatalf("read %+v %v", p.Next, err)
	}

	// A partial last line is left for the next read; an offset past the end resets.
	f, _ := os.OpenFile(filepath.Join(dir, File), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"type":"half"`)
	f.Close()
	p2, _ := Read(dir, p.Next)
	if len(p2.Events) != 0 || p2.Next != p.Next {
		t.Fatalf("partial line consumed: %+v", p2)
	}
	if p3, _ := Read(dir, 1<<40); !p3.Reset {
		t.Fatal("no reset past the end")
	}
	if p4, _ := Read(t.TempDir(), 0); len(p4.Events) != 0 {
		t.Fatal("missing trace not empty")
	}
}

func TestEnvHandsTheTraceToAnotherProcess(t *testing.T) {
	dir := t.TempDir()
	if env := (*Writer)(nil).Env("x"); len(env) != 4 || env[0] != EnvPath+"=" {
		t.Fatalf("untraced env = %v", env)
	}
	owner, err := Open(dir, Meta, 1, "t9", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, kv := range owner.Env("t9.4") {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	child, parent := FromEnv([]string{"server-token-123456"})
	if child == nil || parent != "t9.4" {
		t.Fatalf("FromEnv = %v %q", child, parent)
	}
	span := child.NewSpan()
	if !strings.HasPrefix(span, "t9.p") || span == owner.NewSpan() {
		t.Fatalf("child span %q can collide with the owner's", span)
	}
	child.Emit(Event{Type: "mcp_start", Span: span, Parent: parent, Data: map[string]any{"server": "s", "arguments": "server-token-123456"}})
	child.Close()
	owner.Emit(Event{Type: "after"})
	owner.Close()
	p, err := Read(dir, 0)
	if err != nil || len(p.Events) != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	var e Event
	_ = json.Unmarshal(p.Events[0], &e)
	if e.Task != "t9" || e.Parent != "t9.4" || e.Data["server"] != "s" || strings.Contains(string(p.Events[0]), "server-token") {
		t.Fatalf("appended event = %s", p.Events[0])
	}

	t.Setenv(EnvPath, filepath.Join(dir, "other.jsonl")) // only ever a trace file
	if w, _ := FromEnv(nil); w != nil {
		t.Fatal("appended to a file that is not a trace")
	}
	t.Setenv(EnvPath, filepath.Join(t.TempDir(), File)) // and never one it would create
	if w, _ := FromEnv(nil); w != nil {
		t.Fatal("created a trace")
	}
}

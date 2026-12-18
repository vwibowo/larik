package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

// fake scripts model replies: each Send pops the next response.
type fake struct {
	script []*provider.Response
	seen   [][]provider.Item
}

func (f *fake) Send(_ context.Context, r provider.Request, _ func(string)) (*provider.Response, error) {
	f.seen = append(f.seen, append([]provider.Item(nil), r.Items...))
	next := f.script[0]
	f.script = f.script[1:]
	return next, nil
}
func (f *fake) User(t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "user", "text": t})
	return b
}
func (f *fake) ToolResult(id, t string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "tool", "id": id, "text": t})
	return b
}

func TestLoopRunsBashAndAppendsMeter(t *testing.T) {
	dir := t.TempDir()
	s, err := session.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{script: []*provider.Response{
		{Items: []provider.Item{json.RawMessage(`{"role":"assistant","call":"c1"}`)},
			Calls: []provider.Call{{ID: "c1", Name: "bash", Arguments: `{"command":"echo hi","description":"Print hi"}`}},
			Usage: provider.Usage{Input: 100, Output: 5}},
		{Reply: "done", Usage: provider.Usage{Input: 150, Output: 2}},
	}}
	cfg := config.Default()
	cfg.Workdir = dir
	a := New(cfg, f, s, "prompt")
	reply, err := a.Submit(context.Background(), "go")
	if err != nil || reply != "done" {
		t.Fatalf("reply=%q err=%v", reply, err)
	}
	var tool, meter bool
	for _, it := range s.Items {
		str := string(it)
		tool = tool || (strings.Contains(str, `"tool"`) && strings.Contains(str, "hi\\n[exit 0"))
		meter = meter || strings.Contains(str, "[harness] turn 1 | context 100 tokens")
	}
	if !tool || !meter {
		t.Fatalf("tool=%v meter=%v items=%q", tool, meter, s.Items)
	}
}

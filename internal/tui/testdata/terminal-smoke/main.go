// Credential-free interactive fixture for scripts/test-tui-smoke.py. It runs the
// real Bubble Tea program but never reads application config or calls a model.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"larik-rook/internal/agent"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
	"larik-rook/internal/tui"
)

type fixture struct {
	observer provider.Observer
	sequence int
}

func (*fixture) Delegating() bool                  { return true }
func (f *fixture) SetObserver(o provider.Observer) { f.observer = o }
func item(role, text string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": role, "text": text})
	return b
}
func (*fixture) User(text string) provider.Item           { return item("user", text) }
func (*fixture) ToolResult(id, text string) provider.Item { return item("tool", text) }
func (*fixture) Text(it provider.Item) (string, string) {
	var m struct{ Role, Text string }
	_ = json.Unmarshal(it, &m)
	return m.Role, m.Text
}
func (f *fixture) Shape(it provider.Item) provider.Shape {
	role, _ := f.Text(it)
	return provider.Shape{Kind: provider.Kind(role)}
}
func wait(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
func (f *fixture) event(id, name, description, state, result string) {
	f.observer.ToolEvent(provider.ToolEvent{ID: fmt.Sprintf("%d-%s", f.sequence, id), Name: name, Command: "synthetic command: " + description, Description: description, State: state, Result: result, At: time.Now()})
}
func (f *fixture) Send(ctx context.Context, req provider.Request, onText func(string)) (*provider.Response, error) {
	f.sequence++
	prompt := ""
	for _, it := range req.Items {
		if role, text := f.Text(it); role == "user" {
			prompt = text
		}
	}
	reply := ""
	switch strings.TrimSpace(prompt) {
	case "fresh":
		users := 0
		for _, it := range req.Items {
			if role, _ := f.Text(it); role == "user" {
				users++
			}
		}
		reply = fmt.Sprintf("Fresh context: %d user messages.", users)
	case "chain":
		onText("Inspecting the synthetic project.\n\n")
		for i := 0; i < 12; i++ {
			name := "Read"
			if i >= 8 {
				name = "Grep"
			}
			if i == 11 {
				name = "Bash"
			}
			id := fmt.Sprint(i)
			f.event(id, name, fmt.Sprintf("Inspect fixture file %02d", i), "running", "")
			if err := wait(ctx, 90*time.Millisecond); err != nil {
				return nil, err
			}
			f.event(id, "", "", "completed", fmt.Sprintf("Retained synthetic output %02d\nsecond line", i))
		}
		reply = "Inspection complete: all twelve fixture operations finished."
	case "failure":
		f.event("failed", "Bash", "Trigger a harmless intentional failure to check error visibility", "running", "")
		if err := wait(ctx, 200*time.Millisecond); err != nil {
			return nil, err
		}
		f.event("failed", "", "", "failed", "FAIL: synthetic fixture test\nexpected green, got red\nexit status 1")
		reply = "The fixture failed as expected; no real command was executed."
	case "live":
		for i := 0; i < 35; i++ {
			onText(fmt.Sprintf("History anchor %02d: synthetic narrative.\n", i))
		}
		onText("\n")
		f.event("pending", "Bash", "Waiting for cancellation", "running", "")
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for i := 0; ; i++ {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-ticker.C:
				id := fmt.Sprintf("progress-%d", i)
				f.event(id, "Read", "Background fixture read", "running", "")
				f.event(id, "", "", "completed", "Synthetic background result")
			}
		}
	case "approval":
		f.event("approval", "Bash", "Request synthetic permission", "running", "")
		if err := wait(ctx, 1400*time.Millisecond); err != nil {
			return nil, err
		}
		allow := f.observer.Ask(ctx, "Synthetic permission only; no command will run")
		state := "failed"
		reply = "Approval denied."
		if allow {
			state = "completed"
			reply = "Approval accepted; no command was executed."
		}
		f.event("approval", "", "", state, reply)
	default:
		reply = "Fixture commands: chain, failure, live, approval. No network or real tools are used."
	}
	onText(reply)
	return &provider.Response{Reply: reply, Items: []provider.Item{item("assistant", reply)}, Usage: provider.Usage{Input: 100, Output: 25}}, nil
}
func main() {
	root, err := os.MkdirTemp("", "rook-tui-fixture-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(root)
	s, err := session.Open(filepath.Join(root, "session"))
	if err != nil {
		panic(err)
	}
	cfg := config.Default()
	cfg.Workdir = root
	a := agent.New(cfg, &fixture{}, s, "")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := tui.Run(ctx, tui.Options{Agent: a, NewSession: func() error {
		dir, err := session.NewDir(root)
		if err != nil {
			return err
		}
		next, err := session.Open(dir)
		if err != nil {
			return err
		}
		if err = next.Save(); err != nil {
			return err
		}
		a.Rebind(next, "", nil)
		return nil
	}, Title: "local smoke fixture", APIType: "fixture", Startup: "Synthetic only · no credentials, network, or real tools"}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

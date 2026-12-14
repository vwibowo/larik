package mcp

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"larik/internal/config"
)

func TestExecListDescribeCall(t *testing.T) {
	bin := buildServer(t)
	cfg := newCfg(t, map[string]config.MCPServer{
		"local":   {Command: bin, Env: map[string]string{"GREETING": "hi "}, Trusted: true},
		"pending": {Command: bin}, // project server, not approved
	})
	m := NewManager(cfg, "test")
	defer m.Close()
	ctx := context.Background()
	images := t.TempDir()

	list := m.Exec(ctx, Request{Action: "list"}, images)
	if list.IsError || !strings.Contains(list.Output, "local (2 tools)") || !strings.Contains(list.Output, "echo — Echo text back") ||
		!strings.Contains(list.Output, "pending: not approved") {
		t.Fatalf("list = %+v", list)
	}

	desc := m.Exec(ctx, Request{Action: "describe", Server: "local", Tool: "echo"}, images)
	if desc.IsError || !strings.Contains(desc.Output, `"text"`) || !strings.Contains(desc.Output, "Declared read-only") {
		t.Fatalf("describe = %+v", desc)
	}

	got := m.Exec(ctx, Request{Action: "call", Server: "local", Tool: "echo", Arguments: json.RawMessage(`{"text":"there"}`)}, images)
	if got.IsError || got.Output != "hi there" {
		t.Fatalf("call = %+v", got)
	}
	// The mcp__ name works too.
	if got := m.Exec(ctx, Request{Action: "call", Server: "local", Tool: "mcp__local__echo", Arguments: json.RawMessage(`{"text":"x"}`)}, images); got.Output != "hi x" {
		t.Fatalf("call by full name = %+v", got)
	}
	if got := m.Exec(ctx, Request{Action: "call", Server: "local", Tool: "fail"}, images); !got.IsError || got.Output != "boom" {
		t.Fatalf("fail = %+v", got)
	}
	if got := m.Exec(ctx, Request{Action: "call", Server: "local", Tool: "echo", Arguments: json.RawMessage(`{"text":3}`)}, images); !got.IsError || !strings.Contains(got.Output, "larik mcp describe local echo") {
		t.Fatalf("invalid arguments = %+v", got)
	}
	if got := m.Exec(ctx, Request{Action: "call", Server: "pending", Tool: "echo"}, images); !got.IsError || !strings.Contains(got.Output, "needs approval") {
		t.Fatalf("unapproved server = %+v", got)
	}
	if got := m.Exec(ctx, Request{Action: "call", Server: "nope", Tool: "echo"}, images); !got.IsError {
		t.Fatalf("unknown server = %+v", got)
	}

	res := m.Exec(ctx, Request{Action: "resources"}, images)
	if !strings.Contains(res.Output, "local note://readme — The project notes") {
		t.Fatalf("resources = %+v", res)
	}
	if got := m.Exec(ctx, Request{Action: "read", Server: "local", Tool: "note://readme"}, images); !strings.Contains(got.Output, "remember the milk") {
		t.Fatalf("read = %+v", got)
	}
	img := m.Exec(ctx, Request{Action: "read", Server: "local", Tool: "img://dot"}, images)
	if !strings.Contains(img.Output, "saved to "+images) {
		t.Fatalf("image read = %+v", img)
	}
}

func TestBridgeServesTokenHolders(t *testing.T) {
	bin := buildServer(t)
	cfg := newCfg(t, map[string]config.MCPServer{"local": {Command: bin, Trusted: true}})
	m := NewManager(cfg, "test")
	defer m.Close()
	b, err := m.ServeBridge()
	if err != nil {
		t.Skipf("no Unix sockets: %v", err)
	}
	for _, kv := range b.Env() {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	ctx := context.Background()
	resp, ok, err := CallBridge(ctx, Request{Action: "call", Server: "local", Tool: "echo", Arguments: json.RawMessage(`{"text":"via bridge"}`)})
	if err != nil || !ok || resp.IsError || resp.Output != "via bridge" {
		t.Fatalf("bridge call = %+v ok=%v err=%v", resp, ok, err)
	}

	t.Setenv(BridgeTokenEnv, "wrong")
	if resp, _, _ := CallBridge(ctx, Request{Action: "list"}); !resp.IsError || resp.Output != "bad bridge token" {
		t.Fatalf("wrong token = %+v", resp)
	}

	socket := os.Getenv(BridgeSocketEnv)
	b.Close()
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Fatalf("socket left behind: %v", err)
	}
	if _, ok, err := CallBridge(ctx, Request{Action: "list"}); !ok || err == nil {
		t.Fatal("a closed bridge should fail, not fall back")
	}

	t.Setenv(BridgeSocketEnv, "")
	if _, ok, _ := CallBridge(ctx, Request{Action: "list"}); ok {
		t.Fatal("no bridge configured should report ok=false")
	}
}

package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestMain doubles as a fake ACP agent when LARIK_FAKE_ACP is set.
func TestMain(m *testing.M) {
	if os.Getenv("LARIK_FAKE_ACP") != "" {
		fakeAgent()
		return
	}
	os.Exit(m.Run())
}

func fakeAgent() {
	var wmu sync.Mutex
	send := func(o map[string]any) {
		b, _ := json.Marshal(o)
		wmu.Lock()
		os.Stdout.Write(append(b, '\n'))
		wmu.Unlock()
	}
	update := func(u map[string]any) {
		send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "s1", "update": u}})
	}
	answers := map[float64]chan map[string]any{}
	var amu sync.Mutex
	cancel := make(chan struct{}, 1)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		method, _ := m["method"].(string)
		id, hasID := m["id"].(float64)
		if method == "" && hasID { // an answer to a request the agent made
			amu.Lock()
			ch := answers[id]
			amu.Unlock()
			if ch != nil {
				ch <- m
			}
			continue
		}
		if method == "session/cancel" {
			cancel <- struct{}{}
			continue
		}
		go func(m map[string]any) {
			params, _ := m["params"].(map[string]any)
			ok := func(r any) { send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": r}) }
			switch method {
			case "initialize":
				ok(map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"name": "Fake", "version": "9"},
					"agentCapabilities": map[string]any{"promptCapabilities": map[string]any{"image": true}},
					"authMethods":       []any{map[string]any{"id": "oauth"}}})
			case "session/new":
				ok(map[string]any{"sessionId": "s1", "models": map[string]any{"currentModelId": "m1",
					"availableModels": []any{map[string]any{"modelId": "m1", "name": "One"}, map[string]any{"modelId": "m2", "name": "Two"}}}})
			case "session/resume":
				if params["sessionId"] != "s1" {
					send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": -32603, "message": "Failed to read session"}})
					return
				}
				ok(map[string]any{})
			case "session/set_model":
				ok(map[string]any{})
			case "session/prompt":
				text := ""
				for _, b := range params["prompt"].([]any) {
					if t, _ := b.(map[string]any)["text"].(string); t != "" {
						text += t
					}
				}
				switch {
				case strings.Contains(text, "hang"):
					<-cancel
					ok(map[string]any{"stopReason": "cancelled", "usage": map[string]any{}})
					return
				case strings.Contains(text, "ask"):
					amu.Lock()
					rid := float64(1000)
					ch := make(chan map[string]any, 1)
					answers[rid] = ch
					amu.Unlock()
					send(map[string]any{"jsonrpc": "2.0", "id": rid, "method": "session/request_permission", "params": map[string]any{
						"sessionId": "s1", "toolCall": map[string]any{"title": "rm -rf x", "kind": "execute"},
						"options": []any{map[string]any{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
							map[string]any{"optionId": "deny", "name": "Deny", "kind": "reject_once"}}}})
					a := <-ch
					chosen, _ := a["result"].(map[string]any)["outcome"].(map[string]any)["optionId"].(string)
					update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "chose " + chosen}})
				default:
					update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "name": "run_command", "title": "ls", "kind": "execute", "status": "in_progress"})
					update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "he"}})
					update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "llo"}})
					update(map[string]any{"sessionUpdate": "usage_update", "used": 10, "size": 1000})
				}
				ok(map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 7, "outputTokens": 3, "cachedReadTokens": 5, "totalTokens": 15}})
			default:
				send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": -32601, "message": "no"}})
			}
		}(m)
	}
}

func start(t *testing.T) *Client {
	t.Helper()
	exe, _ := os.Executable()
	c, err := Start(exe, nil, t.TempDir(), nil, map[string]string{"LARIK_FAKE_ACP": "1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func TestHandshakeSessionAndStreamedPrompt(t *testing.T) {
	c := start(t)
	ctx := context.Background()
	info, err := c.Initialize(ctx)
	if err != nil || info.Name != "Fake" || !info.Images || len(info.AuthMethods) != 1 {
		t.Fatalf("%+v %v", info, err)
	}
	s, err := c.NewSession(ctx, "/tmp")
	if err != nil || s.ID != "s1" || s.Current != "m1" || len(s.Models) != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	var mu sync.Mutex
	var text string
	var kinds []string
	var size int
	c.OnUpdate = func(sid string, u Update) {
		mu.Lock()
		defer mu.Unlock()
		kinds = append(kinds, u.Kind)
		text += u.Text
		if u.Kind == "usage_update" {
			size = u.Size
		}
	}
	res, err := c.Prompt(ctx, s.ID, []Block{Text("hi")})
	if err != nil || res.StopReason != "end_turn" || res.Usage.InputTokens != 7 || res.Usage.CachedReadTokens != 5 || res.Usage.OutputTokens != 3 {
		t.Fatalf("%+v %v", res, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if text != "hello" || size != 1000 || kinds[0] != "tool_call" {
		t.Fatalf("text=%q size=%d kinds=%v", text, size, kinds)
	}
}

func TestPermissionAllowAndDeny(t *testing.T) {
	for _, allow := range []bool{true, false} {
		c := start(t)
		ctx := context.Background()
		_, _ = c.Initialize(ctx)
		s, _ := c.NewSession(ctx, "/tmp")
		var asked Permission
		c.Ask = func(_ context.Context, p Permission) bool { asked = p; return allow }
		var mu sync.Mutex
		var text string
		c.OnUpdate = func(_ string, u Update) { mu.Lock(); text += u.Text; mu.Unlock() }
		if _, err := c.Prompt(ctx, s.ID, []Block{Text("ask")}); err != nil {
			t.Fatal(err)
		}
		want := "chose deny"
		if allow {
			want = "chose allow"
		}
		mu.Lock()
		if text != want || asked.Title != "rm -rf x" || asked.ToolKind != "execute" || len(asked.Options) != 2 {
			t.Fatalf("allow=%v text=%q asked=%+v", allow, text, asked)
		}
		mu.Unlock()
	}
}

func TestNoAskHandlerDenies(t *testing.T) {
	c := start(t)
	ctx := context.Background()
	_, _ = c.Initialize(ctx)
	s, _ := c.NewSession(ctx, "/tmp")
	var mu sync.Mutex
	var text string
	c.OnUpdate = func(_ string, u Update) { mu.Lock(); text += u.Text; mu.Unlock() }
	if _, err := c.Prompt(ctx, s.ID, []Block{Text("ask")}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if text != "chose deny" {
		t.Fatalf("a request nobody answers must be denied, got %q", text)
	}
}

func TestCancelEndsThePrompt(t *testing.T) {
	c := start(t)
	_, _ = c.Initialize(context.Background())
	s, _ := c.NewSession(context.Background(), "/tmp")
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err := c.Prompt(ctx, s.ID, []Block{Text("hang")})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
		t.Fatalf("err=%v after %v", err, time.Since(start))
	}
}

func TestResumeAndModel(t *testing.T) {
	c := start(t)
	ctx := context.Background()
	_, _ = c.Initialize(ctx)
	if s, err := c.ResumeSession(ctx, "s1", "/tmp"); err != nil || s.ID != "s1" {
		t.Fatalf("%+v %v", s, err)
	}
	var re *RPCError
	if _, err := c.ResumeSession(ctx, "gone", "/tmp"); !errors.As(err, &re) || re.Code != -32603 {
		t.Fatalf("an unknown session must be an RPC error, got %v", err)
	}
	if err := c.SetModel(ctx, "s1", "m2"); err != nil {
		t.Fatal(err)
	}
}

func TestAgentThatEndsIsReported(t *testing.T) {
	c, err := Start("sh", []string{"-c", "echo boom >&2; exit 1"}, t.TempDir(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_, err = c.Initialize(context.Background())
	if !errors.Is(err, ErrClosed) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("got %v", err)
	}
}

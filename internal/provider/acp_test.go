package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// TestMain doubles as a fake ACP agent when LARIK_FAKE_ACP is set.
func TestMain(m *testing.M) {
	if os.Getenv("LARIK_FAKE_ACP") != "" {
		fakeACP()
		return
	}
	if os.Getenv("LARIK_FAKE_CLAUDE") != "" {
		fakeClaude()
		return
	}
	os.Exit(m.Run())
}

func fakeACP() {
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
	perm := make(chan map[string]any, 1)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		method, _ := m["method"].(string)
		if method == "" {
			perm <- m
			continue
		}
		go func(m map[string]any) {
			params, _ := m["params"].(map[string]any)
			ok := func(r any) { send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": r}) }
			switch method {
			case "initialize":
				ok(map[string]any{"protocolVersion": 1, "agentInfo": map[string]any{"name": "Fake"},
					"agentCapabilities": map[string]any{"promptCapabilities": map[string]any{"image": true}}})
			case "session/new":
				ok(map[string]any{"sessionId": "s1", "models": map[string]any{"currentModelId": "m1",
					"availableModels": []any{map[string]any{"modelId": "m1", "name": "One"}, map[string]any{"modelId": "m2", "name": "Two"}}}})
			case "session/resume":
				if params["sessionId"] != "s1" {
					send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": -32603, "message": "gone"}})
					return
				}
				ok(map[string]any{})
			case "session/set_model":
				if params["modelId"] == "bad" {
					send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "error": map[string]any{"code": -32602, "message": "unknown model"}})
					return
				}
				ok(map[string]any{})
			case "session/prompt":
				var got []string
				for _, b := range params["prompt"].([]any) {
					bm := b.(map[string]any)
					if t, _ := bm["text"].(string); t != "" {
						got = append(got, t)
					} else {
						got = append(got, "<"+bm["type"].(string)+">")
					}
				}
				if strings.Contains(strings.Join(got, ""), "env?") {
					got = []string{"env=" + os.Getenv("LARIK_PROBE_SECRET") + "|" + os.Getenv("KEEP_ME")}
				}
				update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "t1", "name": "run_command", "title": "ls", "status": "in_progress"})
				if strings.Contains(strings.Join(got, ""), "ask") {
					send(map[string]any{"jsonrpc": "2.0", "id": 900, "method": "session/request_permission", "params": map[string]any{
						"sessionId": "s1", "toolCall": map[string]any{"title": "ls -l"},
						"options": []any{map[string]any{"optionId": "a", "kind": "allow_once"}, map[string]any{"optionId": "d", "kind": "reject_once"}}}})
					a := <-perm
					got = append(got, "answer="+a["result"].(map[string]any)["outcome"].(map[string]any)["optionId"].(string))
				}
				update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "t1", "title": "ls", "status": "completed"})
				update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "[" + strings.Join(got, "|") + "]"}})
				update(map[string]any{"sessionUpdate": "usage_update", "used": 1, "size": 4096})
				ok(map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 7, "outputTokens": 3, "cachedReadTokens": 5}})
			}
		}(m)
	}
}

func newACP(t *testing.T, dir string) *ACP {
	t.Helper()
	exe, _ := os.Executable()
	p := &ACP{Command: exe, Dir: t.TempDir(), Env: map[string]string{"LARIK_FAKE_ACP": "1"}, Permission: "deny"}
	p.BindSession(dir)
	t.Cleanup(p.Close)
	return p
}

func TestACPSendsOnlyNewMessagesAndMapsUsage(t *testing.T) {
	dir := t.TempDir()
	p := newACP(t, dir)
	var streamed strings.Builder
	var starts, ends []string
	p.SetObserver(Observer{ToolStart: func(c, d string) { starts = append(starts, c+"/"+d) }, ToolEnd: func(r string) { ends = append(ends, r) }})
	items := []Item{p.User("context"), p.User("hello")}
	r, err := p.Send(context.Background(), Request{Items: items}, func(s string) { streamed.WriteString(s) })
	if err != nil || r.Reply != "[context\n\nhello]" || streamed.String() != r.Reply || len(r.Calls) != 0 {
		t.Fatalf("%+v %v streamed=%q", r, err, streamed.String())
	}
	// The agent's input count leaves out its cache; the harness counts it in.
	if r.Usage.Input != 12 || r.Usage.Cached != 5 || r.Usage.Output != 3 {
		t.Fatalf("usage %+v", r.Usage)
	}
	if len(starts) != 1 || starts[0] != "ls/run_command" || len(ends) != 1 || ends[0] != "completed: ls" {
		t.Fatalf("starts=%v ends=%v", starts, ends)
	}
	if p.ContextWindow() != 4096 {
		t.Fatalf("window %d", p.ContextWindow())
	}
	// Second turn: only what follows the assistant item is new to the agent.
	items = append(items, r.Items...)
	items = append(items, p.User("again"))
	r2, err := p.Send(context.Background(), Request{Items: items}, nil)
	if err != nil || r2.Reply != "[again]" {
		t.Fatalf("%+v %v", r2, err)
	}
	if role, text := p.Text(r2.Items[0]); role != "assistant" || text != "[again]" {
		t.Fatalf("%q %q", role, text)
	}
}

func TestACPPermissionPolicy(t *testing.T) {
	for _, c := range []struct {
		policy string
		ask    func(context.Context, string) bool
		want   string
	}{
		{"allow", nil, "[ask|answer=a]"},
		{"deny", func(context.Context, string) bool { return true }, "[ask|answer=d]"},
		{"ask", func(_ context.Context, d string) bool { return d == "ls -l" }, "[ask|answer=a]"},
		{"ask", nil, "[ask|answer=d]"},
	} {
		p := newACP(t, t.TempDir())
		p.Permission = c.policy
		p.SetObserver(Observer{Ask: c.ask})
		r, err := p.Send(context.Background(), Request{Items: []Item{p.User("ask")}}, nil)
		if err != nil || r.Reply != c.want {
			t.Fatalf("%s: %+v %v", c.policy, r, err)
		}
	}
}

func TestACPDenialIsCounted(t *testing.T) {
	p := newACP(t, t.TempDir())
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("ask")}}, nil)
	if err != nil || r.Reply != "[ask|answer=d]" || p.denied.Load() != 1 {
		t.Fatalf("%+v %v denied=%d", r, err, p.denied.Load())
	}
}

func TestACPResumesTheSavedConversationAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	p := newACP(t, dir)
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("x")}}, nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "acp_session.json"))
	if err != nil || !strings.Contains(string(b), `"s1"`) {
		t.Fatalf("session file: %q %v", b, err)
	}
	p.Close()
	// A new process resumes it.
	var notes []string
	q := newACP(t, dir)
	q.SetObserver(Observer{Notice: func(s string) { notes = append(notes, s) }})
	if _, err := q.Send(context.Background(), Request{Items: []Item{q.User("y")}}, nil); err != nil || len(notes) != 0 {
		t.Fatalf("%v %v", err, notes)
	}
	// A conversation the agent lost starts a new one and says so.
	other := t.TempDir()
	_ = os.WriteFile(filepath.Join(other, "acp_session.json"), []byte(`{"session_id":"lost"}`), 0o600)
	var notes2 []string
	w := newACP(t, other)
	w.SetObserver(Observer{Notice: func(s string) { notes2 = append(notes2, s) }})
	if _, err := w.Send(context.Background(), Request{Items: []Item{w.User("z")}}, nil); err != nil || len(notes2) != 1 {
		t.Fatalf("%v %v", err, notes2)
	}
}

func TestACPModelsAndImages(t *testing.T) {
	p := newACP(t, t.TempDir())
	ms, cur, err := p.ModelList(context.Background())
	if err != nil || len(ms) != 2 || cur != "m1" {
		t.Fatalf("%v %q %v", ms, cur, err)
	}
	if err := p.UseModel(context.Background(), "m2"); err != nil {
		t.Fatal(err)
	}
	it := p.UserImages("look", []Image{{Name: "a.png", MIME: "image/png", Data: []byte("PNG")}})
	r, err := p.Send(context.Background(), Request{Items: []Item{it}}, nil)
	if err != nil || r.Reply != "[look|<image>]" {
		t.Fatalf("%+v %v", r, err)
	}
	if sh := p.Shape(it); sh.Kind != KindUser {
		t.Fatalf("%+v", sh)
	}
	if _, ok := Provider(p).(Delegating); !ok {
		t.Fatal("ACP must be Delegating")
	}
}

func TestACPNewConversationGetsARecapOfTheTranscript(t *testing.T) {
	p := newACP(t, t.TempDir()) // no saved conversation, as after a fork
	var notes []string
	p.SetObserver(Observer{Notice: func(s string) { notes = append(notes, s) }})
	items := []Item{p.User("first question"), delAssistant("first answer"), p.User("second")}
	r, err := p.Send(context.Background(), Request{Items: items}, nil)
	if err != nil || !strings.Contains(r.Reply, "first question") || !strings.Contains(r.Reply, "assistant: first answer") ||
		!strings.Contains(r.Reply, "second") || len(notes) != 1 {
		t.Fatalf("%+v %v %v", r, err, notes)
	}
	// Once only: the agent has it now.
	items = append(append(items, r.Items...), p.User("third"))
	r2, _ := p.Send(context.Background(), Request{Items: items}, nil)
	if r2.Reply != "[third]" {
		t.Fatalf("%q", r2.Reply)
	}
}

func TestAgentsStartWithTheEnvironmentTheyAreGiven(t *testing.T) {
	t.Setenv("LARIK_PROBE_SECRET", "hunter2") // a secret in the person's own environment
	t.Setenv("KEEP_ME", "")
	for name, mk := range map[string]func() (Provider, EnvSetter){
		"acp": func() (Provider, EnvSetter) { p := newACP(t, t.TempDir()); return p, p },
		"claude": func() (Provider, EnvSetter) {
			p := newClaude(t, t.TempDir())
			return p, p
		},
	} {
		// Inheriting (nil): the agent sees the secret.
		p, set := mk()
		set.SetEnviron(nil)
		r, err := p.Send(context.Background(), Request{Items: []Item{delUser("env?")}}, nil)
		if err != nil || !strings.Contains(r.Reply, "env=hunter2|") {
			t.Fatalf("%s inherit: %+v %v", name, r, err)
		}
		// Filtered: the secret is gone and what was passed is there.
		p, set = mk()
		set.SetEnviron([]string{"KEEP_ME=yes"})
		r, err = p.Send(context.Background(), Request{Items: []Item{delUser("env?")}}, nil)
		if err != nil || !strings.Contains(r.Reply, "env=|yes") {
			t.Fatalf("%s filtered: %+v %v", name, r, err)
		}
	}
}

// envNote lets a test ask the fake agent what environment it was started with.
func envNote(text string) string {
	if strings.Contains(text, "env?") {
		return " env=" + os.Getenv("LARIK_PROBE_SECRET") + "|" + os.Getenv("KEEP_ME")
	}
	return ""
}

func TestACPCorrelatedToolEvents(t *testing.T) {
	p := newACP(t, t.TempDir())
	var events []ToolEvent
	p.SetObserver(Observer{ToolEvent: func(e ToolEvent) { events = append(events, e) }})
	_, err := p.Send(context.Background(), Request{Items: []Item{p.User("hello")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].ID != "t1" || events[1].ID != "t1" || events[0].State != "running" || events[1].State != "completed" {
		t.Fatalf("events: %+v", events)
	}
}

func TestACPSetModelFailureDoesNotLeaveSessionOpen(t *testing.T) {
	dir := t.TempDir()
	p := newACP(t, dir)
	p.Model = "bad"
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("hi")}}, nil); err == nil {
		t.Fatal("expected SetModel error")
	}
	if p.sid != "" {
		t.Fatalf("expected p.sid to remain empty after SetModel failure, got %q", p.sid)
	}
	if _, err := os.Stat(filepath.Join(dir, acpSessionName)); !os.IsNotExist(err) {
		t.Fatalf("expected %s not to be written after SetModel failure, err=%v", acpSessionName, err)
	}
	// Switching to a valid model succeeds on the next attempt.
	p.Model = "m2"
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("hi")}}, nil); err != nil {
		t.Fatalf("unexpected error after fixing model: %v", err)
	}
	if p.current != "m2" || p.sid == "" {
		t.Fatalf("unexpected state: sid=%q current=%q", p.sid, p.current)
	}
}

func TestACPBindSessionResetsContextWindow(t *testing.T) {
	p := newACP(t, t.TempDir())
	if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("hi")}}, nil); err != nil {
		t.Fatal(err)
	}
	if p.ContextWindow() != 4096 {
		t.Fatalf("expected window 4096, got %d", p.ContextWindow())
	}
	p.BindSession(t.TempDir())
	if p.ContextWindow() != 0 {
		t.Fatalf("expected window reset to 0 on BindSession, got %d", p.ContextWindow())
	}
}

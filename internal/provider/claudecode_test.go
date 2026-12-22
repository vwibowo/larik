package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeClaude is a stand-in for `claude -p --input-format stream-json --output-format stream-json`.
func fakeClaude() {
	enc := json.NewEncoder(os.Stdout)
	emit := func(m map[string]any) { _ = enc.Encode(m) }
	var resume, model string
	for i, a := range os.Args {
		if a == "--resume" && i+1 < len(os.Args) {
			resume = os.Args[i+1]
		}
		if a == "--model" && i+1 < len(os.Args) {
			model = os.Args[i+1]
		}
	}
	if model == "" {
		model = "m-1"
	}
	if resume == "gone" {
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: gone")
		emit(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "num_turns": 0})
		os.Exit(1)
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	turns := 0
	used := map[string]any{} // modelUsage is cumulative for the process, as in Claude Code
	windowOf := func(m string) int {
		if m == "opus" {
			return 9000
		}
		return 2000
	}
	stuck := false
	msgStart := func(parent any, m string, input, cacheRead int) {
		emit(map[string]any{"type": "stream_event", "parent_tool_use_id": parent, "event": map[string]any{
			"type": "message_start", "message": map[string]any{"model": m, "usage": map[string]any{
				"input_tokens": input, "cache_read_input_tokens": cacheRead, "cache_creation_input_tokens": 0}}}})
	}
	delta := func(s string) {
		emit(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{
			"type": "content_block_delta", "delta": map[string]any{"type": "text_delta", "text": s}}})
	}
	start := func() {
		emit(map[string]any{"type": "stream_event", "parent_tool_use_id": nil, "event": map[string]any{
			"type": "content_block_start", "content_block": map[string]any{"type": "text"}}})
	}
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		switch m["type"] {
		case "control_request":
			req := m["request"].(map[string]any)
			switch req["subtype"] {
			case "set_model":
				model, _ = req["model"].(string)
				emit(map[string]any{"type": "control_response", "response": map[string]any{
					"subtype": "success", "request_id": m["request_id"], "response": map[string]any{"model": model}}})
			case "interrupt":
				if stuck {
					continue // never ends the turn: the client has to kill the process
				}
				emit(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m["request_id"]}})
				emit(map[string]any{"type": "result", "subtype": "error_during_execution", "is_error": true, "num_turns": 1})
			}
		case "user":
			content := m["message"].(map[string]any)["content"].([]any)
			var text string
			images := 0
			for _, b := range content {
				bm := b.(map[string]any)
				if bm["type"] == "text" {
					text += bm["text"].(string)
				} else if bm["type"] == "image" {
					images++
				}
			}
			turns++
			emit(map[string]any{"type": "system", "subtype": "init", "session_id": "sess", "model": model})
			used[model] = map[string]any{"contextWindow": windowOf(model)}
			multi := strings.Contains(text, "multi")
			if multi {
				msgStart(nil, model, 10, 20)
				msgStart("t9", "sub-haiku", 5000, 0) // a sub-agent's call: not this conversation's context
				used["sub-haiku"] = map[string]any{"contextWindow": 100}
			}
			if strings.Contains(text, "stuck") {
				stuck = true
				continue
			}
			if strings.Contains(text, "hang") {
				continue // waits for the interrupt
			}
			answer := ""
			start()
			delta("he")
			delta("llo")
			if strings.Contains(text, "tool") {
				input := map[string]any{"command": "ls", "description": "List"}
				emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_use", "id": "t1", "name": "Bash", "input": input}}}})
				if strings.Contains(text, "ask") {
					emit(map[string]any{"type": "control_request", "request_id": "r1", "request": map[string]any{
						"subtype": "can_use_tool", "tool_name": "Bash", "input": input}})
					if sc.Scan() {
						var cr map[string]any
						_ = json.Unmarshal(sc.Bytes(), &cr)
						answer, _ = cr["response"].(map[string]any)["response"].(map[string]any)["behavior"].(string)
					}
				}
				emit(map[string]any{"type": "user", "message": map[string]any{"content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": "files", "is_error": false}}}})
				if multi {
					msgStart(nil, model, 30, 60)
				}
				start()
				delta("again")
			}
			emit(map[string]any{"type": "result", "subtype": "success", "is_error": false, "num_turns": 1, "stop_reason": "end_turn",
				"result":         fmt.Sprintf("[%s|img=%d|answer=%s|resume=%s|model=%s]", text, images, answer, resume, model) + envNote(text),
				"total_cost_usd": 0.01 * float64(turns),
				"usage":          map[string]any{"input_tokens": 7, "cache_read_input_tokens": 5, "cache_creation_input_tokens": 2, "output_tokens": 3},
				"modelUsage":     used})
		}
	}
}

func newClaude(t *testing.T, dir string) *ClaudeCode {
	t.Helper()
	exe, _ := os.Executable()
	p := &ClaudeCode{Command: exe, Dir: t.TempDir(), Env: map[string]string{"LARIK_FAKE_CLAUDE": "1"}, Permission: "deny"}
	p.BindSession(dir)
	t.Cleanup(p.Close)
	return p
}

func TestClaudeStreamsMapsUsageAndCost(t *testing.T) {
	p := newClaude(t, t.TempDir())
	var streamed strings.Builder
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("hello")}}, func(s string) { streamed.WriteString(s) })
	if err != nil || len(r.Calls) != 0 || !strings.HasPrefix(r.Reply, "[hello|img=0|") {
		t.Fatalf("%+v %v", r, err)
	}
	if streamed.String() != "hello" {
		t.Fatalf("streamed %q", streamed.String())
	}
	// input = fresh + cache read + cache write; cost is this turn's share of the running total
	u := r.Usage
	if u.Input != 14 || u.Cached != 5 || u.CacheWrite != 2 || u.Output != 3 || u.CostUSD < 0.0099 || u.CostUSD > 0.0101 {
		t.Fatalf("usage %+v", u)
	}
	if p.ContextWindow() != 2000 {
		t.Fatalf("window %d", p.ContextWindow())
	}
	items := append([]Item{p.User("hello")}, r.Items...)
	items = append(items, p.User("second"))
	r2, err := p.Send(context.Background(), Request{Items: items}, nil)
	if err != nil || !strings.HasPrefix(r2.Reply, "[second|") || r2.Usage.CostUSD < 0.0099 || r2.Usage.CostUSD > 0.0101 {
		t.Fatalf("%+v %v", r2, err)
	}
}

func TestClaudeToolActivityAndPermissionPolicy(t *testing.T) {
	for _, c := range []struct {
		policy  string
		ask     func(context.Context, string) bool
		want    string
		sandbox bool
	}{
		{"allow", nil, "answer=allow", false},
		{"rook", func(context.Context, string) bool { return false }, "answer=allow", false}, // sandbox off: nothing asked
		{"rook", func(_ context.Context, d string) bool { return d == "ls" }, "answer=allow", true},
		{"rook", nil, "answer=deny", true}, // sandbox on, headless: what its sandbox does not cover is denied
		{"deny", func(context.Context, string) bool { return true }, "answer=deny", false},
		{"ask", func(_ context.Context, d string) bool { return d == "ls" }, "answer=allow", false},
		{"ask", nil, "answer=deny", false},
	} {
		p := newClaude(t, t.TempDir())
		p.Permission, p.Sandbox = c.policy, c.sandbox
		var starts, ends []string
		p.SetObserver(Observer{Ask: c.ask,
			ToolStart: func(cmd, desc string) { starts = append(starts, cmd+"/"+desc) },
			ToolEnd:   func(r string) { ends = append(ends, r) }})
		var streamed strings.Builder
		r, err := p.Send(context.Background(), Request{Items: []Item{p.User("tool ask")}}, func(s string) { streamed.WriteString(s) })
		if err != nil || !strings.Contains(r.Reply, c.want) {
			t.Fatalf("%s: %+v %v", c.policy, r, err)
		}
		if len(starts) != 1 || starts[0] != "ls/List" || len(ends) != 1 || ends[0] != "files" {
			t.Fatalf("starts=%v ends=%v", starts, ends)
		}
		if streamed.String() != "hello\n\nagain" { // a second text block is set apart from the first
			t.Fatalf("streamed %q", streamed.String())
		}
	}
}

func TestClaudeResumesTheSavedConversationAndFallsBack(t *testing.T) {
	dir := t.TempDir()
	p := newClaude(t, dir)
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("x")}}, nil)
	if err != nil || !strings.Contains(r.Reply, "|resume=|") {
		t.Fatalf("%+v %v", r, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "claude_session.json"))
	var saved claudeSessionFile
	_ = json.Unmarshal(b, &saved)
	if saved.SessionID == "" {
		t.Fatalf("no session saved: %q", b)
	}
	p.Close()
	q := newClaude(t, dir) // a later run resumes it
	r, err = q.Send(context.Background(), Request{Items: []Item{q.User("y")}}, nil)
	if err != nil || !strings.Contains(r.Reply, "resume="+saved.SessionID) {
		t.Fatalf("%+v %v", r, err)
	}
	// A conversation Claude Code lost starts a new one, with a recap and a notice.
	other := t.TempDir()
	_ = os.WriteFile(filepath.Join(other, "claude_session.json"), []byte(`{"session_id":"gone"}`), 0o600)
	w := newClaude(t, other)
	var notes []string
	w.SetObserver(Observer{Notice: func(s string) { notes = append(notes, s) }})
	items := []Item{w.User("old question"), delAssistant("old answer"), w.User("new")}
	r, err = w.Send(context.Background(), Request{Items: items}, nil)
	if err != nil || !strings.Contains(r.Reply, "old question") || !strings.Contains(r.Reply, "new|img") || strings.Contains(r.Reply, "resume=gone") {
		t.Fatalf("%+v %v", r, err)
	}
	if len(notes) < 2 {
		t.Fatalf("the person must be told: %v", notes)
	}
}

func TestClaudeCancelInterruptsTheTurn(t *testing.T) {
	p := newClaude(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err := p.Send(ctx, Request{Items: []Item{p.User("hang")}}, nil)
	if err != context.Canceled || time.Since(start) > 4*time.Second {
		t.Fatalf("%v after %v", err, time.Since(start))
	}
	// The process was told to stop, not killed: the next turn works on it.
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("again")}}, nil)
	if err != nil || !strings.HasPrefix(r.Reply, "[again|") {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestClaudeModelsImagesAndSwitching(t *testing.T) {
	p := newClaude(t, t.TempDir())
	ms, _, err := p.ModelList(context.Background())
	if err != nil || len(ms) != 3 || ms[1].ID != "sonnet" {
		t.Fatalf("%v %v", ms, err)
	}
	if err := p.UseModel(context.Background(), "haiku"); err != nil { // before the process: applied at start
		t.Fatal(err)
	}
	it := p.UserImages("look", []Image{{Name: "a.png", MIME: "image/png", Data: []byte("PNG")}})
	r, err := p.Send(context.Background(), Request{Items: []Item{it}}, nil)
	if err != nil || !strings.Contains(r.Reply, "img=1") || !strings.Contains(r.Reply, "model=haiku") {
		t.Fatalf("%+v %v", r, err)
	}
	if err := p.UseModel(context.Background(), "opus"); err != nil { // a running process: switched live
		t.Fatal(err)
	}
	r, err = p.Send(context.Background(), Request{Items: []Item{it, delAssistant("x"), p.User("more")}}, nil)
	if err != nil || !strings.Contains(r.Reply, "model=opus") {
		t.Fatalf("%+v %v", r, err)
	}
	if _, ok := Provider(p).(Delegating); !ok {
		t.Fatal("must be delegating")
	}
	var _ ModelSwitcher = p
}

func TestClaudeCorrelatedToolEvents(t *testing.T) {
	p := newClaude(t, t.TempDir())
	var events []ToolEvent
	p.SetObserver(Observer{ToolEvent: func(e ToolEvent) { events = append(events, e) }})
	_, err := p.Send(context.Background(), Request{Items: []Item{p.User("tool")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].ID == "" || events[0].ID != events[1].ID || events[0].Name != "Bash" || events[0].State != "running" || events[1].State != "completed" || events[1].Result != "files" {
		t.Fatalf("events: %+v", events)
	}
}

// The result's usage sums every call of the turn; the context is the last top-level call's prompt, and the window
// is the model in use, not whichever entry of modelUsage (a sub-agent's smaller model) a map gives first.
func TestClaudeContextIsTheLastCallAndWindowFollowsTheModelInUse(t *testing.T) {
	p := newClaude(t, t.TempDir())
	for i := 0; i < 20; i++ { // map order is random: a wrong pick would show within a few turns
		r, err := p.Send(context.Background(), Request{Items: []Item{p.User("multi tool")}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r.Usage.Context != 90 || r.Usage.Input != 14 {
			t.Fatalf("turn %d: usage %+v (context must be the last top-level call, 30+60)", i, r.Usage)
		}
		if p.ContextWindow() != 2000 {
			t.Fatalf("turn %d: window %d, not the sub-agent's", i, p.ContextWindow())
		}
	}
	if p.ReportedModel() != "m-1" {
		t.Fatalf("reported %q", p.ReportedModel())
	}
	// After a switch the old window no longer applies, and the next result's still-listed old model is not used.
	if err := p.UseModel(context.Background(), "opus"); err != nil {
		t.Fatal(err)
	}
	if p.ContextWindow() != 0 {
		t.Fatalf("stale window %d after a switch", p.ContextWindow())
	}
	for i := 0; i < 10; i++ {
		if _, err := p.Send(context.Background(), Request{Items: []Item{p.User("multi tool")}}, nil); err != nil {
			t.Fatal(err)
		}
		if p.ContextWindow() != 9000 || p.ReportedModel() != "opus" {
			t.Fatalf("turn %d after switch: window %d model %q", i, p.ContextWindow(), p.ReportedModel())
		}
	}
}

func TestClaudePickWindow(t *testing.T) {
	u := map[string]int{"claude-opus-x[1m]": 1000000, "claude-haiku-y": 200000}
	if w := pickWindow(u, "claude-opus-x"); w != 1000000 {
		t.Fatal(w)
	}
	if w := pickWindow(u, "", "unknown"); w != 0 {
		t.Fatalf("ambiguous usage must not guess: %d", w)
	}
	if w := pickWindow(map[string]int{"only": 5}, "other"); w != 5 {
		t.Fatal(w)
	}
}

// A process killed after an interrupt never reports that turn's cost; the next response says the total is short.
func TestClaudeKilledTurnMarksCostIncomplete(t *testing.T) {
	old := interruptGrace
	interruptGrace = 200 * time.Millisecond
	t.Cleanup(func() { interruptGrace = old })
	p := newClaude(t, t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	if _, err := p.Send(ctx, Request{Items: []Item{p.User("stuck")}}, nil); err != context.Canceled {
		t.Fatal(err)
	}
	r, err := p.Send(context.Background(), Request{Items: []Item{p.User("next")}}, nil)
	if err != nil || !r.Usage.CostIncomplete {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = p.Send(context.Background(), Request{Items: []Item{p.User("after")}}, nil)
	if err != nil || r.Usage.CostIncomplete {
		t.Fatalf("reported once only: %+v %v", r, err)
	}
}

func TestClaudeRookPolicyArguments(t *testing.T) {
	if a := (&ClaudeCode{Permission: "rook"}).rookArgs(); a != nil {
		t.Fatalf("sandbox off adds nothing: %v", a)
	}
	if a := (&ClaudeCode{Permission: "ask", Sandbox: true}).rookArgs(); a != nil {
		t.Fatalf("only the rook policy: %v", a)
	}
	a := strings.Join((&ClaudeCode{Permission: "rook", Sandbox: true}).rookArgs(), " ")
	if !strings.Contains(a, `"autoAllowBashIfSandboxed":true`) || !strings.Contains(a, "--permission-mode acceptEdits") {
		t.Fatal(a)
	}
	// A mode the person chose in Args wins.
	a = strings.Join((&ClaudeCode{Permission: "rook", Sandbox: true, Args: []string{"--permission-mode", "auto"}}).rookArgs(), " ")
	if strings.Contains(a, "--permission-mode") || !strings.Contains(a, "--settings") {
		t.Fatal(a)
	}
	// Settings made from larik-rook's sandbox replace Claude Code's defaults.
	p := &ClaudeCode{Permission: "rook", Sandbox: true}
	p.SetSandboxSettings(`{"sandbox":{"enabled":true,"x":1}}`)
	if a := strings.Join(p.rookArgs(), " "); !strings.Contains(a, `"x":1`) || strings.Contains(a, "autoAllowBashIfSandboxed") {
		t.Fatal(a)
	}
	var v map[string]any
	if err := json.Unmarshal([]byte(rookSettings), &v); err != nil {
		t.Fatal(err)
	}
}

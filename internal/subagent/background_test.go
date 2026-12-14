package subagent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"larik/internal/agent"
	"larik/internal/llm"
	"larik/internal/permission"
)

// bgHarness wires a parent agent whose children block until gate closes.
type bgHarness struct {
	t      *testing.T
	fp     *funcProvider
	a      *agent.Agent
	gate   chan struct{}
	dir    string
	mu     sync.Mutex
	bgEvts []agent.Event
	done   chan agent.Event
}

func newBG(t *testing.T, mode permission.Mode, parent func(req llm.Request) llm.Message) *bgHarness {
	h := &bgHarness{t: t, gate: make(chan struct{}), done: make(chan agent.Event, 16)}
	h.fp = &funcProvider{gate: h.gate}
	h.fp.respond = func(req llm.Request) llm.Message {
		if isChild(req) {
			if strings.Contains(req.Messages[0].Text(), "needs bash") {
				if res := toolResults(req); len(res) > 0 {
					return text("child saw: " + res[0].Content)
				}
				return llm.Message{Blocks: []llm.Block{use("c1", "bash", `{"command":"touch from-bg.txt"}`)}}
			}
			return text("child result for: " + childPrompt(req))
		}
		return parent(req)
	}
	h.a, h.dir, _ = newParent(t, h.fp, mode)
	go func() {
		for e := range h.a.Background() {
			if e.Kind == agent.EvPermission {
				e.Reply <- agent.PermissionReply{Allow: true}
			}
			h.mu.Lock()
			h.bgEvts = append(h.bgEvts, e)
			h.mu.Unlock()
			if e.Kind == agent.EvTaskDone {
				h.done <- e
			}
		}
	}()
	t.Cleanup(h.a.StopAllBackground)
	return h
}

func (h *bgHarness) waitDone() agent.Event {
	h.t.Helper()
	select {
	case e := <-h.done:
		return e
	case <-time.After(5 * time.Second):
		h.t.Fatal("background task never finished")
		return agent.Event{}
	}
}

func lastUserText(req llm.Request) string {
	var b strings.Builder
	for _, blk := range req.Messages[len(req.Messages)-1].Blocks {
		b.WriteString(blk.Text + blk.Content)
	}
	return b.String()
}

func startBG(prompt string) llm.Message {
	return llm.Message{Blocks: []llm.Block{use("p1", "task", `{"action":"spawn","kind":"research","prompt":"`+prompt+`"}`)}}
}

// childPrompt is the task prompt a child received, without the mode note
// that may come before it.
func childPrompt(req llm.Request) string {
	text := strings.TrimSpace(req.Messages[0].Text())
	return text[strings.LastIndex(text, "\n")+1:]
}

// started is the task id in a spawn's result ("Started bg-1").
func started(t *testing.T, res llm.Block) string {
	t.Helper()
	id, ok := strings.CutPrefix(res.Content, "Started ")
	if !ok {
		t.Fatalf("spawn result = %q", res.Content)
	}
	return id
}

func TestBackgroundDeliveredWhenIdle(t *testing.T) {
	h := newBG(t, permission.ModeYolo, func(req llm.Request) llm.Message {
		switch {
		case strings.Contains(lastUserText(req), "<task-notification"):
			return text("got it")
		case len(toolResults(req)) > 0:
			return text("started; I'll carry on")
		}
		return startBG("research X")
	})

	evs := drain(h.a.Run(context.Background(), "go"), true)
	if evs[len(evs)-1].StopReason != "end_turn" {
		t.Fatalf("foreground turn should end while child runs")
	}
	reqs := h.fp.parentRequests()
	if res := toolResults(reqs[len(reqs)-1]); len(res) == 0 || res[0].Content != "Started bg-1" {
		t.Fatalf("task result = %+v", res)
	}
	if h.a.RunningBackground() != 1 {
		t.Fatal("child should still be running")
	}

	close(h.gate)
	done := h.waitDone()
	if done.ToolID != "bg-1" || done.StopReason != "completed" || !strings.Contains(done.Output, "child result for: research X") {
		t.Fatalf("done = %+v", done)
	}
	if h.a.PendingNotifications() != 1 {
		t.Fatal("result should be pending delivery")
	}
	ch, ok := h.a.RunNotifications(context.Background())
	if !ok {
		t.Fatal("expected a notification turn")
	}
	drain(ch, true)
	reqs = h.fp.parentRequests()
	last := lastUserText(reqs[len(reqs)-1])
	if !strings.Contains(last, `<task-notification id="bg-1" agent="research: research X" status="completed">`) || !strings.Contains(last, "child result for: research X") {
		t.Fatalf("notification turn prompt:\n%s", last)
	}
	if _, ok := h.a.RunNotifications(context.Background()); ok {
		t.Error("results must be delivered only once")
	}
}

func TestBackgroundInjectedMidTurn(t *testing.T) {
	var h *bgHarness
	step := 0
	h = newBG(t, permission.ModeYolo, func(req llm.Request) llm.Message {
		step++
		switch step {
		case 1:
			return startBG("side job")
		case 2: // child still gated: do foreground work, then let it finish
			close(h.gate)
			h.waitDone()
			return llm.Message{Blocks: []llm.Block{use("p2", "bash", `{"command":"true"}`)}}
		default:
			return text("done")
		}
	})
	drain(h.a.Run(context.Background(), "go"), true)
	parentReqs := h.fp.parentRequests()
	last := lastUserText(parentReqs[len(parentReqs)-1])
	if !strings.Contains(last, "<task-notification") || !strings.Contains(last, "child result for: side job") {
		t.Fatalf("result should ride along with the next request:\n%s", last)
	}
	if h.a.PendingNotifications() != 0 {
		t.Error("nothing should remain pending")
	}
}

func TestTaskWaitAndCancel(t *testing.T) {
	h := newBG(t, permission.ModeYolo, nil)
	step := 0
	var idA, idB string
	h.fp.respond = func(req llm.Request) llm.Message {
		if isChild(req) {
			return text("child result for: " + childPrompt(req))
		}
		step++
		switch step {
		case 1:
			return llm.Message{Blocks: []llm.Block{
				use("p1", "task", `{"action":"spawn","prompt":"job A"}`),
				use("p2", "task", `{"action":"spawn","prompt":"job B"}`),
			}}
		case 2:
			res := toolResults(req)
			idA, idB = started(t, res[0]), started(t, res[1])
			return llm.Message{Blocks: []llm.Block{use("p3", "task", `{"action":"cancel","id":"`+idB+`"}`)}}
		case 3:
			go func() { time.Sleep(100 * time.Millisecond); close(h.gate) }()
			return llm.Message{Blocks: []llm.Block{use("p4", "task", `{"action":"wait","id":"`+idA+`"}`)}}
		default:
			return text("finished")
		}
	}

	drain(h.a.Run(context.Background(), "go"), true)
	parent := h.fp.parentRequests()
	if res := toolResults(parent[2]); res[0].Content != "Cancelled "+idB {
		t.Errorf("cancel = %+v", res)
	}
	wait := toolResults(parent[3])[0].Content
	if !strings.Contains(wait, `<task id="`+idA+`" agent="research: job A" status="completed">`) || !strings.Contains(wait, "child result for: job A") {
		t.Errorf("wait = %s", wait)
	}
	if n := h.a.PendingNotifications(); n != 0 {
		t.Errorf("waited-on and cancelled tasks must not be re-delivered; pending=%d", n)
	}
	statuses := map[string]agent.BgStatus{}
	for _, tk := range h.a.BackgroundTasks() {
		statuses[tk.ID] = tk.Status
	}
	if statuses[idA] != agent.BgCompleted || statuses[idB] != agent.BgStopped {
		t.Errorf("statuses = %v", statuses)
	}
}

func TestResearchChildCannotWrite(t *testing.T) {
	h := newBG(t, permission.ModeBuild, func(req llm.Request) llm.Message {
		if len(toolResults(req)) > 0 {
			return text("ok")
		}
		return startBG("needs bash")
	})
	drain(h.a.Run(context.Background(), "go"), true)
	close(h.gate)
	done := h.waitDone()
	if done.StopReason != "completed" || !strings.Contains(done.Output, "child saw:") {
		t.Fatalf("done = %+v", done)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "from-bg.txt")); !os.IsNotExist(err) {
		t.Fatal("a research child must not write files")
	}
	// The child's events carry its task's label and id, so the TUI can put
	// them on that task's row.
	h.mu.Lock()
	defer h.mu.Unlock()
	labelled := false
	for _, e := range h.bgEvts {
		if e.Kind == agent.EvToolEnd && e.ToolName == "bash" {
			labelled = e.Agent == "research: needs bash" && e.TaskID == done.TaskID
		}
	}
	if !labelled {
		t.Errorf("child bash call should carry the task label and id: %+v", h.bgEvts)
	}
}

func TestTaskLabel(t *testing.T) {
	for _, c := range []struct{ kind, prompt, want string }{
		{"", "Find the parser\nthen report", "research: Find the parser"},
		{"build", "", "build"},
		{"build", strings.Repeat("x", 80), "build: " + strings.Repeat("x", 59) + "…"},
	} {
		if got := TaskLabel(c.kind, c.prompt); got != c.want {
			t.Errorf("TaskLabel(%q, %q) = %q, want %q", c.kind, c.prompt, got, c.want)
		}
	}
}

func TestReadOnlyModesCannotSpawnWriters(t *testing.T) {
	for _, mode := range []permission.Mode{permission.ModePlan, permission.ModeChat} {
		fp := &funcProvider{}
		fp.respond = func(req llm.Request) llm.Message {
			if len(toolResults(req)) > 0 {
				return text("done")
			}
			return llm.Message{Blocks: []llm.Block{use("p1", "task", `{"action":"spawn","kind":"build","prompt":"edit"}`)}}
		}
		a, _, _ := newParent(t, fp, mode)
		drain(a.Run(context.Background(), "go"), true)
		reqs := fp.requests()
		if res := toolResults(reqs[len(reqs)-1]); len(res) != 1 || !res[0].IsError || !strings.Contains(res[0].Content, "cannot spawn writers") {
			t.Errorf("%s: spawn build = %+v", mode, res)
		}
	}
}

func TestBackgroundLimit(t *testing.T) {
	h := newBG(t, permission.ModeYolo, func(llm.Request) llm.Message { return text("idle") })
	block := make(chan struct{})
	defer close(block)
	for i := 0; i < agent.MaxBackground; i++ {
		if _, err := h.a.StartBackground("x", func(ctx context.Context, _ func(agent.Event)) (string, bool) {
			select {
			case <-block:
			case <-ctx.Done():
			}
			return "", false
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.a.StartBackground("one too many", func(context.Context, func(agent.Event)) (string, bool) { return "", false }); err == nil {
		t.Error("expected the background limit to apply")
	}
}

func idOf(a *agent.Agent, label string) string {
	for _, t := range a.BackgroundTasks() {
		if t.Label == label {
			return t.ID
		}
	}
	return "missing"
}

func TestInterruptKeepsBackgroundRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	step := 0
	h := newBG(t, permission.ModeYolo, func(req llm.Request) llm.Message {
		step++
		if step == 1 {
			return startBG("survive")
		}
		cancel() // user presses Esc during the next foreground request
		return text("interrupted")
	})
	evs := drain(h.a.Run(ctx, "go"), true)
	if evs[len(evs)-1].StopReason != "interrupted" {
		t.Fatalf("stop = %s", evs[len(evs)-1].StopReason)
	}
	close(h.gate)
	if done := h.waitDone(); done.StopReason != "completed" || !strings.Contains(done.Output, "survive") {
		t.Fatalf("background task should survive a foreground interrupt: %+v", done)
	}
}

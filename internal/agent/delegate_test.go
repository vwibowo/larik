package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"larik-rook/internal/provider"
)

// delegate is a provider that runs its own loop, like an ACP agent.
type delegate struct {
	fake
	reqs        []provider.Request
	gateOpenAt  func() bool // whether the undo checkpoint existed when Send began
	sawCP       []bool
	obs         provider.Observer
	boundTo     string
	window      int
	editInSend  string // a transcript.json edit made while the agent works
	sessionFile string
}

func (d *delegate) Delegating() bool                    { return true }
func (d *delegate) SetObserver(o provider.Observer)     { d.obs = o }
func (d *delegate) BindSession(dir string)              { d.boundTo = dir }
func (d *delegate) ContextWindow() int                  { return d.window }
func (d *delegate) Text(provider.Item) (string, string) { return "", "" }
func (d *delegate) Shape(provider.Item) provider.Shape {
	return provider.Shape{Kind: provider.KindUser}
}
func (d *delegate) Send(ctx context.Context, r provider.Request, t func(string)) (*provider.Response, error) {
	d.reqs = append(d.reqs, r)
	if d.gateOpenAt != nil {
		d.sawCP = append(d.sawCP, d.gateOpenAt())
	}
	if d.editInSend != "" {
		_ = os.WriteFile(d.sessionFile, []byte(d.editInSend), 0o600)
	}
	return d.fake.Send(ctx, r, t)
}

// slowSnap takes its checkpoint after a delay and records when it has.
type slowSnap struct{ done chan struct{} }

func (s *slowSnap) CheckpointContext(context.Context, string) (string, error) {
	time.Sleep(150 * time.Millisecond)
	close(s.done)
	return "c1", nil
}
func (s *slowSnap) FinishContext(context.Context, string) error { return nil }

func TestDelegatedTurnUsesNoToolsAndWaitsForTheCheckpoint(t *testing.T) {
	d := &delegate{fake: fake{script: []*provider.Response{
		{Reply: "done", Usage: provider.Usage{Input: 10, Output: 2}}}}, window: 4096}
	a, _ := newAgent(t, d)
	snap := &slowSnap{done: make(chan struct{})}
	a.Snap = snap
	d.gateOpenAt = func() bool {
		select {
		case <-snap.done:
			return true
		default:
			return false
		}
	}
	d.sessionFile = filepath.Join(a.Sess.Dir, "transcript.json")
	var status string
	a.Ev.Status = func(s string) { status = s }
	reply, err := a.Submit(context.Background(), "go")
	if err != nil || reply != "done" {
		t.Fatalf("%q %v", reply, err)
	}
	if len(d.reqs) != 1 || len(d.reqs[0].Tools) != 0 {
		t.Fatalf("a delegated agent gets no tools: %+v", d.reqs)
	}
	if len(d.sawCP) != 1 || !d.sawCP[0] {
		t.Fatal("the agent must not start before the undo checkpoint exists")
	}
	for _, it := range a.Sess.Items {
		if s := string(it); strings.Contains(s, "[harness] turn") {
			t.Fatalf("the meter line is for the model, not a delegated agent: %s", s)
		}
	}
	if status == "" || a.Cfg.ContextWindow == nil || *a.Cfg.ContextWindow != 4096 {
		t.Fatalf("status=%q window=%v", status, a.Cfg.ContextWindow)
	}
	if d.boundTo != a.Sess.Dir {
		t.Fatalf("provider bound to %q, session is %q", d.boundTo, a.Sess.Dir)
	}
}

func TestDelegatedTranscriptEditsAreNotAdoptedAndRewindIsRefused(t *testing.T) {
	d := &delegate{fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, d)
	d.sessionFile = filepath.Join(a.Sess.Dir, "transcript.json")
	d.editInSend = `{"items":[]}`
	if _, err := a.Submit(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if a.Sess.Meta.Edits != 0 || a.Sess.EditPending {
		t.Fatalf("a delegated agent's transcript is not edited: edits=%d pending=%v", a.Sess.Meta.Edits, a.Sess.EditPending)
	}
	if _, err := a.Rewind(Turn{}, false); !errors.Is(err, ErrDelegated) {
		t.Fatalf("rewind must be refused, got %v", err)
	}
}

func TestDelegatedObserverReachesTheUI(t *testing.T) {
	d := &delegate{fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, d)
	var started, ended, asked string
	a.Ev.ToolStart = func(c, _ string) { started = c }
	a.Ev.ToolEnd = func(r string) { ended = r }
	a.Ev.Permission = func(_ context.Context, desc string) bool { asked = desc; return desc == "ls" }
	if _, err := a.Submit(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	d.obs.ToolStart("ls", "run")
	d.obs.ToolEnd("completed")
	if !d.obs.Ask(context.Background(), "ls") || d.obs.Ask(context.Background(), "rm") || asked != "rm" {
		t.Fatalf("asked=%q", asked)
	}
	if started != "ls" || ended != "completed" {
		t.Fatalf("%q %q", started, ended)
	}
	a.Ev.Permission = nil
	if d.obs.Ask(context.Background(), "ls") {
		t.Fatal("without a way to ask, a request is denied")
	}
}

func TestProviderReportedCostIsUsedAndShown(t *testing.T) {
	d := &delegate{fake: fake{script: []*provider.Response{
		{Reply: "a", Usage: provider.Usage{Input: 10, Output: 2, CostUSD: 0.25}},
		{Reply: "b", Usage: provider.Usage{Input: 10, Output: 2, CostUSD: 0.5}}}}}
	a, _ := newAgent(t, d)
	var line string
	a.Ev.Status = func(s string) { line = s }
	if _, err := a.Submit(context.Background(), "one"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Submit(context.Background(), "two"); err != nil {
		t.Fatal(err)
	}
	if a.Sess.Meta.CostUSD != 0.75 || !strings.Contains(a.StatusLine(), "$0.75") || line == "" {
		t.Fatalf("cost=%v line=%q", a.Sess.Meta.CostUSD, a.StatusLine())
	}
}

// A window the agent reported follows its later reports (another model); one the person set is never replaced.
// The context shown is the last call's prompt when the agent says so, not the turn's summed input.
func TestDelegatedWindowFollowsReportsAndContextIsTheLastCall(t *testing.T) {
	d := &delegate{fake: fake{script: []*provider.Response{
		{Reply: "a", Usage: provider.Usage{Input: 500, Output: 2, Context: 120}},
		{Reply: "b", Usage: provider.Usage{Input: 50, Output: 2, CostUSD: 0.01, CostIncomplete: true}}}}, window: 4096}
	a, _ := newAgent(t, d)
	a.Cfg.ContextWindow = nil
	if _, err := a.Submit(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	if a.Sess.Meta.LastContext != 120 || a.Sess.Meta.InputTokens != 500 {
		t.Fatalf("context %d input %d", a.Sess.Meta.LastContext, a.Sess.Meta.InputTokens)
	}
	d.window = 9000
	if _, err := a.Submit(context.Background(), "again"); err != nil {
		t.Fatal(err)
	}
	if a.Cfg.ContextWindow == nil || *a.Cfg.ContextWindow != 9000 {
		t.Fatalf("learned window must follow the agent: %v", a.Cfg.ContextWindow)
	}
	if a.Sess.Meta.LastContext != 50 || a.Sess.Meta.CostKnown {
		t.Fatalf("context %d costKnown %v", a.Sess.Meta.LastContext, a.Sess.Meta.CostKnown)
	}

	set := 1234
	a.Switch(d, nil, &set) // a configured window
	a.learnWindow()
	if *a.Cfg.ContextWindow != 1234 {
		t.Fatalf("a configured window was replaced: %d", *a.Cfg.ContextWindow)
	}
}

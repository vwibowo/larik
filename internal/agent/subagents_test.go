package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
)

func TestSubagentToolIsOptInAndNeverGivenToDelegates(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	if len(a.tools()) != 1 {
		t.Fatal("subagents enabled by default")
	}
	a.Cfg.Subagents.Enabled = true
	if len(a.tools()) != 2 || a.tools()[1].Name != "subagents" {
		t.Fatal("opt-in tool missing")
	}
	a.subagentStarted = a.Cfg.Subagents.MaxTasks
	if len(a.tools()) != 1 {
		t.Fatal("exhausted allowance was re-advertised")
	}
	a.subagentStarted = 0
	a.Prov = &delegate{}
	if len(a.tools()) != 1 {
		t.Fatal("native workers exposed to delegated provider")
	}
}
func TestParentJoinsWorkersAccountsUsageAndIsolatesContexts(t *testing.T) {
	args := `{"tasks":[{"name":"code","prompt":"focused source task"},{"name":"tests","prompt":"focused test task"}]}`
	p := &fake{script: []*provider.Response{{Calls: []provider.Call{{ID: "batch", Name: "subagents", Arguments: args}}, Usage: provider.Usage{Input: 77, Output: 3}}, {Reply: "coordinator done", Usage: provider.Usage{Input: 88, Output: 5}}}}
	a, _ := newAgent(t, p)
	a.Cfg.Subagents.Enabled = true
	a.FirstContext = "approved-constraint"
	a.Sess.Items = append(a.Sess.Items, p.User("parent-history-not-shared"))
	var active, created atomic.Int32
	// Capture the child requests rather than its internal provider-format text.
	a.forkWorker = func() (provider.Provider, error) {
		created.Add(1)
		return &requestWorker{check: func(req provider.Request) {
			initial := string(req.Items[0])
			if !strings.Contains(initial, "approved-constraint") || !strings.Contains(initial, "focused ") || strings.Contains(initial, "parent-history-not-shared") {
				t.Error("worker context was not isolated or lost approved constraints")
			}
			for _, tool := range req.Tools {
				if tool.Name == "bash" || tool.Name == "subagents" {
					t.Error("worker gained unsafe tools")
				}
			}
			active.Add(1)
			active.Add(-1)
		}}, nil
	}
	result, e := a.Submit(context.Background(), "use focused workers")
	if e != nil || result != "coordinator done" {
		t.Fatalf("%s %v", result, e)
	}
	if created.Load() != 2 || active.Load() != 0 || a.Sess.Meta.InputTokens != 185 || a.Sess.Meta.OutputTokens != 12 || a.Sess.Meta.LastContext != 88 || a.Sess.Meta.SubagentCalls != 2 || a.Sess.Meta.SubagentRequests != 2 {
		t.Fatalf("bad parent state: %+v", a.Sess.Meta)
	}
	if a.Sess.Meta.ContextSource != "reported" || a.Sess.Meta.ContextTurn != a.Sess.Meta.Turn {
		t.Fatalf("worker replaced parent provenance: %+v", a.Sess.Meta)
	}
	hasFindings := false
	if len(p.seen) == 2 {
		for _, item := range p.seen[1] {
			if strings.Contains(string(item), "verified finding") {
				hasFindings = true
			}
		}
	}
	if !hasFindings {
		t.Fatal("coordinator continued before receiving worker findings")
	}
	if _, e := os.Stat(a.Sess.OutPath(1)); e == nil {
		t.Fatal("artifact path should refer to the earlier model step, not the current step")
	}
	entries, _ := filepath.Glob(filepath.Join(a.Sess.Dir, "outputs", "t001_c1.txt"))
	if len(entries) != 1 {
		t.Fatal("bounded result artifact missing")
	}
}

type requestWorker struct {
	fake
	check func(provider.Request)
}

func (w *requestWorker) Send(_ context.Context, req provider.Request, _ func(string)) (*provider.Response, error) {
	w.check(req)
	return &provider.Response{Reply: "verified finding", Usage: provider.Usage{Input: 10, Output: 2}}, nil
}
func TestAllowanceIsSharedAcrossBatchesAndUnknownPricesFailClosed(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.Cfg.Subagents = config.DefaultSubagents()
	a.Cfg.Subagents.Enabled = true
	a.Cfg.Subagents.MaxTasks = 2
	var calls atomic.Int32
	a.forkWorker = func() (provider.Provider, error) {
		return &requestWorker{check: func(provider.Request) { calls.Add(1) }}, nil
	}
	single := provider.Call{Name: "subagents", Arguments: `{"tasks":[{"name":"one","prompt":"inspect"}]}`}
	for i := 0; i < 2; i++ {
		if out := a.runCall(context.Background(), i+1, single); !strings.Contains(out, `"status":"ok"`) {
			t.Fatal(out)
		}
	}
	if out := a.runCall(context.Background(), 3, single); !strings.Contains(out, "exhausted") {
		t.Fatal(out)
	}
	if calls.Load() != 2 {
		t.Fatal("per-task allowance bypassed")
	}
	a.subagentStarted = 0
	cost := 1.0
	a.Cfg.MaxCostUSD = &cost
	a.Prices = nil
	if out := a.runCall(context.Background(), 4, single); !strings.Contains(out, "known model prices") {
		t.Fatal(out)
	}
	if calls.Load() != 2 {
		t.Fatal("called provider without a known-cost guard")
	}
}
func TestOffAndInvalidWorkerArgumentsDoNotSendRequests(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	var calls atomic.Int32
	a.forkWorker = func() (provider.Provider, error) { calls.Add(1); return &fake{}, nil }
	call := provider.Call{Name: "subagents", Arguments: `{"tasks":[{"name":"one","prompt":"inspect"}]}`}
	if out := a.runCall(context.Background(), 1, call); !strings.Contains(out, "Off") {
		t.Fatal(out)
	}
	a.Cfg.Subagents.Enabled = true
	call.Arguments = `{"tasks":[],"command":"touch forbidden"}`
	if out := a.runCall(context.Background(), 1, call); !strings.Contains(out, "invalid") {
		t.Fatal(out)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid batch contacted a provider")
	}
}
func TestSubagentResultsRemainStructured(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.Cfg.Subagents.Enabled = true
	a.forkWorker = func() (provider.Provider, error) { return &requestWorker{check: func(provider.Request) {}}, nil }
	text := a.runCall(context.Background(), 1, provider.Call{Name: "subagents", Arguments: `{"tasks":[{"name":"one","prompt":"inspect"}]}`})
	var batch map[string]any
	if e := json.Unmarshal([]byte(text), &batch); e != nil {
		t.Fatalf("invalid worker result: %s", text)
	}
}

func TestRelativeStateHomeDoesNotBreakWorkerScoping(t *testing.T) {
	t.Setenv("LARIK_ROOK_HOME", "nonexistent-relative-state-fixture")
	a, _ := newAgent(t, &fake{})
	a.Cfg.Subagents.Enabled = true
	a.forkWorker = func() (provider.Provider, error) { return &requestWorker{check: func(provider.Request) {}}, nil }
	out := a.runCall(context.Background(), 1, provider.Call{Name: "subagents", Arguments: `{"tasks":[{"name":"one","prompt":"inspect"}]}`})
	if !strings.Contains(out, `"status":"ok"`) {
		t.Fatal(out)
	}
}

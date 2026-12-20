package subagents

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
)

type fakeProvider struct{}

func (fakeProvider) Send(context.Context, provider.Request, func(string)) (*provider.Response, error) {
	panic("sender must be used")
}
func (fakeProvider) User(s string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "user", "text": s})
	return b
}
func (fakeProvider) ToolResult(id, s string) provider.Item {
	b, _ := json.Marshal(map[string]string{"role": "tool", "id": id, "text": s})
	return b
}
func (fakeProvider) Text(provider.Item) (string, string) { return "", "" }
func (fakeProvider) Shape(provider.Item) provider.Shape {
	return provider.Shape{Kind: provider.KindOther}
}
func TestWorkersActuallyOverlapAndResultsKeepInputOrder(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxParallel = 2
	tasks := []Task{{"first", "inspect source"}, {"second", "inspect tests"}, {"third", "inspect docs"}}
	var active, maxActive atomic.Int32
	barrier := make(chan struct{})
	opt := Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(id int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(ctx context.Context, req provider.Request) (*provider.Response, error) {
			n := active.Add(1)
			defer active.Add(-1)
			for old := maxActive.Load(); n > old && !maxActive.CompareAndSwap(old, n); old = maxActive.Load() {
			}
			if n == 2 {
				select {
				case <-barrier:
				default:
					close(barrier)
				}
			}
			select {
			case <-barrier:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			time.Sleep(10 * time.Millisecond)
			for _, tool := range req.Tools {
				if tool.Name == "bash" || tool.Name == "subagents" {
					t.Error("worker received unsafe tools")
				}
			}
			return &provider.Response{Reply: "finding", Usage: provider.Usage{Input: 10, Output: 2}}, nil
		}, nil
	}}
	batch, e := Run(context.Background(), tasks, opt)
	if e != nil {
		t.Fatal(e)
	}
	if maxActive.Load() != 2 || active.Load() != 0 || len(batch.Results) != 3 || batch.Requests != 3 || batch.Usage.Input != 30 {
		t.Fatalf("wrong overlap/usage: %+v active=%d max=%d", batch, active.Load(), maxActive.Load())
	}
	for i, r := range batch.Results {
		if r.Name != tasks[i].Name || r.Status != "ok" {
			t.Fatal("results reordered or lost")
		}
	}
}
func TestCancellationJoinsStartedAndQueuedWorkers(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxParallel = 1
	started := make(chan struct{})
	var active atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	opt := Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(ctx context.Context, _ provider.Request) (*provider.Response, error) {
			active.Add(1)
			defer active.Add(-1)
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}, nil
	}}
	done := make(chan Batch, 1)
	go func() { b, _ := Run(ctx, []Task{{"a", "task"}, {"b", "task"}}, opt); done <- b }()
	<-started
	cancel()
	select {
	case batch := <-done:
		if active.Load() != 0 || batch.Requests != 1 {
			t.Fatal("worker leaked or queued task started")
		}
		for _, r := range batch.Results {
			if r.Status != "cancelled" {
				t.Fatal(r.Status)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("batch did not cancel")
	}
}
func TestStepAndContextLimitsAndNoRecursiveCapability(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxTurns = 2
	calls := 0
	opt := Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(_ context.Context, req provider.Request) (*provider.Response, error) {
			calls++
			if calls == 2 && !strings.Contains(string(req.Items[len(req.Items)-1]), "not permitted") {
				t.Error("unknown tool was not rejected")
			}
			return &provider.Response{Items: []provider.Item{json.RawMessage(`{"role":"assistant"}`)}, Calls: []provider.Call{{ID: "nested", Name: "subagents", Arguments: `{}`}}}, nil
		}, nil
	}}
	batch, e := Run(context.Background(), []Task{{"a", "task"}}, opt)
	if e != nil || calls != 2 || batch.Results[0].Status != "step_limit" {
		t.Fatalf("batch %+v err %v", batch, e)
	}
	opt.ApprovedContext = strings.Repeat("x", (128<<10)+1)
	if _, e := Run(context.Background(), []Task{{"a", "task"}}, opt); e == nil {
		t.Fatal("silently truncated constraints")
	}
}
func TestReportedCostBudgetStopsFutureCalls(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxParallel = 1
	remaining := 0.1
	calls := 0
	opt := Options{Settings: settings, Workspace: w, FirstID: 1, RemainingCost: &remaining, Cost: func(provider.Usage) float64 { return 0.2 }, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(context.Context, provider.Request) (*provider.Response, error) {
			calls++
			return &provider.Response{Reply: "done", Usage: provider.Usage{Input: 1}}, nil
		}, nil
	}}
	batch, e := Run(context.Background(), []Task{{"a", "task"}, {"b", "task"}}, opt)
	if e != nil || calls != 1 || !batch.CostLimited || batch.Requests != 1 || batch.Usage.Input != 1 {
		t.Fatalf("cost guard failed: %+v err %v", batch, e)
	}
}
func TestTaskArgumentsAreStrictAndBounded(t *testing.T) {
	for _, raw := range []string{`null`, `{"tasks":[]}`, `{"tasks":[{"name":"a","prompt":"x","shell":"rm"}]}`, `{"tasks":[{"name":"a","prompt":"x"},{"name":"a","prompt":"y"}]}`, `{"tasks":[{"name":"a","prompt":"x"}]} {}`} {
		if _, e := Parse(raw, 2); e == nil {
			t.Fatal("accepted invalid worker batch")
		}
	}
	if _, e := Parse(`{"tasks":[{"name":"a","prompt":"x"},{"name":"b","prompt":"y"}]}`, 1); e == nil {
		t.Fatal("exceeded allowance")
	}
}

func TestBatchDeadlineCoversQueuedWorkAndJoinsWorkers(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxParallel = 1
	settings.TimeoutS = 1
	var active atomic.Int32
	opt := Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(ctx context.Context, _ provider.Request) (*provider.Response, error) {
			active.Add(1)
			defer active.Add(-1)
			<-ctx.Done()
			return nil, ctx.Err()
		}, nil
	}}
	start := time.Now()
	batch, e := Run(context.Background(), []Task{{"a", "task"}, {"b", "task"}}, opt)
	if e != nil || active.Load() != 0 || batch.Requests != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("unbounded batch or leaked worker: %+v %v", batch, e)
	}
	for _, r := range batch.Results {
		if r.Status != "deadline" {
			t.Fatal(r.Status)
		}
	}
}

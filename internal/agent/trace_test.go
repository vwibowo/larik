package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"larik/internal/provider"
	"larik/internal/trace"
)

func readTrace(t *testing.T, dir string) []trace.Event {
	t.Helper()
	f, err := os.Open(filepath.Join(dir, trace.File))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []trace.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e trace.Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("bad line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func types(es []trace.Event) string {
	var b []string
	for _, e := range es {
		if e.Type != "phase" {
			b = append(b, e.Type)
		}
	}
	return strings.Join(b, " ")
}

func TestTraceRecordsTaskModelToolAndRetry(t *testing.T) {
	t.Setenv("MY_SERVICE_TOKEN", "tok-1234567890-secret")
	f := &flaky{errs: []error{&provider.Error{Status: 503, Body: `{"error":{"message":"busy"}}`}},
		fake: fake{script: []*provider.Response{
			{Items: []provider.Item{json.RawMessage(`{"role":"assistant","call":"c1"}`)},
				Calls: []provider.Call{{ID: "c1", Name: "bash", Arguments: `{"command":"echo $MY_SERVICE_TOKEN","description":"Print it"}`}},
				Usage: provider.Usage{Input: 100, Output: 5}},
			{Reply: "done", Usage: provider.Usage{Input: 150, Output: 2}},
		}}}
	a, _ := newAgent(t, f)
	a.Cfg.Trace.Level = trace.Full
	if reply, err := a.Submit(context.Background(), "go"); err != nil || reply != "done" {
		t.Fatalf("%q %v", reply, err)
	}
	es := readTrace(t, a.Sess.Dir)
	want := "task_start model_start attempt_error retry model_end tool_start tool_end model_start model_end task_end"
	if got := types(es); got != want {
		t.Fatalf("events:\n got %s\nwant %s", got, want)
	}
	var phases int
	for _, e := range es {
		if e.Task == "" || e.T.IsZero() {
			t.Fatalf("event without task or time: %+v", e)
		}
		if e.Type == "phase" {
			phases++
		}
		switch e.Type {
		case "attempt_error":
			if e.Data["status"] != float64(503) || e.Span == "" {
				t.Fatalf("attempt error = %+v", e)
			}
		case "tool_start":
			if e.Data["command"] != "echo $MY_SERVICE_TOKEN" || e.Step != 1 {
				t.Fatalf("tool start = %+v", e)
			}
		case "tool_end":
			r, _ := e.Data["result"].(string)
			if strings.Contains(r, "tok-1234567890-secret") || !strings.Contains(r, "[redacted]") || e.Outcome != "ok" || e.DurMS <= 0 {
				t.Fatalf("tool end = %+v", e)
			}
		case "model_end":
			if e.Step == 2 && e.Data["reply"] != "done" {
				t.Fatalf("model end = %+v", e)
			}
		case "task_end":
			if e.Data["reply"] != "done" || e.Data["output_tokens"] != float64(7) || e.Outcome != "ok" {
				t.Fatalf("task end = %+v", e)
			}
		}
	}
	if phases == 0 {
		t.Fatal("no timing phases in the trace")
	}
	// The second request only lists what is new since the first: the reply, the tool result, the meter line.
	var starts []trace.Event
	for _, e := range es {
		if e.Type == "model_start" {
			starts = append(starts, e)
		}
	}
	if n, _ := starts[1].Data["new_items"].([]any); len(n) != 3 || starts[1].Data["instructions"] != nil {
		t.Fatalf("second request = %+v", starts[1].Data)
	}
	if _, err := os.Stat(filepath.Join(a.Sess.Dir, "timings.json")); err == nil {
		t.Fatal("tracing turned on the timings report")
	}
}

func TestTraceMetaHasNoContent(t *testing.T) {
	f := &fake{script: []*provider.Response{
		{Items: []provider.Item{json.RawMessage(`{"role":"assistant","call":"c1"}`)},
			Calls: []provider.Call{{ID: "c1", Name: "bash", Arguments: `{"command":"echo private-words","description":"d"}`}}},
		{Reply: "secret reply text"},
	}}
	a, _ := newAgent(t, f)
	a.Cfg.Trace.Level = trace.Meta
	if _, err := a.Submit(context.Background(), "my private prompt"); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(a.Sess.Dir, trace.File))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"private-words", "secret reply text", "my private prompt"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("meta trace contains %q", s)
		}
	}
	if !strings.Contains(string(b), `"tool_end"`) {
		t.Fatal("meta trace lost its events")
	}
}

func TestTraceOffWritesNothing(t *testing.T) {
	a, _ := newAgent(t, &fake{script: []*provider.Response{{Reply: "ok"}}})
	if _, err := a.Submit(context.Background(), "x"); err != nil {
		t.Fatal(err)
	}
	if trace.Exists(a.Sess.Dir) {
		t.Fatal("a trace was written with tracing off")
	}
}

// fileWorker lists the workspace once, then reports.
type fileWorker struct {
	fake
	n atomic.Int32
}

func (w *fileWorker) Send(_ context.Context, req provider.Request, _ func(string)) (*provider.Response, error) {
	if w.n.Add(1) == 1 {
		return &provider.Response{Calls: []provider.Call{{ID: "f1", Name: "list_files", Arguments: `{"path":"."}`}}, Usage: provider.Usage{Input: 5, Output: 1}}, nil
	}
	return &provider.Response{Reply: "worker finding", Usage: provider.Usage{Input: 9, Output: 2}}, nil
}

func TestTraceNestsSubagentWorkersUnderTheirToolCall(t *testing.T) {
	args := `{"tasks":[{"name":"look","prompt":"list the folder"}]}`
	p := &fake{script: []*provider.Response{{Calls: []provider.Call{{ID: "batch", Name: "subagents", Arguments: args}}}, {Reply: "done"}}}
	a, _ := newAgent(t, p)
	a.Cfg.Subagents.Enabled = true
	a.Cfg.Trace.Level = trace.Full
	a.forkWorker = func() (provider.Provider, error) { return &fileWorker{}, nil }
	if reply, err := a.Submit(context.Background(), "go"); err != nil || reply != "done" {
		t.Fatalf("%q %v", reply, err)
	}
	es := readTrace(t, a.Sess.Dir)
	byType := map[string][]trace.Event{}
	for _, e := range es {
		byType[e.Type] = append(byType[e.Type], e)
	}
	var toolSpan string
	for _, e := range byType["tool_start"] {
		if e.Data["name"] == "subagents" {
			toolSpan = e.Span
		}
	}
	ws := byType["worker_start"]
	if toolSpan == "" || len(ws) != 1 || ws[0].Parent != toolSpan || ws[0].Worker != 1 || ws[0].Data["prompt"] != "list the folder" {
		t.Fatalf("worker start = %+v (tool span %q)", ws, toolSpan)
	}
	we := byType["worker_end"]
	if len(we) != 1 || we[0].Span != ws[0].Span || we[0].Outcome != "ok" || we[0].Data["output"] != "worker finding" || we[0].Data["requests"] != float64(2) {
		t.Fatalf("worker end = %+v", we)
	}
	var workerModels, workerFiles int
	for _, e := range byType["model_start"] {
		if e.Parent == ws[0].Span {
			workerModels++
			if e.Data["purpose"] != "subagent" || e.Worker != 1 {
				t.Fatalf("worker model call = %+v", e)
			}
		}
	}
	for _, e := range byType["tool_end"] {
		if e.Parent == ws[0].Span && e.Data["name"] == "list_files" {
			workerFiles++
		}
	}
	if workerModels != 2 || workerFiles != 1 {
		t.Fatalf("worker calls: %d model, %d file", workerModels, workerFiles)
	}
}

func TestTracedBashCommandsGetTheTraceToAppendTo(t *testing.T) {
	t.Setenv(trace.EnvPath, "/somewhere/else/trace.jsonl") // an outer larik's trace must not leak through
	call := `{"command":"echo \"[$LARIK_TRACE][$LARIK_TRACE_PARENT][$LARIK_TRACE_LEVEL]\"","description":"Show env"}`
	run := func(level string) (string, []trace.Event, string) {
		f := &fake{script: []*provider.Response{{Calls: []provider.Call{{ID: "c1", Name: "bash", Arguments: call}}}, {Reply: "done"}}}
		a, _ := newAgent(t, f)
		a.Cfg.Trace.Level = level
		if _, err := a.Submit(context.Background(), "go"); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, it := range f.seen[1] {
			b.Write(it)
		}
		out := b.String()
		if level == trace.Off {
			return out, nil, a.Sess.Dir
		}
		return out, readTrace(t, a.Sess.Dir), a.Sess.Dir
	}
	out, es, dir := run(trace.Full)
	var span string
	for _, e := range es {
		if e.Type == "tool_start" {
			span = e.Span
		}
	}
	if want := "[" + filepath.Join(dir, trace.File) + "][" + span + "][full]"; span == "" || !strings.Contains(out, strings.ReplaceAll(want, "/", `\/`)) && !strings.Contains(out, want) {
		t.Fatalf("command saw %s, want %s", out, want)
	}
	if out, _, _ := run(trace.Off); !strings.Contains(out, "[][][]") {
		t.Fatalf("untraced command saw %s", out)
	}
}

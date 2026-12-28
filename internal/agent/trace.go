package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"larik/internal/provider"
	"larik/internal/subagents"
	"larik/internal/telemetry"
	"larik/internal/trace"
)

// The session trace (config debug_trace): what the loop did, for the person to inspect with `larik trace`. Every
// helper here is a no-op while tracing is off.

// tr is the running task's trace writer, nil when tracing is off.
func (a *Agent) tr() *trace.Writer { return a.traceW.Load() }

// SetTraceLevel changes the trace level from the next task on (the TUI's /trace). It is not saved.
func (a *Agent) SetTraceLevel(level string) error {
	if !trace.ValidLevel(level) || level == "" {
		return errors.New("use off, meta or full")
	}
	a.mu.Lock()
	a.Cfg.Trace.Level = level
	a.mu.Unlock()
	return nil
}

// TraceLevel is the level the next task records at ("off" when unset).
func (a *Agent) TraceLevel() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.Cfg.Trace.Level == "" {
		return trace.Off
	}
	return a.Cfg.Trace.Level
}

// openTrace starts the task's trace and returns the context that also feeds timing spans into it.
func (a *Agent) openTrace(ctx context.Context, task, text string) context.Context {
	a.mu.Lock()
	lvl, maxMB := a.Cfg.Trace.Level, a.Cfg.Trace.MaxMB
	a.mu.Unlock()
	if lvl == "" || lvl == trace.Off {
		return ctx
	}
	w, err := trace.Open(a.Sess.Dir, lvl, maxMB, task, nil)
	if err != nil || w == nil {
		if err != nil {
			a.notice("the session trace could not be opened: " + err.Error())
		}
		return ctx
	}
	a.traceW.Store(w)
	rt := provider.DescribeRuntime(a.Prov)
	data := map[string]any{"text": text, "level": lvl, "model": rt.Model, "mode": a.Cfg.EffectiveMode(),
		"workdir": a.Cfg.Workdir, "sandbox": a.Cfg.Sandbox.Mode, "bash_env": a.Cfg.BashEnv.Mode,
		"delegated": a.delegating(), "turn": a.Sess.Meta.Turn, "items": len(a.Sess.Items),
		"provider": a.Sess.Info.Provider, "api_type": a.Sess.Info.APIType, "effort": rt.Effort}
	if rt.Auth != "" {
		data["auth"] = rt.Auth
	}
	if a.Cfg.ContextWindow != nil {
		data["context_window"] = *a.Cfg.ContextWindow
	}
	a.traceStart = a.Sess.Meta
	a.traceTask = w.NewSpan()
	w.Emit(trace.Event{Type: "task_start", Span: a.traceTask, Data: data})
	return telemetry.WithSink(ctx, func(e telemetry.Event, start time.Time) {
		w.Emit(trace.Event{T: start, Type: "phase", Step: e.Step, Call: e.Call, Attempt: e.Attempt, Worker: e.Worker,
			DurMS: e.DurationMS, Outcome: e.Outcome, Data: map[string]any{"phase": e.Phase, "bytes": e.Bytes}})
	})
}

// closeTrace ends the task's trace.
func (a *Agent) closeTrace(started time.Time, reply string, err error) {
	w := a.traceW.Swap(nil)
	if w == nil {
		return
	}
	m, s := a.Sess.Meta, a.traceStart
	data := map[string]any{"reply": reply, "turns": m.Turn - s.Turn, "input_tokens": m.InputTokens - s.InputTokens,
		"cached_tokens": m.CachedTokens - s.CachedTokens, "output_tokens": m.OutputTokens - s.OutputTokens,
		"cost_usd": m.CostUSD - s.CostUSD, "context": m.LastContext, "bash_calls": m.BashCalls - s.BashCalls}
	if err != nil {
		data["error"] = a.failureOf(err)
	}
	w.Emit(trace.Event{Type: "task_end", Span: a.traceTask, DurMS: ms(time.Since(started)), Outcome: outcomeOf(err), Data: data})
	_ = w.Close()
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func outcomeOf(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	}
	return "error"
}

func scoped(ctx context.Context, e trace.Event) trace.Event {
	e.Step, e.Call, e.Attempt, e.Worker = telemetry.IDs(ctx)
	e.Parent = traceParent(ctx)
	return e
}

type traceParentKey struct{}

// withTraceParent marks what runs under ctx as inside span (a tool call's span, a worker's).
func withTraceParent(ctx context.Context, span string) context.Context {
	if span == "" {
		return ctx
	}
	return context.WithValue(ctx, traceParentKey{}, span)
}

func traceParent(ctx context.Context) string {
	s, _ := ctx.Value(traceParentKey{}).(string)
	return s
}

// maxRawItem bounds one transcript item copied into the trace (an inline image is megabytes).
const maxRawItem = 64 << 10

func (a *Agent) itemViews(items []provider.Item) []map[string]any {
	out := make([]map[string]any, 0, len(items))
	for _, it := range items {
		role, text := a.Prov.Text(it)
		v := map[string]any{"role": role, "text": text, "bytes": len(it), "kind": string(a.Prov.Shape(it).Kind)}
		if len(it) <= maxRawItem {
			v["raw"] = json.RawMessage(it)
		}
		out = append(out, v)
	}
	return out
}

// traceModelStart records a model call: what is new in the request since the previous one, and the instructions
// when they changed. It returns the span id.
func (a *Agent) traceModelStart(ctx context.Context, req provider.Request) string {
	w := a.tr()
	if w == nil {
		return ""
	}
	purpose, _ := ctx.Value(callPurposeKey{}).(string)
	if purpose == "" {
		purpose = "main"
	}
	data := map[string]any{"purpose": purpose, "items": len(req.Items)}
	from := 0
	if purpose == "main" || purpose == "subagent" { // a worker is its own Agent, with its own count
		if a.traceSent <= len(req.Items) {
			from = a.traceSent
		}
		a.traceSent = len(req.Items)
	}
	data["new_from"] = from
	data["new_items"] = a.itemViews(req.Items[from:])
	sum := sha256.Sum256([]byte(req.Instructions))
	h := hex.EncodeToString(sum[:8])
	data["instructions_sha"] = h
	if h != a.traceInstr {
		data["instructions"] = req.Instructions
		a.traceInstr = h
	}
	tools := make([]string, 0, len(req.Tools))
	for _, t := range req.Tools {
		tools = append(tools, t.Name)
	}
	data["tools"] = tools
	span := w.NewSpan()
	w.Emit(scoped(ctx, trace.Event{Type: "model_start", Span: span, Data: data}))
	return span
}

func (a *Agent) traceModelEnd(ctx context.Context, span string, started time.Time, resp *provider.Response, err error) {
	w := a.tr()
	if w == nil {
		return
	}
	data := map[string]any{}
	if resp != nil {
		calls := make([]map[string]any, 0, len(resp.Calls))
		for _, c := range resp.Calls {
			calls = append(calls, map[string]any{"id": c.ID, "name": c.Name, "arguments": c.Arguments})
		}
		data["reply"], data["calls"], data["incomplete"] = resp.Reply, calls, resp.Incomplete
		data["usage"] = map[string]any{"input": resp.Usage.Input, "cached": resp.Usage.Cached,
			"cache_write": resp.Usage.CacheWrite, "output": resp.Usage.Output, "cost_usd": resp.Usage.CostUSD}
		if resp.Refusal != "" {
			data["refusal"] = resp.Refusal
		}
		data["new_items"] = a.itemViews(resp.Items)
	}
	if err != nil {
		data["error"] = a.FailureText(err)
	}
	w.Emit(scoped(ctx, trace.Event{Type: "model_end", Span: span, DurMS: ms(time.Since(started)), Outcome: outcomeOf(err), Data: data}))
}

// traceAttemptError records one failed attempt, with the HTTP status and the clipped body the API returned. A
// "retry" event follows when it is tried again.
func (a *Agent) traceAttemptError(ctx context.Context, span string, err error) {
	w := a.tr()
	if w == nil {
		return
	}
	data := map[string]any{"error": a.FailureText(err)}
	var pe *provider.Error
	if errors.As(err, &pe) {
		data["status"], data["body"] = pe.Status, clip(pe.Body, 4000)
		if c := errorCode(pe.Body); c != "" {
			data["code"] = c
		}
	}
	w.Emit(scoped(ctx, trace.Event{Type: "attempt_error", Span: span, Outcome: outcomeOf(err), Data: data}))
}

func (a *Agent) traceToolStart(ctx context.Context, k int, c provider.Call) string {
	w := a.tr()
	if w == nil {
		return ""
	}
	data := map[string]any{"id": c.ID, "name": c.Name, "index": k, "arguments": c.Arguments}
	var args struct {
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	if json.Unmarshal([]byte(c.Arguments), &args) == nil && args.Command != "" {
		data["command"], data["description"] = args.Command, args.Description
	}
	span := w.NewSpan()
	w.Emit(scoped(ctx, trace.Event{Type: "tool_start", Span: span, Data: data}))
	return span
}

func (a *Agent) traceToolEnd(ctx context.Context, span string, k int, c provider.Call, started time.Time, result string) {
	w := a.tr()
	if w == nil {
		return
	}
	state := a.lastToolState
	a.lastToolState = ""
	outcome := "ok"
	switch state {
	case "failed", "timed_out", "timeout":
		outcome = "error"
	case "interrupted":
		outcome = "cancelled"
	}
	data := map[string]any{"id": c.ID, "name": c.Name, "result": result, "result_chars": len(result)}
	if state != "" {
		data["state"] = state
	}
	if c.Name == "bash" {
		if p := a.Sess.OutPath(k); p != "" {
			if st, err := os.Stat(p); err == nil {
				data["output_file"], data["output_bytes"] = p, st.Size()
			}
		}
	}
	w.Emit(scoped(ctx, trace.Event{Type: "tool_end", Span: span, DurMS: ms(time.Since(started)), Outcome: outcome, Data: data}))
}

// traceEvent records a point event (a notice, a permission answer, a transcript recovery, ...).
func (a *Agent) traceEvent(ctx context.Context, typ string, data map[string]any) {
	w := a.tr()
	if w == nil {
		return
	}
	e := trace.Event{Type: typ, Data: data}
	if ctx != nil {
		e = scoped(ctx, e)
	}
	w.Emit(e)
}

// traceWorkerStart opens a subagent worker's span inside the subagents tool call, and returns the context its
// model and file calls run under.
func (a *Agent) traceWorkerStart(ctx context.Context, id int, name, prompt string) context.Context {
	ctx = context.WithValue(ctx, callPurposeKey{}, "subagent")
	w := a.tr()
	if w == nil {
		return ctx
	}
	span := w.NewSpan()
	w.Emit(scoped(ctx, trace.Event{Type: "worker_start", Span: span, Worker: id, Data: map[string]any{"id": fmt.Sprint(id), "name": name, "prompt": prompt}}))
	return context.WithValue(withTraceParent(ctx, span), traceWorkerKey{}, workerSpan{span, time.Now()})
}

type traceWorkerKey struct{}
type workerSpan struct {
	span    string
	started time.Time
}

func (a *Agent) traceWorkerEnd(ctx context.Context, r subagents.Result) {
	w := a.tr()
	ws, ok := ctx.Value(traceWorkerKey{}).(workerSpan)
	if w == nil || !ok {
		return
	}
	outcome := "ok"
	switch r.Status {
	case "ok":
	case "cancelled":
		outcome = "cancelled"
	case "deadline":
		outcome = "deadline"
	default:
		outcome = "error"
	}
	data := map[string]any{"status": r.Status, "output": r.Output, "requests": r.Requests,
		"usage": map[string]any{"input": r.Usage.Input, "cached": r.Usage.Cached, "output": r.Usage.Output, "cost_usd": r.Usage.CostUSD}}
	if r.PartialOutput != "" {
		data["partial_output"] = r.PartialOutput
	}
	e := scoped(ctx, trace.Event{Type: "worker_end", Span: ws.span, Worker: r.ID, DurMS: ms(time.Since(ws.started)), Outcome: outcome, Data: data})
	e.Parent = "" // the span's own id is ws.span; its parent was recorded at the start
	w.Emit(e)
}

// traceWorkerFile records one of a worker's file operations (read_file, list_files, search_files).
func (a *Agent) traceWorkerFile(ctx context.Context, c provider.Call) func(string) {
	w := a.tr()
	if w == nil {
		return func(string) {}
	}
	span, started := w.NewSpan(), time.Now()
	w.Emit(scoped(ctx, trace.Event{Type: "tool_start", Span: span, Data: map[string]any{"id": c.ID, "name": c.Name, "arguments": c.Arguments}}))
	return func(out string) {
		outcome := "ok"
		if ctx.Err() != nil {
			outcome = outcomeOf(ctx.Err())
		}
		w.Emit(scoped(ctx, trace.Event{Type: "tool_end", Span: span, DurMS: ms(time.Since(started)), Outcome: outcome,
			Data: map[string]any{"id": c.ID, "name": c.Name, "result": out, "result_chars": len(out)}}))
	}
}

// Package telemetry records bounded, content-free local timing spans. Durations
// can overlap (notably checkpoint preparation and model calls); never sum them
// and describe the result as total task wall time.
package telemetry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const MaxEvents = 512

var phases = map[string]bool{"subagent_batch": true, "subagent": true, "subagent_file": true, "task": true, "provider_attempt": true, "request_dispatch": true, "request_prepare": true, "auth": true, "first_byte": true, "first_event": true, "first_text": true, "retry_wait": true, "tool": true, "permission": true, "snapshot_prepare": true, "snapshot_wait": true, "snapshot_finish": true, "snapshot_lock": true, "transcript_check": true, "transcript_save": true, "recovery_copy": true, "compaction": true, "ui_lag": true, "ui_refresh": true}

type Event struct {
	Phase      string  `json:"phase"`
	Step       int     `json:"step"`
	Worker     int     `json:"worker,omitempty"`
	Call       int     `json:"call,omitempty"`
	Attempt    int     `json:"attempt,omitempty"`
	StartMS    float64 `json:"start_ms"`
	DurationMS float64 `json:"duration_ms"`
	Outcome    string  `json:"outcome"`
	Bytes      int     `json:"bytes,omitempty"`
}
type Total struct {
	Count      int     `json:"count"`
	DurationMS float64 `json:"inclusive_ms"`
}
type Report struct {
	TaskID  string           `json:"task_id"`
	WallMS  float64          `json:"wall_ms"`
	Events  []Event          `json:"events"`
	Totals  map[string]Total `json:"totals"`
	Dropped int              `json:"events_omitted"`
}
type Recorder struct {
	mu     sync.Mutex
	start  time.Time
	report Report
}
type key struct{}
type scope struct {
	rec           *Recorder
	sink          func(Event, time.Time)
	step, attempt int
	call          int
	worker        int
}

func New(id string) *Recorder {
	return &Recorder{start: time.Now(), report: Report{TaskID: id, Totals: map[string]Total{}}}
}
func With(ctx context.Context, r *Recorder) context.Context {
	if r == nil {
		return ctx
	}
	s, _ := ctx.Value(key{}).(scope)
	s.rec = r
	return context.WithValue(ctx, key{}, s)
}

// WithSink also hands every span to fn with its absolute start (the session trace). Spans stay content-free.
func WithSink(ctx context.Context, fn func(Event, time.Time)) context.Context {
	if fn == nil {
		return ctx
	}
	s, _ := ctx.Value(key{}).(scope)
	s.sink = fn
	return context.WithValue(ctx, key{}, s)
}

// IDs are the step, call, attempt and worker the context is scoped to (zeros when nothing records).
func IDs(ctx context.Context) (step, call, attempt, worker int) {
	s, _ := ctx.Value(key{}).(scope)
	return s.step, s.call, s.attempt, s.worker
}
func Scope(ctx context.Context, step, attempt int) context.Context {
	s, _ := ctx.Value(key{}).(scope)
	if !s.on() {
		return ctx
	}
	s.step, s.attempt = step, attempt
	return context.WithValue(ctx, key{}, s)
}
func (s scope) on() bool               { return s.rec != nil || s.sink != nil }
func Enabled(ctx context.Context) bool { s, _ := ctx.Value(key{}).(scope); return s.on() }
func outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline"
	default:
		return "error"
	}
}

// Start returns a no-op when diagnostics are disabled. Names are allowlisted so
// an accidental raw command/error cannot enter timing output.
func Start(ctx context.Context, name string) func(error) {
	if !Enabled(ctx) || !phases[name] {
		return func(error) {}
	}
	start := time.Now()
	return func(e error) { Record(ctx, name, start, time.Since(start), 0, e) }
}
func Record(ctx context.Context, name string, start time.Time, d time.Duration, bytes int, err error) {
	s, _ := ctx.Value(key{}).(scope)
	if !s.on() || !phases[name] {
		return
	}
	event := Event{Phase: name, Step: s.step, Worker: s.worker, Call: s.call, Attempt: s.attempt, DurationMS: float64(d) / float64(time.Millisecond), Outcome: outcome(err), Bytes: bytes}
	if s.sink != nil {
		s.sink(event, start)
	}
	r := s.rec
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	event.StartMS = float64(start.Sub(r.start)) / float64(time.Millisecond)
	total := r.report.Totals[name]
	total.Count++
	total.DurationMS += event.DurationMS
	r.report.Totals[name] = total
	if len(r.report.Events) < MaxEvents {
		r.report.Events = append(r.report.Events, event)
	} else {
		r.report.Dropped++
	}
}
func (r *Recorder) Report() Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.report
	out.WallMS = float64(time.Since(r.start)) / float64(time.Millisecond)
	out.Events = append([]Event(nil), r.report.Events...)
	out.Totals = map[string]Total{}
	for k, v := range r.report.Totals {
		out.Totals[k] = v
	}
	return out
}

// Save replaces only the last task report; storage never grows with task count.
func Save(dir string, report Report) error {
	b, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".timings-*")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0o600); e == nil {
		_, e = f.Write(b)
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), filepath.Join(dir, "timings.json"))
	}
	return e
}

// Summary is intentionally content-free and labels overlapping phase durations.
func Summary(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "task %.2fs", r.WallMS/1000)
	for _, name := range []string{"subagent_batch", "provider_attempt", "retry_wait", "tool", "permission", "snapshot_prepare", "snapshot_finish", "transcript_save", "recovery_copy", "compaction", "ui_refresh"} {
		if t, ok := r.Totals[name]; ok {
			fmt.Fprintf(&b, " · %s %.2fs", name, t.DurationMS/1000)
		}
	}
	return b.String() + " (phase times inclusive; may overlap)"
}

// Call separates compaction and main requests that share a model-step number.
func Call(ctx context.Context, id int) context.Context {
	s, _ := ctx.Value(key{}).(scope)
	if !s.on() {
		return ctx
	}
	s.call = id
	return context.WithValue(ctx, key{}, s)
}

func Worker(ctx context.Context, id int) context.Context {
	s, _ := ctx.Value(key{}).(scope)
	if !s.on() {
		return ctx
	}
	s.worker = id
	return context.WithValue(ctx, key{}, s)
}

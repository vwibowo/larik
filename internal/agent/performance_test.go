package agent

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"larik-rook/internal/provider"
	"larik-rook/internal/telemetry"
)

type performanceProvider struct {
	fake
	send      func(context.Context, func(string)) (*provider.Response, error)
	calls     int
	delegated bool
}

func (p *performanceProvider) Send(ctx context.Context, _ provider.Request, text func(string)) (*provider.Response, error) {
	p.calls++
	return p.send(ctx, text)
}
func (p *performanceProvider) Delegating() bool { return p.delegated }
func connectionError() error {
	return &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset")}
}
func TestConnectionRetriesAreFinite(t *testing.T) {
	p := &performanceProvider{send: func(context.Context, func(string)) (*provider.Response, error) { return nil, connectionError() }}
	a, sleeps := newAgent(t, p)
	a.Cfg.ConnectionMaxRetries = 2
	_, e := a.Submit(context.Background(), "task")
	if e == nil || p.calls != 3 || *sleeps != 2 {
		t.Fatalf("calls=%d sleeps=%d err=%v", p.calls, *sleeps, e)
	}
}
func TestNoReplayOfPartialOrDelegatedResponses(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		t.Run(map[bool]string{false: "partial", true: "delegated"}[delegated], func(t *testing.T) {
			p := &performanceProvider{delegated: delegated, send: func(_ context.Context, text func(string)) (*provider.Response, error) {
				if !delegated {
					text("partial reply")
				}
				return nil, connectionError()
			}}
			a, _ := newAgent(t, p)
			_, e := a.Submit(context.Background(), "task")
			if p.calls != 1 {
				t.Fatal("replayed an unsafe prompt")
			}
			if !delegated && !errors.Is(e, ErrPartialResponse) {
				t.Fatal(e)
			}
		})
	}
}
func TestRequestAndTaskDeadlines(t *testing.T) {
	for _, task := range []bool{false, true} {
		t.Run(map[bool]string{false: "request", true: "task"}[task], func(t *testing.T) {
			t.Parallel()
			p := &performanceProvider{send: func(ctx context.Context, _ func(string)) (*provider.Response, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}}
			a, _ := newAgent(t, p)
			a.Cfg.StreamIdleTimeoutS = 0
			if task {
				a.Cfg.RequestTimeoutS = 10
				a.Cfg.TaskTimeoutS = 1
			} else {
				a.Cfg.RequestTimeoutS = 1
			}
			start := time.Now()
			_, e := a.Submit(context.Background(), "task")
			want := ErrRequestTimeout
			if task {
				want = context.DeadlineExceeded
			}
			if !errors.Is(e, want) || time.Since(start) > 3*time.Second || p.calls != 1 {
				t.Fatalf("calls=%d err=%v", p.calls, e)
			}
		})
	}
}
func TestStreamIdleAndNonTextActivity(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle", true: "heartbeat"}[active], func(t *testing.T) {
			t.Parallel()
			p := &performanceProvider{send: func(ctx context.Context, _ func(string)) (*provider.Response, error) {
				end := time.NewTimer(1400 * time.Millisecond)
				defer end.Stop()
				tick := time.NewTicker(40 * time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-end.C:
						return &provider.Response{Reply: "ok"}, nil
					case <-tick.C:
						if active {
							provider.Activity(ctx)
						}
					}
				}
			}}
			a, _ := newAgent(t, p)
			a.Cfg.RequestTimeoutS = 5
			a.Cfg.StreamIdleTimeoutS = 1
			_, e := a.Submit(context.Background(), "task")
			if active && e != nil {
				t.Fatal(e)
			}
			if !active && !errors.Is(e, ErrStreamIdle) {
				t.Fatal(e)
			}
		})
	}
}
func TestRetryBudgetIncludesSubsequentAttempt(t *testing.T) {
	p := &performanceProvider{}
	p.send = func(ctx context.Context, _ func(string)) (*provider.Response, error) {
		if p.calls == 1 {
			return nil, connectionError()
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	a, _ := newAgent(t, p)
	a.Cfg.RequestTimeoutS = 0
	a.Cfg.StreamIdleTimeoutS = 0
	a.Cfg.RetryTimeoutS = 1
	start := time.Now()
	_, e := a.Submit(context.Background(), "task")
	if !errors.Is(e, ErrRetryBudget) || p.calls != 2 || time.Since(start) > 3*time.Second {
		t.Fatalf("calls=%d err=%v", p.calls, e)
	}
}
func TestRetryAfterIsHonoredWithinBudget(t *testing.T) {
	p := &performanceProvider{}
	p.send = func(context.Context, func(string)) (*provider.Response, error) {
		if p.calls == 1 {
			return nil, &provider.Error{Status: 429, RetryAfter: 2 * time.Second}
		}
		return &provider.Response{Reply: "ok"}, nil
	}
	a, _ := newAgent(t, p)
	var waits []time.Duration
	a.Sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, e := a.Submit(context.Background(), "task"); e != nil || len(waits) != 1 || waits[0] < 2*time.Second {
		t.Fatalf("waits %v err %v", waits, e)
	}
	p.calls = 0
	a.Cfg.RetryTimeoutS = 1
	if _, e := a.Submit(context.Background(), "task"); !errors.Is(e, ErrRetryBudget) || p.calls != 1 {
		t.Fatal("ignored retry elapsed budget")
	}
}

type cancellableSnapshot struct {
	started chan struct{}
	finish  atomic.Bool
}

func (s *cancellableSnapshot) CheckpointContext(ctx context.Context, _ string) (string, error) {
	close(s.started)
	<-ctx.Done()
	return "", ctx.Err()
}
func (s *cancellableSnapshot) FinishContext(context.Context, string) error {
	s.finish.Store(true)
	return nil
}
func TestCancelledTaskJoinsCancelledCheckpoint(t *testing.T) {
	p := &performanceProvider{send: func(ctx context.Context, _ func(string)) (*provider.Response, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	a, _ := newAgent(t, p)
	snap := &cancellableSnapshot{started: make(chan struct{})}
	a.Snap = snap
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, e := a.Submit(ctx, "task"); done <- e }()
	<-snap.started
	start := time.Now()
	cancel()
	select {
	case e := <-done:
		if !errors.Is(e, context.Canceled) || snap.finish.Load() {
			t.Fatal("bad cancelled checkpoint lifecycle")
		}
		if time.Since(start) > time.Second {
			t.Fatal("slow cancellation")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("checkpoint did not cancel")
	}
}
func TestTimingReportContainsNoPayload(t *testing.T) {
	a, _ := newAgent(t, &fake{script: []*provider.Response{{Reply: "secret-answer"}}})
	a.Cfg.DebugTimings = true
	var report telemetry.Report
	a.Ev.Timing = func(r telemetry.Report) { report = r }
	if _, e := a.Submit(context.Background(), "secret-user-prompt"); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(a.Sess.Dir, "timings.json"))
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(b), "secret-") || len(report.Events) == 0 || report.WallMS <= 0 {
		t.Fatal("invalid or payload-bearing report")
	}
	info, _ := os.Stat(filepath.Join(a.Sess.Dir, "timings.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatal("timing report is not private")
	}
	if report.Totals["provider_attempt"].Count != 1 {
		t.Fatal("missing attempt attribution")
	}
}
func TestDisabledDiagnosticsDoNotWrite(t *testing.T) {
	a, _ := newAgent(t, &fake{script: []*provider.Response{{Reply: "ok"}}})
	a.Cfg.DebugTimings = false
	_, _ = a.Submit(context.Background(), "task")
	if _, e := os.Stat(filepath.Join(a.Sess.Dir, "timings.json")); !os.IsNotExist(e) {
		t.Fatal("timings written while disabled")
	}
}

func TestFailedEarlyCompactionHasCooldown(t *testing.T) {
	p := &summarizer{summary: &provider.Response{Reply: ""}, fake: fake{script: []*provider.Response{{Reply: "ok"}}}}
	a, _ := newAgent(t, p)
	longHistory(a, 60)
	a.Cfg.Compaction.Enabled = true
	a.Sess.Meta.Turn = 10
	if changed, e := a.compact(context.Background(), "threshold"); e == nil || changed || p.summaries != 1 {
		t.Fatal("expected summary failure")
	}
	for _, turn := range []int{11, 12} {
		a.Sess.Meta.Turn = turn
		if _, e := a.compact(context.Background(), "threshold"); e != nil {
			t.Fatal(e)
		}
	}
	if p.summaries != 1 {
		t.Fatal("repeated unchanged failed compaction")
	}
	a.Sess.Meta.Turn = 13
	_, _ = a.compact(context.Background(), "threshold")
	if p.summaries != 2 {
		t.Fatal("cooldown never allowed retry")
	}
	// An actual overflow must not be blocked by the threshold cooldown.
	a.Sess.Meta.Turn = 14
	_, _ = a.compact(context.Background(), "overflow")
	if p.summaries != 3 {
		t.Fatal("cooldown blocked necessary overflow recovery")
	}
}

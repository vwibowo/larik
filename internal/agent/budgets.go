package agent

import (
	"context"
	"errors"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"

	"larik-rook/internal/provider"
	"larik-rook/internal/telemetry"
)

var (
	ErrRequestTimeout  error = deadlineError("model request exceeded request_timeout_s")
	ErrStreamIdle      error = deadlineError("model stream exceeded stream_idle_timeout_s without activity")
	ErrRetryBudget     error = deadlineError("model retry elapsed budget exhausted (retry_timeout_s)")
	ErrPartialResponse       = errors.New("model connection failed after a partial response; it was not automatically replayed")
)

// attemptContext watches network liveness, not only visible text. The watchdog
// exits and is joined when Send returns. Providers must honor context cancellation.
func (a *Agent) attemptContext(parent context.Context) (context.Context, func(), func(), func()) {
	ctx, cancel := context.WithCancelCause(parent)
	var deadline *time.Timer
	if a.Cfg.RequestTimeoutS > 0 && !a.delegating() {
		deadline = time.AfterFunc(time.Duration(a.Cfg.RequestTimeoutS)*time.Second, func() { cancel(ErrRequestTimeout) })
	}
	start := time.Now()
	var last atomic.Int64
	last.Store(0)
	var firstEvent, firstText sync.Once
	activity := func() {
		last.Store(time.Since(start).Nanoseconds())

	}
	text := func() {
		activity()
		firstText.Do(func() { telemetry.Record(ctx, "first_text", start, time.Since(start), 0, nil) })
	}
	ctx = provider.WithActivity(ctx, activity)
	ctx = provider.WithEvents(ctx, func() {
		firstEvent.Do(func() { telemetry.Record(ctx, "first_event", start, time.Since(start), 0, nil) })
	})
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { activity(); telemetry.Record(ctx, "first_byte", start, time.Since(start), 0, nil) }})
	done := make(chan struct{})
	if a.Cfg.StreamIdleTimeoutS > 0 && !a.delegating() {
		idle := time.Duration(a.Cfg.StreamIdleTimeoutS) * time.Second
		go func() {
			defer close(done)
			timer := time.NewTimer(idle)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
					remaining := idle - (time.Since(start) - time.Duration(last.Load()))
					if remaining <= 0 {
						cancel(ErrStreamIdle)
						return
					}
					timer.Reset(remaining)
				}
			}
		}()
	} else {
		close(done)
	}
	stop := func() {
		if deadline != nil {
			deadline.Stop()
		}
		cancel(context.Canceled)
		<-done
	}
	return ctx, stop, activity, text
}

type deadlineError string

func (e deadlineError) Error() string        { return string(e) }
func (e deadlineError) Is(target error) bool { return target == context.DeadlineExceeded }

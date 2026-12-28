package agent

import (
	"context"
	"fmt"
	"time"

	"larik/internal/compaction"
	"larik/internal/telemetry"
)

// Stage contains only lifecycle metadata; never provider reasoning or payloads.
type Stage struct {
	Name        string
	TaskStarted time.Time
	Started     time.Time
	Attempt     int
	Trace       context.Context
}

func (a *Agent) stage(name string, attempt int) {
	if a.Ev.Stage != nil {
		a.mu.Lock()
		started, ctx := a.taskStarted, a.taskContext
		a.mu.Unlock()
		a.Ev.Stage(Stage{Name: name, TaskStarted: started, Started: time.Now(), Attempt: attempt, Trace: ctx})
	}
}

func (a *Agent) timed(ctx context.Context, phase string, fn func() error) error {
	done := telemetry.Start(ctx, phase)
	e := fn()
	done(e)
	return e
}
func (a *Agent) checkEdits(ctx context.Context) (bool, string) {
	done := telemetry.Start(ctx, "transcript_check")
	ok, note := a.Sess.AdoptEdit()
	if ok {
		a.Sess.Meta.LastContext = compaction.Estimate(a.Sess.Items)
		a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = "estimated", a.Sess.Meta.Turn
	}
	done(nil)
	return ok, note
}
func (a *Agent) beginTask(ctx context.Context, text string) (context.Context, func(error)) {
	a.mu.Lock()
	a.taskStarted = time.Now()
	a.callSeq = 0
	a.subagentStarted = 0
	a.mu.Unlock()
	cancel := func() {}
	if a.Cfg.TaskTimeoutS > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(a.Cfg.TaskTimeoutS)*time.Second)
	}
	taskID := fmt.Sprintf("%d-%d", time.Now().UnixMilli(), a.Sess.Meta.Turn+1)
	var rec *telemetry.Recorder
	if a.Cfg.DebugTimings {
		rec = telemetry.New(taskID)
		ctx = telemetry.With(ctx, rec)
	}
	ctx = a.openTrace(ctx, taskID, text)
	started := time.Now()
	taskDone := telemetry.Start(ctx, "task")
	return ctx, func(err error) {
		cancel()
		taskDone(err)
		a.closeTrace(started, a.traceReply, err)
		a.traceReply = ""
		if rec != nil {
			report := rec.Report()
			if e := telemetry.Save(a.Sess.Dir, report); e != nil {
				a.notice("could not save task timings")
			}
			if a.Ev.Timing != nil {
				a.Ev.Timing(report)
			}
		}
	}
}

// explainedError preserves cancellation/budget identity while keeping raw API
// bodies out of the user-facing message.
type explainedError struct {
	message string
	cause   error
}

func (e *explainedError) Error() string { return e.message }
func (e *explainedError) Unwrap() error { return e.cause }

type callPurposeKey struct{}

func (a *Agent) callStage(ctx context.Context, name string, attempt int) {
	if purpose, _ := ctx.Value(callPurposeKey{}).(string); purpose == "compaction" {
		if name == "retrying" {
			name = "retrying_compaction"
		} else {
			name = "compacting"
		}
	}
	a.stage(name, attempt)
}

func (a *Agent) waitSnapshot(ctx context.Context) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	g := a.gate
	if g == nil {
		return nil
	}
	select {
	case <-g:
		return nil
	default:
	}
	a.gateWaited.Store(true)
	a.stage("preparing_undo", 0)
	done := telemetry.Start(ctx, "snapshot_wait")
	defer func() { done(err) }()
	select {
	case <-g:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

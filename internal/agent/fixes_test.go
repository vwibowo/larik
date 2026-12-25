package agent

import (
	"context"
	"errors"
	"strings"
	"testing"

	"larik/internal/provider"
)

// lateFinish returns a complete response only once its attempt has been cancelled (the request timeout).
type lateFinish struct{ fake }

func (f *lateFinish) Send(ctx context.Context, r provider.Request, t func(string)) (*provider.Response, error) {
	<-ctx.Done()
	return f.fake.Send(ctx, r, t)
}

func TestFinishedResponseSurvivesAttemptCancellation(t *testing.T) {
	f := &lateFinish{fake{script: []*provider.Response{{Reply: "done"}}}}
	a, _ := newAgent(t, f)
	a.Cfg.RequestTimeoutS = 1
	a.Cfg.StreamIdleTimeoutS = 0
	resp, err := a.call(context.Background(), provider.Request{}, nil)
	if err != nil || resp == nil || resp.Reply != "done" {
		t.Fatalf("resp %+v err %v", resp, err)
	}
}

// stuckSnap's checkpoint runs until it is cancelled, or fails on its own when fail is set.
type stuckSnap struct{ fail error }

func (s *stuckSnap) CheckpointContext(ctx context.Context, _ string) (string, error) {
	if s.fail != nil {
		return "", s.fail
	}
	<-ctx.Done()
	return "", errors.New("snapshot cancelled: " + context.Cause(ctx).Error())
}
func (s *stuckSnap) FinishContext(context.Context, string) error { return nil }

func TestCheckpointStoppedByQuickReplyIsSilent(t *testing.T) {
	a, _ := newAgent(t, &fake{script: []*provider.Response{{Reply: "hi"}}})
	a.Snap = &stuckSnap{}
	var notices []string
	a.Ev.Notice = func(s string) { notices = append(notices, s) }
	if _, err := a.Submit(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	for _, n := range notices {
		if strings.Contains(n, "undo") {
			t.Fatalf("unexpected notice %q", n)
		}
	}
}

// afterCheckpoint answers once the turn's checkpoint has ended, as a model
// slower than the checkpoint does.
type afterCheckpoint struct {
	fake
	a *Agent
}

func (f *afterCheckpoint) Send(ctx context.Context, r provider.Request, t func(string)) (*provider.Response, error) {
	<-f.a.gate
	return f.fake.Send(ctx, r, t)
}

func TestCheckpointFailureIsStillReported(t *testing.T) {
	// A model answering at once may end the turn before the checkpoint
	// starts, which is stopped quietly then (above): this one answers after.
	f := &afterCheckpoint{fake: fake{script: []*provider.Response{{Reply: "hi"}}}}
	a, _ := newAgent(t, f)
	f.a = a
	a.Snap = &stuckSnap{fail: errors.New("disk full")}
	var notices []string
	a.Ev.Notice = func(s string) { notices = append(notices, s) }
	if _, err := a.Submit(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(notices, "\n"); !strings.Contains(got, "undo is not available for this turn: disk full") {
		t.Fatalf("notices %q", got)
	}
}

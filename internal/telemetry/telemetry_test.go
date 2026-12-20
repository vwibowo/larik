package telemetry

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestBoundedAndContentFree(t *testing.T) {
	r := New("test")
	ctx := Scope(Call(With(context.Background(), r), 3), 7, 2)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Go(func() {
			for j := 0; j < 400; j++ {
				Record(ctx, "tool", time.Now(), time.Millisecond, 1, nil)
				Record(ctx, "secret-payload", time.Now(), 0, 0, nil)
			}
		})
	}
	wg.Wait()
	report := r.Report()
	if len(report.Events) != MaxEvents || report.Dropped != 1600-MaxEvents || report.Totals["tool"].Count != 1600 || len(report.Totals) != 1 {
		t.Fatal("unbounded or incorrectly filtered report")
	}
	event := report.Events[0]
	if event.Call != 3 || event.Step != 7 || event.Attempt != 2 {
		t.Fatal("lost request identity")
	}
	report.Events[0].Phase = "changed"
	if r.Report().Events[0].Phase != "tool" {
		t.Fatal("report shared mutable event storage")
	}
}
func TestDisabledContextIsCheap(t *testing.T) {
	ctx := context.Background()
	if Enabled(ctx) {
		t.Fatal("unexpected recorder")
	}
	Start(ctx, "tool")(nil)
	Record(ctx, "task", time.Now(), 0, 0, nil)
}

func TestWorkerIdentityDoesNotReplaceTaskCallScope(t *testing.T) {
	r := New("task")
	ctx := Worker(Scope(Call(With(context.Background(), r), 4), 2, 3), 7)
	Record(ctx, "subagent_file", time.Now(), time.Millisecond, 0, nil)
	ev := r.Report().Events[0]
	if ev.Worker != 7 || ev.Call != 4 || ev.Step != 2 || ev.Attempt != 3 {
		t.Fatal("worker identity lost or corrupted request scope")
	}
}

package agent

import (
	"context"
	"larik/internal/permission"
	"testing"
	"time"
)

func TestReadOnlyTransitionStopsTasksAndAllowsLaterTasks(t *testing.T) {
	a, _, _ := setup(t, permission.ModeBuild)
	started := make(chan struct{})
	stopped := make(chan struct{})
	_, e := a.StartBackground("writer", func(ctx context.Context, _ func(Event)) (string, bool) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return "cancelled", true
	})
	if e != nil {
		t.Fatal(e)
	}
	<-started
	a.SetMode(permission.ModePlan)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("writer survived mode transition")
	}
	a.SetMode(permission.ModeBuild)
	done := make(chan struct{})
	a.ReserveTaskIDs([]string{"bg-20"})
	id, e := a.StartBackground("next", func(ctx context.Context, _ func(Event)) (string, bool) {
		if ctx.Err() != nil {
			return "cancelled", true
		}
		close(done)
		return "ok", false
	})
	if e != nil {
		t.Fatal(e)
	}
	if id != "bg-21" {
		t.Fatalf("retained ID reused: %s", id)
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("mode transition killed future task supervision")
	}
	a.StopAllBackground()
}

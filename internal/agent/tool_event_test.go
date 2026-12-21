package agent

import (
	"context"
	"encoding/json"
	"testing"

	"larik-rook/internal/provider"
)

func TestNativeToolEventsHaveCorrelatedOutcomes(t *testing.T) {
	for _, tc := range []struct{ command, state string }{{"printf ok", "completed"}, {"printf problem; exit 7", "failed"}, {"sleep 30", "interrupted"}} {
		t.Run(tc.state, func(t *testing.T) {
			f := &fake{script: []*provider.Response{{Items: []provider.Item{json.RawMessage(`{"role":"assistant"}`)}, Calls: []provider.Call{{ID: "call-1", Name: "bash", Arguments: `{"command":"` + tc.command + `","description":"test command"}`}}}, {Reply: "done"}}}
			a, _ := newAgent(t, f)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var events []provider.ToolEvent
			a.Ev.ToolEvent = func(e provider.ToolEvent) {
				events = append(events, e)
				if tc.state == "interrupted" && e.State == "running" {
					cancel()
				}
			}
			_, _ = a.Submit(ctx, "run")
			if len(events) != 2 {
				t.Fatalf("events: %+v", events)
			}
			start, end := events[0], events[1]
			if start.ID != "call-1" || start.ID != end.ID || start.State != "running" || end.State != tc.state || start.Command != tc.command || start.At.IsZero() || end.At.Before(start.At) {
				t.Fatalf("bad events: %+v", events)
			}
		})
	}
}

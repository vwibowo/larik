package agent

import (
	"larik/internal/llm"
	"testing"
)

func permissionEvents(evs []Event) []Event {
	var out []Event
	for _, e := range evs {
		if e.Kind == EvPermission {
			out = append(out, e)
		}
	}
	return out
}

func lastToolResult(t *testing.T, a *Agent) llm.Block {
	t.Helper()
	a.mu.Lock()
	msgs := append([]llm.Message(nil), a.messages...)
	a.mu.Unlock()
	for i := len(msgs) - 1; i >= 0; i-- {
		for _, b := range msgs[i].Blocks {
			if b.Type == llm.BlockToolResult {
				return b
			}
		}
	}
	t.Fatal("no tool result")
	return llm.Block{}
}

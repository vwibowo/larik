package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"larik/internal/llm"
	"larik/internal/tools"
)

type ContextTool struct{}

func (ContextTool) ReadOnly() bool { return true }
func (ContextTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "context", Description: "Inspect the editable context path and usage, or request compaction after this tool batch.", Schema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["status","reload","compact"]}},"required":["action"]}`)}
}
func (ContextTool) Run(ctx context.Context, _ *tools.Env, input json.RawMessage) tools.Result {
	a, _, ok := FromContext(ctx)
	if !ok {
		return tools.Result{Content: "no agent context", IsError: true}
	}
	var in struct {
		Action string `json:"action"`
	}
	if json.Unmarshal(input, &in) != nil {
		return tools.Result{Content: "invalid context arguments", IsError: true}
	}
	if in.Action == "compact" {
		a.compactRequested.Store(true)
		return tools.Result{Content: "Compaction queued after this tool batch."}
	}
	if in.Action == "reload" {
		return tools.Result{Content: "Context reload queued after this batch; CLI runtimes apply it between outer turns."}
	}
	if in.Action != "status" {
		return tools.Result{Content: "unknown context action", IsError: true}
	}
	m := a.ContextMap()
	return tools.Result{Content: fmt.Sprintf("Active context: %s\nPrivate scratch: %s.scratch\nContext: %d / %d tokens (estimates until measured).", a.ContextPath(), a.SessionPath(), m.Tokens, m.Window)}
}

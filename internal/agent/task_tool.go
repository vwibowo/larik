package agent

import (
	"context"
	"encoding/json"
	"larik/internal/llm"
	"larik/internal/tools"
)

// TaskTool is the model contract; application composition supplies supervision.
type TaskTool struct{}

func (TaskTool) ReadOnly() bool { return true }
func (TaskTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: "task", Description: "Spawn research or isolated build agents. List, wait or cancel tasks. Review a completed writer diff before integration using its review hash.", Schema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["spawn","list","wait","cancel","diff","integrate"]},"prompt":{"type":"string"},"kind":{"type":"string","enum":["research","build"]},"model":{"type":"string"},"id":{"type":"string"},"review":{"type":"string"}},"required":["action"]}`)}
}
func (TaskTool) Run(ctx context.Context, env *tools.Env, input json.RawMessage) tools.Result {
	a, _, ok := FromContext(ctx)
	if !ok || a.opts.TaskControl == nil {
		return tools.Result{Content: "task supervisor unavailable", IsError: true}
	}
	return a.opts.TaskControl.Run(ctx, env, input)
}

func (TaskTool) ReadOnlyFor(input json.RawMessage) bool {
	var in struct{ Action, Kind string }
	if json.Unmarshal(input, &in) != nil {
		return false
	}
	return in.Action != "integrate" && !(in.Action == "spawn" && in.Kind == "build")
}

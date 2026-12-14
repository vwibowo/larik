package agent

import (
	"context"
	"encoding/json"

	"larik/internal/llm"
	"larik/internal/tools"
)

// resultOf returns the tool result for id in the last request.
func resultOf(fp *fakeProvider, id string) llm.Block {
	for _, m := range fp.requests[len(fp.requests)-1].Messages {
		for _, b := range m.Blocks {
			if b.Type == llm.BlockToolResult && b.ID == id {
				return b
			}
		}
	}
	return llm.Block{}
}

// netTool stands for a network tool: not read-only, so plan mode asks for it.
type netTool struct{ name string }

func (netTool) ReadOnly() bool { return false }
func (n netTool) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: n.name, Description: "Reach the web", Schema: json.RawMessage(`{"type":"object"}`)}
}
func (netTool) Run(context.Context, *tools.Env, json.RawMessage) tools.Result {
	return tools.Result{Content: "fetched"}
}

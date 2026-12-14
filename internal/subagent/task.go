package subagent

import (
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/tools"
)

// ToolName is the name the model uses to delegate (see Control).
const ToolName = "task"

// DefaultMaxTurns caps a subagent whose settings set no max_turns.
const DefaultMaxTurns = 100

// Resolver turns a model spec ("provider/model" or a routing role) into a
// provider.
type Resolver func(spec string) (llm.Provider, string, error)

// SystemPrompt is the system prompt of a subagent of def: its own prompt,
// the footer on reporting back, then shared, the context it shares with
// the main agent.
func SystemPrompt(def Definition, shared string) string {
	return def.Prompt + "\n\n" + footer + "\n\n" + shared
}

// Tools is what a subagent of def may use of parent: the parent's
// registry filtered by the definition, minus delegation (no nesting).
// `larik bench --as` uses it to run a task the way that role would.
func Tools(parent *tools.Registry, def Definition) *tools.Registry {
	allowed := func(name string) bool {
		// The task list is the main agent's, shown to the user; a child
		// reports back in its final message instead. Memory is the main
		// agent's too: a child has no memory section in its prompt.
		return name != ToolName && name != tools.TodoToolName && name != permission.MemoryTool &&
			name != permission.ExitPlanTool && name != permission.AskUserTool && def.toolAllowed(name)
	}
	var out []tools.Tool
	for _, spec := range parent.Specs() {
		if !allowed(spec.Name) {
			continue
		}
		// Added below, when the child may use any deferred tool.
		if spec.Name == tools.ToolSearchName || spec.Name == tools.CallToolName {
			continue
		}
		if tl, ok := parent.Get(spec.Name); ok {
			out = append(out, tl)
		}
	}
	// Deferred tools follow the definition too; with any
	// allowed, the child gets tool_search and call_tool over just those.
	var deferred []tools.Tool
	for _, tl := range parent.Deferred() {
		if allowed(tl.Spec().Name) {
			deferred = append(deferred, tl)
		}
	}
	return tools.NewRegistry(out...).Defer(deferred...)
}

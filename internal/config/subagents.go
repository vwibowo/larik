package config

import "fmt"

// SubagentSettings controls opt-in native, read-only analysis workers. MaxTasks
// is a per-user-task limit across all batches, not a new allowance per tool call.
type SubagentSettings struct {
	Enabled         bool `json:"enabled"`
	MaxParallel     int  `json:"max_parallel"`
	MaxTasks        int  `json:"max_tasks"`
	MaxTurns        int  `json:"max_turns"`
	TimeoutS        int  `json:"timeout_s"`
	MaxOutputTokens int  `json:"max_output_tokens"`
}

func DefaultSubagents() SubagentSettings {
	return SubagentSettings{MaxParallel: 2, MaxTasks: 4, MaxTurns: 6, TimeoutS: 120, MaxOutputTokens: 2000}
}
func (s SubagentSettings) Validate() error {
	for _, v := range []struct {
		name        string
		n, min, max int
	}{{"max_parallel", s.MaxParallel, 1, 4}, {"max_tasks", s.MaxTasks, 1, 8}, {"max_turns", s.MaxTurns, 1, 12}, {"timeout_s", s.TimeoutS, 1, 600}, {"max_output_tokens", s.MaxOutputTokens, 1, 8192}} {
		if v.n < v.min || v.n > v.max {
			return fmt.Errorf("subagents.%s must be between %d and %d", v.name, v.min, v.max)
		}
	}
	return nil
}
func init() {
	Fields = append(Fields,
		Field{Path: "subagents.enabled", Section: "Read-only subagents", Label: "Parallel read-only subagents", Help: "Opt-in extra model requests using the active native API model. Workers have scoped file readers only: no shell, edits, MCP or nested agents. Not available with delegated ACP/Claude agents. Adds usage/cost.", Kind: "bool", Effect: NextTask},
		Field{Path: "subagents.max_parallel", Section: "Read-only subagents", Label: "Concurrent workers", Help: "1–4 workers at once. Start with 2; higher concurrency may increase rate limits and cost.", Example: "2", Kind: "positive", Effect: NextTask},
		Field{Path: "subagents.max_tasks", Section: "Read-only subagents", Label: "Workers per user task", Help: "1–8 workers total across every batch in one task. Prevents unbounded fan-out; workers cannot delegate recursively.", Example: "4", Kind: "positive", Effect: NextTask},
		Field{Path: "subagents.max_turns", Section: "Read-only subagents", Label: "Model calls per worker", Help: "1–12 logical model calls per worker, including a reserved final findings-only call (1 means no file inspection). Existing retry limits also apply; each worker has a separate context.", Example: "6", Kind: "positive", Effect: NextTask},
		Field{Path: "subagents.timeout_s", Section: "Read-only subagents", Label: "Batch deadline (seconds)", Help: "1–600 seconds including queue wait, requests, retries and file inspection. Parent task cancellation stops and joins all workers.", Example: "120", Kind: "positive", Effect: NextTask},
		Field{Path: "subagents.max_output_tokens", Section: "Read-only subagents", Label: "Worker output token cap", Help: "1–8192 output tokens per request where the provider supports it. ChatGPT plan requests do not accept this cap; time and call limits still apply.", Example: "2000", Kind: "positive", Effect: NextTask},
	)
}

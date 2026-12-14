package agent

import (
	"context"
	"encoding/json"
	"larik/internal/llm"
	"larik/internal/session"
	"larik/internal/tools"
)

// LanguageServices is implemented by the optional LSP adapter. The loop does
// not construct servers or depend on their concrete process manager.
type LanguageServices interface {
	Enabled() bool
	Diagnostics(context.Context, string) string
	Touch(string)
}

// ToolExecutor is the execution boundary after schema and policy checks.
type ToolExecutor interface {
	Execute(context.Context, tools.Tool, *tools.Env, json.RawMessage) tools.Result
}
type localExecutor struct{}

func (localExecutor) Execute(ctx context.Context, t tools.Tool, env *tools.Env, input json.RawMessage) tools.Result {
	return t.Run(ctx, env, input)
}

// Transcript is append-only persistence. Active memory replacements are events,
// so the agent never needs filesystem access to rewrite an audit transcript.
type Transcript interface {
	FilePath() string
	SessionID() string
	AppendMessage(llm.Message, *llm.Usage) error
	AppendUsage(string, llm.Usage) error
	AppendSubagentUsage(string, llm.Usage) error
	AppendCompaction(string, ...session.CompactionStats) error
	AppendContext([]llm.Message) error
	AppendDecision(session.Decision) error
	AppendTask() error
	SaveCodeState(map[string]json.RawMessage, session.CodeStateChange) error
	Close() error
}

package agent

import (
	"context"
	"fmt"
	"larik/internal/llm"
	"larik/internal/session"
	"strings"
)

// The CLI owns its inner requests. A separate, tool-free outer invocation
// provides /compact without pretending to control native in-turn compaction.
func (a *Agent) compactRuntime(ctx context.Context, emit func(Event), trigger string) error {
	if err := a.checkBudget(emit); err != nil {
		return err
	}
	a.mu.Lock()
	messages := append([]llm.Message(nil), a.messages...)
	runtime := a.opts.Runtime
	model := a.opts.Model
	a.mu.Unlock()
	if len(messages) == 0 {
		return fmt.Errorf("nothing to compact")
	}
	transcript := renderTranscript(messages)
	var b strings.Builder
	for _, u := range transcript {
		b.WriteString(u.text)
		b.WriteString("\n")
	}
	stream, err := runtime.Run(ctx, llm.AgentRuntimeRequest{Model: model, Workspace: a.Cwd(), System: compactionPrompt, Messages: []llm.Message{llm.UserText(b.String())}, MaxTurns: 1})
	if err != nil {
		return err
	}
	summary := ""
	for e := range stream {
		if e.Err != nil {
			return e.Err
		}
		if e.Tool != nil {
			select {
			case e.Tool.Result <- llm.Block{Type: llm.BlockToolResult, ID: e.Tool.Call.ID, IsError: true, Content: "summarization has no tools"}:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if e.Assistant != nil {
			summary = e.Assistant.Text()
		}
		if e.Usage != nil {
			a.recordUsage(model, *e.Usage, emit)
			if a.opts.Session != nil {
				a.saveFailed(a.opts.Session.AppendUsage(model, *e.Usage))
			}
		}
	}
	summary = extractSummary(summary)
	if strings.TrimSpace(summary) == "" {
		return fmt.Errorf("empty CLI summary")
	}
	a.mu.Lock()
	a.messages = []llm.Message{session.CompactionMessage(summary, a.SessionPath())}
	rebuilt := append([]llm.Message(nil), a.messages...)
	a.lastContext = 0
	a.editable = contextSnapshot{}
	a.compactions++
	a.mu.Unlock()
	if a.opts.Session != nil {
		a.saveFailed(a.opts.Session.AppendCompaction(summary))
		a.saveFailed(a.opts.Session.AppendContext(rebuilt))
	}
	emit(Event{Kind: EvCompacted, Summary: summary, Compaction: &CompactionInfo{Trigger: trigger}})
	return nil
}

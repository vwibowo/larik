package agent

import (
	"fmt"
	"time"

	"larik/internal/llm"
)

func (a *Agent) runtimeMeter(results []llm.Block) string {
	s := a.Stats()
	a.mu.Lock()
	projected := max(s.ContextTokens, a.prefixEstimateLocked()+a.messageEstimateLocked()) + estimateMessages([]llm.Message{{Role: llm.RoleUser, Blocks: results}})
	a.mu.Unlock()
	info, known := llm.Known(a.Model())
	cost := "unknown"
	if known && (info.InputPrice > 0 || info.OutputPrice > 0 || info.CacheRead > 0 || info.CacheWrite > 0) {
		cost = fmt.Sprintf("%.6f", s.CostUSD)
	}
	return fmt.Sprintf("\n<runtime-meter mode=%s context_estimate=%d window=%d window_estimated=%t input=%d output=%d cached=%d cost_usd=%s elapsed_s=%d tasks=%d/>", a.opts.Perms.Mode(), projected, s.ContextWindow, !known, s.Total.Input, s.Total.Output, s.Total.CacheRead, cost, int(time.Since(a.started).Seconds()), a.RunningBackground())
}

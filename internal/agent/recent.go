package agent

import "larik/internal/llm"

// recentCut keeps complete call/result exchanges, with a bounded token budget.
func recentCut(messages []llm.Message, budget int) int {
	if len(messages) < 3 || budget <= 0 {
		return len(messages)
	}
	pending := map[string]bool{}
	cuts := map[int]bool{}
	for i, m := range messages {
		if len(pending) == 0 && (i == 0 || len(m.Blocks) == 0 || m.Blocks[0].Type != llm.BlockToolResult) {
			cuts[i] = true
		}
		for _, b := range m.Blocks {
			if b.Type == llm.BlockToolUse {
				pending[b.ID] = true
			}
			if b.Type == llm.BlockToolResult {
				delete(pending, b.ID)
			}
		}
	}
	total := 0
	cut := len(messages)
	for i := len(messages) - 1; i > 0; i-- {
		total += estimateMessages(messages[i : i+1])
		if total > budget {
			break
		}
		if cuts[i] {
			cut = i
		}
	}
	return cut
}

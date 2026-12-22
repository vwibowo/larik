package tui

import (
	"fmt"
	"time"

	"larik-rook/internal/agent"
)

type stageMsg agent.Stage

func stageLabel(name string) string {
	switch name {
	case "starting":
		return "starting task"
	case "retrying_compaction":
		return "retrying context compaction"
	case "preparing_undo":
		return "preparing undo"
	case "finalizing_undo":
		return "finalizing undo"
	case "waiting_provider":
		return "waiting for provider"
	case "receiving_response":
		return "receiving response"
	case "running_subagents":
		return "running read-only subagents"
	case "inspecting_workspace":
		return "inspecting workspace (read-only)"
	case "running_command":
		return "running command"
	case "awaiting_permission":
		return "waiting for your approval"
	case "retrying":
		return "waiting to retry"
	case "compacting":
		return "compacting context"
	case "saving":
		return "saving transcript"
	}
	return "working"
}
func elapsed(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%.1fm", d.Minutes())
}

package tui

import (
	"larik/internal/agent"
	"larik/internal/permission"
)

type permissionChoice struct {
	label    string
	rule     string
	note     string
	keys     []string
	reply    agent.PermissionReply
	feedback bool
}

func (m *model) permissionChoices() []permissionChoice {
	if m.perm != nil && m.perm.ToolName == permission.ExitPlanTool {
		return []permissionChoice{
			{label: "Yes, and accept edits", note: "edit project files without asking; commands still ask", keys: []string{"1", "y"}, reply: agent.PermissionReply{Allow: true, Mode: permission.ModeAcceptEdits}},
			{label: "Yes, but ask before each edit", keys: []string{"2"}, reply: agent.PermissionReply{Allow: true, Mode: permission.ModeDefault}},
			{label: "No, keep planning", note: "tell larik what to change", keys: []string{"3", "n"}, feedback: true},
		}
	}
	choices := []permissionChoice{{label: "Yes", keys: []string{"1", "y"}, reply: agent.PermissionReply{Allow: true}}}
	if m.perm != nil && m.perm.SuggestedRule != "" {
		choices = append(choices, permissionChoice{label: "Yes, and don't ask again for ", rule: m.perm.SuggestedRule, note: "save to private project settings", keys: []string{"2", "a"}, reply: agent.PermissionReply{Allow: true, Always: true}})
	}
	noKeys := []string{"3", "n"}
	if m.perm == nil || m.perm.SuggestedRule == "" {
		noKeys = []string{"2", "n"}
	}
	choices = append(choices, permissionChoice{label: "No, tell larik what to do instead", keys: noKeys, feedback: true})
	return choices
}

func (m *model) permissionChoiceIndex(key string) int {
	for i, choice := range m.permissionChoices() {
		for _, k := range choice.keys {
			if key == k {
				return i
			}
		}
	}
	return -1
}

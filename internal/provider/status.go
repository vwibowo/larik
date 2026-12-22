package provider

import "strings"

// RuntimeInfo contains only display-safe categories and selected request settings.
// Capture it between tasks; never inspect a mutable provider from a rendering goroutine.
// It deliberately excludes clients, endpoints, headers, credentials and request extras.
type RuntimeInfo struct {
	Model, Effort, EffortSource, Auth, Permission string
	// AgentPermissionMode is the delegated agent's own permission mode when its arguments set one (Claude Code's
	// --permission-mode or --dangerously-skip-permissions); "" when unset. "bypassPermissions" means no request
	// ever reaches Permission.
	AgentPermissionMode string
	// Policy is "rook" when the delegated agent follows larik-rook's own shell policy; Permission is then what
	// that resolves to ("allow" with the sandbox off, "ask" for what the agent's own sandbox does not cover).
	Policy string
	// AgentSandboxed: the agent runs its shell commands in its own sandbox (the "rook" policy with the sandbox on).
	AgentSandboxed bool
	// Reported is the model the delegated agent says it is using, when it differs from what was asked for by
	// alias; refreshed between tasks with ReportedModel.
	Reported                 string
	Delegated, ModelOverride bool
}

// Bypassed says the delegated agent runs every tool without asking, whatever Permission says.
func (r RuntimeInfo) Bypassed() bool { return r.AgentPermissionMode == "bypassPermissions" }

// ReportedModel is the model a delegated agent says it is using ("" when it has not said or cannot).
func ReportedModel(p Provider) string {
	if r, ok := p.(interface{ ReportedModel() string }); ok {
		return r.ReportedModel()
	}
	return ""
}

// claudePermissionMode reads the permission mode extra Claude Code arguments set. The last flag wins, as in the CLI.
func claudePermissionMode(args []string) string {
	mode := ""
	for i, a := range args {
		switch {
		case a == "--dangerously-skip-permissions":
			mode = "bypassPermissions"
		case a == "--permission-mode" && i+1 < len(args):
			mode = args[i+1]
		case strings.HasPrefix(a, "--permission-mode="):
			mode = strings.TrimPrefix(a, "--permission-mode=")
		}
	}
	if mode == "default" || mode == "manual" {
		return ""
	}
	return mode
}

// DescribeRuntime reports requested settings, not a promise that a remote model honors them.
func DescribeRuntime(p Provider) RuntimeInfo {
	r := RuntimeInfo{Auth: "unknown", EffortSource: "not managed by this adapter"}
	var extra map[string]any
	switch p := p.(type) {
	case *Responses:
		r.Model, r.Effort, extra = p.Model, p.ReasoningEffort, p.Extra
		r.Auth = "API key"
		if p.Plan {
			r.Auth = "ChatGPT"
		}
		r.EffortSource = "reasoning.effort"
		if v, ok := extra["reasoning"]; ok {
			r.Effort, r.EffortSource = "custom", "request_extra.reasoning"
			if m, ok := v.(map[string]any); ok {
				r.Effort = "default"
				if v, exists := m["effort"]; exists {
					r.Effort = effortValue(v)
				}
			} else if v == nil {
				r.Effort = "default"
			}
		}
	case *Completions:
		r.Model, r.Effort, extra = p.Model, p.ReasoningEffort, p.Extra
		r.Auth, r.EffortSource = "API key", "reasoning_effort"
		if v, ok := extra["reasoning_effort"]; ok {
			r.Effort, r.EffortSource = effortValue(v), "request_extra.reasoning_effort"
			if v == nil {
				r.Effort = "default"
			}
		}
	case *Anthropic:
		r.Model, extra, r.Auth = p.Model, p.Extra, "API key"
		if _, ok := extra["thinking"]; ok {
			r.EffortSource = "custom thinking in request_extra (not generic reasoning_effort)"
		}
	case *ACP:
		r.Model, r.Permission, r.Delegated, r.Auth = p.Model, p.Permission, true, "agent-managed"
	case *ClaudeCode:
		r.Model, r.Permission, r.Delegated, r.Auth = p.Model, p.Permission, true, "agent-managed"
		r.AgentPermissionMode = claudePermissionMode(p.Args)
		if p.Permission == "rook" {
			r.Policy, r.Permission = "rook", "allow"
			if p.Sandbox {
				r.Permission, r.AgentSandboxed = "ask", true
				if r.AgentPermissionMode == "" {
					r.AgentPermissionMode = "acceptEdits"
				}
			}
		}
	}
	r.Reported = ReportedModel(p)
	if extra != nil {
		if v, ok := extra["model"]; ok {
			r.Model, r.ModelOverride = "custom", true
			if s, ok := v.(string); ok && s != "" {
				r.Model = s
			}
		}
	}
	if r.Effort == "" && (r.EffortSource == "reasoning.effort" || r.EffortSource == "reasoning_effort") {
		r.Effort = "default"
	}
	if d, ok := p.(Delegating); ok && d.Delegating() && !r.Delegated {
		r.Delegated, r.Auth, r.Permission = true, "agent-managed", "unknown"
	}
	if r.Delegated {
		r.EffortSource = "agent-managed"
		// The adapters deny requests unless explicitly configured to ask or allow.
		if r.Permission != "ask" && r.Permission != "allow" && r.Permission != "unknown" {
			r.Permission = "deny"
		}
	}
	return r
}

func effortValue(v any) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return "custom"
}

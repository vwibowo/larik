package provider

import (
	"encoding/json"
	"testing"
)

func TestRuntimeEffortMatchesRequestPrecedence(t *testing.T) {
	tests := []struct {
		name                  string
		p                     Provider
		effort, source, model string
		override, delegated   bool
	}{
		{name: "responses", p: &Responses{Model: "m", ReasoningEffort: "high"}, effort: "high", source: "reasoning.effort", model: "m"},
		{name: "default", p: &Responses{Model: "m"}, effort: "default", source: "reasoning.effort", model: "m"},
		{name: "responses override", p: &Responses{ReasoningEffort: "high", Extra: map[string]any{"reasoning": map[string]any{"effort": "low"}}}, effort: "low", source: "request_extra.reasoning"},
		{name: "top-level replacement", p: &Responses{ReasoningEffort: "high", Extra: map[string]any{"reasoning": map[string]any{"summary": "auto"}}}, effort: "default", source: "request_extra.reasoning"},
		{name: "null", p: &Responses{ReasoningEffort: "high", Extra: map[string]any{"reasoning": nil}}, effort: "default", source: "request_extra.reasoning"},
		{name: "custom", p: &Responses{ReasoningEffort: "high", Extra: map[string]any{"reasoning": 42}}, effort: "custom", source: "request_extra.reasoning"},
		{name: "completions", p: &Completions{ReasoningEffort: "medium"}, effort: "medium", source: "reasoning_effort"},
		{name: "completions override", p: &Completions{ReasoningEffort: "high", Extra: map[string]any{"reasoning_effort": "low"}}, effort: "low", source: "request_extra.reasoning_effort"},
		{name: "messages", p: &Anthropic{Model: "m"}, source: "not managed by this adapter", model: "m"},
		{name: "messages thinking", p: &Anthropic{Extra: map[string]any{"thinking": map[string]any{"type": "enabled"}}}, source: "custom thinking in request_extra (not generic reasoning_effort)"},
		{name: "model override", p: &Responses{Model: "selected", Extra: map[string]any{"model": "wire"}}, effort: "default", source: "reasoning.effort", model: "wire", override: true},
		{name: "delegated", p: &ClaudeCode{Model: "sonnet", Permission: "ask"}, source: "agent-managed", model: "sonnet", delegated: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := DescribeRuntime(tt.p)
			if got.Effort != tt.effort || got.EffortSource != tt.source || got.Model != tt.model || got.ModelOverride != tt.override || got.Delegated != tt.delegated {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestRuntimeAuthAndEffectiveDelegatedPermission(t *testing.T) {
	if got := DescribeRuntime(&Responses{Plan: true}); got.Auth != "ChatGPT" {
		t.Fatal(got)
	}
	for _, perm := range []string{"", "ask", "allow", "deny"} {
		want := perm
		if want == "" {
			want = "deny"
		}
		for _, p := range []Provider{&ACP{Permission: perm}, &ClaudeCode{Permission: perm}} {
			got := DescribeRuntime(p)
			if got.Permission != want || got.Auth != "agent-managed" || got.Effort != "" {
				t.Fatalf("%q: %+v", perm, got)
			}
		}
	}
}

// The descriptor follows the same top-level replacement semantics as real request
// construction. These are local JSON checks; they do not contact any endpoint.
func TestRuntimeEffortAgreesWithWireBody(t *testing.T) {
	for _, extra := range []map[string]any{
		nil,
		{"reasoning": map[string]any{"effort": "low"}, "reasoning_effort": "low"},
		{"reasoning": map[string]any{"summary": "auto"}, "reasoning_effort": nil},
	} {
		response := &Responses{Model: "m", ReasoningEffort: "high", Extra: extra}
		completion := &Completions{Model: "m", ReasoningEffort: "high", Extra: extra}
		for _, p := range []Provider{response, completion} {
			var raw []byte
			var err error
			switch p := p.(type) {
			case *Responses:
				raw, err = p.body(Request{})
			case *Completions:
				raw, err = p.body(Request{})
			}
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err = json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			want := "default"
			switch p.(type) {
			case *Responses:
				if reasoning, ok := body["reasoning"].(map[string]any); ok {
					if effort, ok := reasoning["effort"].(string); ok {
						want = effort
					}
				}
			case *Completions:
				if effort, ok := body["reasoning_effort"].(string); ok {
					want = effort
				}
			}
			if got := DescribeRuntime(p).Effort; got != want {
				t.Fatalf("descriptor %q, wire %s", got, raw)
			}
		}
	}
}

func TestClaudePermissionModeFromArgs(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"--dangerously-skip-permissions"}, "bypassPermissions"},
		{[]string{"--permission-mode", "acceptEdits"}, "acceptEdits"},
		{[]string{"--permission-mode=bypassPermissions"}, "bypassPermissions"},
		{[]string{"--permission-mode", "default"}, ""},
		{[]string{"--allow-dangerously-skip-permissions"}, ""}, // only makes the mode available
	} {
		r := DescribeRuntime(&ClaudeCode{Permission: "ask", Args: c.args})
		if r.AgentPermissionMode != c.want || r.Permission != "ask" || r.Bypassed() != (c.want == "bypassPermissions") {
			t.Fatalf("%v: %+v", c.args, r)
		}
	}
}

func TestClaudeRookPolicyRuntime(t *testing.T) {
	r := DescribeRuntime(&ClaudeCode{Permission: "rook"})
	if r.Policy != "rook" || r.Permission != "allow" || r.AgentSandboxed {
		t.Fatalf("%+v", r)
	}
	r = DescribeRuntime(&ClaudeCode{Permission: "rook", Sandbox: true})
	if r.Policy != "rook" || r.Permission != "ask" || !r.AgentSandboxed || r.AgentPermissionMode != "acceptEdits" {
		t.Fatalf("%+v", r)
	}
	if r := DescribeRuntime(&ClaudeCode{Permission: "ask", Args: []string{"--permission-mode", "manual"}}); r.AgentPermissionMode != "" {
		t.Fatalf("manual is the default mode: %+v", r)
	}
}

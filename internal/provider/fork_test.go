package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReadOnlyForkKeepsRunningProviderAndDoesNotMutateParent(t *testing.T) {
	limit := 1000
	p := NewCompletions("https://gateway.example/v1", "synthetic", "running-model")
	p.MaxOutputTokens = &limit
	p.ReasoningEffort = "high"
	p.Extra = map[string]any{"temperature": json.Number("0.2")}
	fork, e := ForkReadOnly(p, 2000)
	if e != nil {
		t.Fatal(e)
	}
	child := fork.(*Completions)
	if child == p || child.Model != "running-model" || child.ReasoningEffort != "high" || *child.MaxOutputTokens != 1000 || child.MaxOutputTokens == p.MaxOutputTokens {
		t.Fatal("fork changed runtime selection or shares mutable limit")
	}
	child.Extra["temperature"] = 0.9
	if p.Extra["temperature"] != json.Number("0.2") {
		t.Fatal("worker changed parent options")
	}
}
func TestReadOnlyForkRejectsOverridesAndDelegation(t *testing.T) {
	for _, key := range []string{"tools", "tool_choice", "mcp_servers", "stream", "model", "instructions", "input", "messages", "system", "max_output_tokens", "future_unknown_option"} {
		p := NewResponses("https://example.com", "synthetic", "m")
		p.Extra = map[string]any{key: map[string]any{}}
		if _, e := ForkReadOnly(p, 2000); e == nil {
			t.Errorf("accepted worker capability override %s", key)
		}
	}
	for _, p := range []Provider{&ACP{}, &ClaudeCode{}} {
		if _, e := ForkReadOnly(p, 2000); e == nil {
			t.Fatal("forked an external agent")
		}
	}
}
func TestReadOnlyOutputCapAndPlanCompatibility(t *testing.T) {
	for _, p := range []Provider{NewResponses("https://example.com", "synthetic", "m"), NewCompletions("https://example.com", "synthetic", "m"), NewAnthropic("https://example.com", "synthetic", "m")} {
		c, e := ForkReadOnly(p, 500)
		if e != nil {
			t.Fatal(e)
		}
		switch p := c.(type) {
		case *Responses:
			if *p.MaxOutputTokens != 500 {
				t.Fatal("missing cap")
			}
		case *Completions:
			if *p.MaxOutputTokens != 500 {
				t.Fatal("missing cap")
			}
		case *Anthropic:
			if p.MaxTokens != 500 {
				t.Fatal("missing cap")
			}
		}
	}
	p := NewResponses("https://example.com", "synthetic", "m")
	p.Plan = true
	c, e := ForkReadOnly(p, 500)
	if e != nil {
		t.Fatal(e)
	}
	body, e := c.(*Responses).body(Request{})
	if e != nil || strings.Contains(string(body), "max_output_tokens") {
		t.Fatal("plan compatibility lost")
	}
	if _, e := ForkReadOnly(p, 0); e == nil {
		t.Fatal("invalid cap accepted")
	}
}

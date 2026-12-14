package agent

import (
	"larik/internal/llm"
	"testing"
)

func TestEditableContextValidation(t *testing.T) {
	call := llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockToolUse, ID: "one", Input: []byte(`{}`)}}}
	result := llm.Message{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockToolResult, ID: "one", Content: "ok"}}}
	if err := validateContext([]llm.Message{call, result}, nil); err != nil {
		t.Fatal(err)
	}
	if err := validateContext([]llm.Message{call}, nil); err == nil {
		t.Fatal("missing result accepted")
	}
	if err := validateContext([]llm.Message{result}, nil); err == nil {
		t.Fatal("orphan accepted")
	}
	opaque := llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockThinking, Signature: "signed"}}}
	if err := validateContext([]llm.Message{opaque}, nil); err == nil {
		t.Fatal("forged provider block accepted")
	}
}

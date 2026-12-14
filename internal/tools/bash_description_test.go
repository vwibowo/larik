package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestBashSpecAsksForDescription(t *testing.T) {
	var s struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal((Bash{}).Spec().Schema, &s); err != nil {
		t.Fatal(err)
	}
	if s.Properties["description"].Type != "string" {
		t.Fatalf("description property: %+v", s.Properties)
	}
	if strings.Join(s.Required, ",") != "command,description" {
		t.Fatalf("required = %v", s.Required)
	}
	if strings.Contains((Bash{}).Spec().Description, "truncated to") {
		t.Fatalf("stale output text: %s", (Bash{}).Spec().Description)
	}
}

func TestBashRunsWithoutDescription(t *testing.T) {
	input := json.RawMessage(`{"command":"echo hi"}`)
	if err := (Bash{}).ValidateInput(input); err != nil {
		t.Fatalf("a call without a description was refused: %v", err)
	}
	if err := (Bash{}).ValidateInput(json.RawMessage(`{"description":"say hi"}`)); err == nil {
		t.Fatal("a call without a command passed validation")
	}
	if err := (Bash{}).ValidateInput(json.RawMessage(`{"command":"echo hi","description":7}`)); err == nil {
		t.Fatal("a non-string description passed validation")
	}
	env := NewEnv(t.TempDir())
	for _, in := range []string{`{"command":"echo hi"}`, `{"command":"echo hi","description":"Print a greeting"}`} {
		res := (Bash{}).Run(context.Background(), env, json.RawMessage(in))
		if res.IsError || strings.TrimSpace(res.Content) != "hi" {
			t.Fatalf("%s: %+v", in, res)
		}
	}
}

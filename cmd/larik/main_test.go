package main

import (
	"strings"
	"testing"
)

func TestPromptTemplateHasNoUnfilledPlaceholders(t *testing.T) {
	out := strings.NewReplacer("{transcript_path}", "/s/transcript.json", "{workdir}", "/w", "{os}", osName()).Replace(promptTmpl)
	if i := strings.Index(out, "{"); i >= 0 {
		t.Fatalf("an unfilled placeholder: %q", out[i:min(len(out), i+30)])
	}
	for _, want := range []string{"/s/transcript.json", "work in /w on " + osName(), "[harness]", "before your next call"} {
		if !strings.Contains(out, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

func TestPromptEncouragesScopedDelegationOnlyWhenAvailable(t *testing.T) {
	for _, want := range []string{"subagents only when listed", "independent analysis", "narrow question", "relevant paths", "skip trivial or dependent work", "command execution with the coordinator", "Verify worker findings", "partial_output"} {
		if !strings.Contains(promptTmpl, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
}

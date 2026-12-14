package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
)

func TestBashCallShowsDescription(t *testing.T) {
	described := []byte(`{"command":"go test ./internal/tools/...","description":"Run the tools package tests"}`)
	if got := toolTitle("bash", described, nil); got != "bash(Run the tools package tests)" {
		t.Fatalf("title with a description = %q", got)
	}
	plain := []byte(`{"command":"go test ./..."}`)
	if got := toolTitle("bash", plain, nil); got != "bash(go test ./...)" {
		t.Fatalf("title without a description = %q", got)
	}

	m := testModel(t)
	m.width = 100
	card := ansi.Strip(m.renderToolCard(agent.Event{Kind: agent.EvToolEnd, ToolName: "bash", Input: described, Output: "ok"}))
	lines := strings.Split(card, "\n")
	if len(lines) < 2 || !strings.Contains(lines[0], "Run the tools package tests") || strings.TrimSpace(lines[1]) != "$ go test ./internal/tools/..." {
		t.Fatalf("card with a description:\n%s", card)
	}
	card = ansi.Strip(m.renderToolCard(agent.Event{Kind: agent.EvToolEnd, ToolName: "bash", Input: plain, Output: "ok"}))
	if !strings.Contains(card, "go test ./...") || strings.Contains(card, "$ ") {
		t.Fatalf("card without a description:\n%s", card)
	}
}

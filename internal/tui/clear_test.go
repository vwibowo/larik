package tui

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
)

func TestClearStartsFreshChatAndResetsDisplay(t *testing.T) {
	m, _, _ := newTestModel(t)
	old := m.ag.Sess
	old.Items = []provider.Item{m.ag.Prov.User("old conversation")}
	old.Meta.Turn, old.Meta.CostUSD = 8, 2
	m.add(kUser, "old prompt")
	emitTool(m, "old-tool", "running", "old tool", "")
	emitTool(m, "old-tool", "completed", "", "old result")
	m.stream.WriteString("uncommitted old text")
	m.layout()
	m.messages = &messageSelection{block: m.blocks[len(m.blocks)-1], menu: true}
	m.activateMessageAction("review")
	m.statusPane = &m.vp
	m.taskStarted, m.stageStarted, m.lastActivity = time.Now(), time.Now(), time.Now()
	m.outcome, m.outcomeMsg = "done", "old outcome"
	next, err := session.Open(filepath.Join(t.TempDir(), "new"))
	if err != nil {
		t.Fatal(err)
	}
	originalProvider, originalTitle := m.ag.Prov, m.opt.Title
	m.opt.NewSession = func() error { m.ag.Rebind(next, "new prompt", nil); return nil }
	m.command("/clear")
	m.layout()
	if m.ag.Sess != next || next == old || len(next.Items) != 0 || m.ag.Prov != originalProvider || m.opt.Title != originalTitle {
		t.Fatal("not a fresh conversation on same provider")
	}
	if len(old.Items) != 1 || old.Meta.Turn != 8 {
		t.Fatal("old conversation was destroyed")
	}
	if m.messageReview != nil || m.messages != nil || m.statusPane != nil || m.toolsPane != nil || m.stream.Len() != 0 || !m.taskStarted.IsZero() || m.outcome != "" {
		t.Fatal("old chat UI leaked into fresh session")
	}
	if len(m.blocks) != 1 || !strings.Contains(m.blocks[0].text, "new chat") || strings.Contains(m.fixed, "old prompt") || m.meta.SessionID != next.Meta.SessionID {
		t.Fatal("old transcript or meter remained visible")
	}
}
func TestClearCompletionAndHelp(t *testing.T) {
	m, _, _ := newTestModel(t)
	called := 0
	m.opt.NewSession = func() error { called++; return nil }
	typeText(m, "/cl")
	if m.sug == nil || len(m.sug.items) != 1 || m.sug.items[0].insert != "/clear" || !m.sug.items[0].run {
		t.Fatalf("completion: %+v", m.sug)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if called != 1 || m.ta.Value() != "" {
		t.Fatal("no-argument clear completion did not execute")
	}
	m.command("/help")
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "/clear") {
		t.Fatal("clear missing from help")
	}
}
func TestClearGuardsAndFailurePreserveSession(t *testing.T) {
	for _, scenario := range []string{"running", "shell", "permission", "failure", "arguments", "unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			m, _, _ := newTestModel(t)
			old := m.ag.Sess
			m.add(kUser, "keep this conversation")
			m.stream.WriteString("keep stream")
			called := 0
			m.opt.NewSession = func() error { called++; return errors.New("synthetic failure") }
			command := "/clear"
			switch scenario {
			case "running":
				m.running = true
			case "shell":
				m.bang = true
			case "permission":
				m.permPick = &picker{}
			case "arguments":
				command = "/clear extra"
			case "unavailable":
				m.opt.NewSession = nil
			}
			m.command(command)
			wantCalls := 0
			if scenario == "failure" {
				wantCalls = 1
			}
			if called != wantCalls || m.ag.Sess != old || m.blocks[1].text != "keep this conversation" || m.stream.String() != "keep stream" {
				t.Fatal("failed or blocked clear altered chat")
			}
			if scenario == "running" {
				m.ta.SetValue("/clear")
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				if m.ta.Value() != "/clear" || called != 0 {
					t.Fatal("busy submit lost queued command or switched session")
				}
			}
		})
	}
}

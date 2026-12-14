package tui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"larik/internal/agent"
	"larik/internal/llm"
	"larik/internal/textutil"
)

// lineOf is the conversation line holding want.
func lineOf(t *testing.T, m *model, want string) int {
	t.Helper()
	for i, l := range m.convLines {
		if strings.Contains(plain(l), want) {
			return i
		}
	}
	t.Fatalf("no line holds %q:\n%s", want, plain(strings.Join(m.convLines, "\n")))
	return 0
}

func conversation(m *model) string { return plain(strings.Join(m.convLines, "\n")) }

func TestClickExpandsACardInPlace(t *testing.T) {
	m := testModel(t)
	out := ""
	for i := range 30 {
		out += "row" + string(rune('A'+i%26)) + "\n"
	}
	m.Update(m.printToolCard(bashEnd("b1", `{"command":"seq 30"}`, out+"the-end"))())
	for range 40 {
		m.appendOutput("later output")
	}
	m.View()
	m.view.SetYOffset(0)
	if !strings.Contains(conversation(m), "(click to expand)") || strings.Contains(conversation(m), "the-end") {
		t.Fatalf("collapsed card:\n%s", conversation(m))
	}
	click := tea.MouseClickMsg{Button: tea.MouseLeft, Y: lineOf(t, m, "Bash(seq 30)")}
	m.Update(click)
	if !strings.Contains(conversation(m), "the-end") || m.view.YOffset() != 0 {
		t.Fatalf("expanded card at offset %d:\n%s", m.view.YOffset(), conversation(m))
	}
	m.Update(click)
	if strings.Contains(conversation(m), "the-end") {
		t.Fatalf("a second click should collapse:\n%s", conversation(m))
	}
}

func TestExpandAllOpensGroups(t *testing.T) {
	m := testModel(t)
	m.handleEvent(bashEnd("b1", `{"command":"ls","description":"List files"}`, "alpha.go"))
	m.handleEvent(bashEnd("b2", `{"command":"pwd","description":"Show folder"}`, "/somewhere"))
	m.Update(m.flushGroup()())
	if got := conversation(m); !strings.Contains(got, "Ran 2 commands") || strings.Contains(got, "alpha.go") {
		t.Fatalf("collapsed run:\n%s", got)
	}
	m.toggleExpand()
	if got := conversation(m); !strings.Contains(got, "alpha.go") || !strings.Contains(got, "/somewhere") {
		t.Fatalf("expanded run should show each call:\n%s", got)
	}
}

func TestEditCardNumbersItsLines(t *testing.T) {
	m := testModel(t)
	old := strings.Repeat("x\n", 11) + "return now\n}\n"
	e := agent.Event{Kind: agent.EvToolEnd, ToolName: "edit", Input: json.RawMessage(`{"path":"clock.go"}`),
		Display: "- return now\n+ return now.UTC()", Hunks: textutil.Hunks(old, strings.Replace(old, "return now", "return now.UTC()", 1))}
	got := plain(m.renderToolCard(e))
	for _, want := range []string{"Update(clock.go)", "Added 1 line, removed 1 line", "12 - return now", "12 + return now.UTC()", "13   }"} {
		if !strings.Contains(got, want) {
			t.Errorf("card lacks %q:\n%s", want, got)
		}
	}
}

func TestTurnEndsWithAFooter(t *testing.T) {
	m := testModel(t)
	m.turnStart = time.Now().Add(-42 * time.Second)
	got := plain(printed(m.handleEvent(agent.Event{Kind: agent.EvDone, StopReason: "end_turn"})))
	if !strings.Contains(got, "✻ Worked for 42s · "+time.Now().Format("15:04")) {
		t.Fatalf("footer: %q", got)
	}
}

func TestResumeShowsCardsAndFooters(t *testing.T) {
	m := testModel(t)
	at := time.Date(2026, 1, 2, 14, 30, 0, 0, time.Local)
	use := func(id, name, input string) llm.Block {
		return llm.Block{Type: llm.BlockToolUse, ID: id, Name: name, Input: json.RawMessage(input)}
	}
	res := func(id, out string) llm.Block {
		return llm.Block{Type: llm.BlockToolResult, ID: id, Content: out}
	}
	m.opts.History = []llm.Message{
		llm.UserText("fix it"),
		{Role: llm.RoleAssistant, Blocks: []llm.Block{
			use("1", "bash", `{"command":"ls","description":"List files"}`),
			use("2", "bash", `{"command":"pwd","description":"Show folder"}`),
			use("3", "edit", `{"path":"a.go","old_string":"old","new_string":"new"}`),
		}},
		{Role: llm.RoleUser, Blocks: []llm.Block{res("1", "a.go"), res("2", "/w"), res("3", "Edited a.go")}},
		{Role: llm.RoleAssistant, Blocks: []llm.Block{llm.TextBlock("Done.")}},
	}
	m.opts.HistoryTimes = []time.Time{at, at.Add(time.Second), at.Add(2 * time.Second), at.Add(42 * time.Second)}
	m.Update(m.printHistory("resumed")())
	got := conversation(m)
	at2 := 0
	for _, want := range []string{"> fix it", "Ran 2 commands", "Update(a.go)", "- old", "+ new", "Done.", "Worked for 42s · Jan 2", "resumed"} {
		i := strings.Index(got[at2:], want)
		if i < 0 {
			t.Fatalf("history lacks %q in order:\n%s", want, got)
		}
		at2 += i
	}
}

func TestResumeKeepsChangedFiles(t *testing.T) {
	m := testModel(t)
	m.opts.History = []llm.Message{
		llm.UserText("fix it"),
		{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockToolUse, ID: "1", Name: "bash", Input: json.RawMessage(`{"command":"fix","description":"Fix the clock"}`)}}},
		{Role: llm.RoleUser, Blocks: []llm.Block{{Type: llm.BlockToolResult, ID: "1", Content: "(no output)\n<runtime-meter mode=yolo/>",
			Changes: []textutil.FileChange{{Path: "clock.go", Hunks: textutil.Hunks("old", "new")}}}}},
	}
	m.Update(m.printHistory("resumed")())
	got := conversation(m)
	for _, want := range []string{"Bash(Fix the clock)", "Update(clock.go)", "Added 1 line, removed 1 line", "1 - old", "1 + new"} {
		if !strings.Contains(got, want) {
			t.Errorf("history lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "runtime-meter") {
		t.Errorf("history shows a note meant for the model:\n%s", got)
	}
}

func TestClickShowsAThought(t *testing.T) {
	m := testModel(t)
	msg := llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{
		{Type: llm.BlockThinking, Text: "first I will look", DurationMS: 2000},
		llm.TextBlock("Here goes."),
	}}
	for _, out := range m.assistantOutputs(msg, 0) {
		m.Update(out)
	}
	m.View()
	if got := conversation(m); !strings.Contains(got, "Thought for 2s · click to show") || strings.Contains(got, "first I will look") {
		t.Fatalf("collapsed:\n%s", got)
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: lineOf(t, m, "Here goes.")})
	if strings.Contains(conversation(m), "first I will look") {
		t.Fatal("clicking the reply should not open the thought")
	}
	click := tea.MouseClickMsg{Button: tea.MouseLeft, Y: lineOf(t, m, "Thought for 2s")}
	m.Update(click)
	if !strings.Contains(conversation(m), "first I will look") {
		t.Fatalf("a click should show the thought:\n%s", conversation(m))
	}
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: lineOf(t, m, "first I will look")})
	if strings.Contains(conversation(m), "first I will look") {
		t.Fatal("a second click should collapse it")
	}
}

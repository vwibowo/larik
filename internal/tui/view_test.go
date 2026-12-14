package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
	"larik/internal/config"
	"larik/internal/llm"
	"larik/internal/permission"
	"larik/internal/subagent"
	"larik/internal/tools"
)

func plain(s string) string { return ansi.Strip(s) }

func TestMarkdownRendererCacheReuseEvictionAndThemeReset(t *testing.T) {
	m := testModel(t)
	const markdown = "# Heading\n\nA short paragraph."
	first := m.renderMarkdownWidth(markdown, 80)
	if got := m.renderMarkdownWidth(markdown, 80); got != first {
		t.Fatalf("cached render changed output: got %q, want %q", got, first)
	}
	if len(m.markdownRenderers.byWidth) != 1 {
		t.Fatalf("same-width renders cached %d renderers, want 1", len(m.markdownRenderers.byWidth))
	}
	for _, width := range []int{90, 100, 110, 120} {
		m.renderMarkdownWidth(markdown, width)
	}
	if len(m.markdownRenderers.byWidth) != maxMarkdownRenderers {
		t.Fatalf("cache retained %d renderers, want limit %d", len(m.markdownRenderers.byWidth), maxMarkdownRenderers)
	}
	if _, ok := m.markdownRenderers.byWidth[74]; ok {
		t.Fatal("least recently used renderer was not evicted")
	}
	m.applyTheme(false)
	if len(m.markdownRenderers.byWidth) != 0 || len(m.markdownRenderers.widths) != 0 {
		t.Fatal("theme change should clear cached renderers")
	}
}

func TestConversationRenderCacheReusesWidthsAndStaysBounded(t *testing.T) {
	m := testModel(t)
	var renders int
	for i := 0; i < 3; i++ {
		m.appendConversationOutput(conversationOutput{
			text:       "initial",
			sourceSize: 7,
			render: func(_ *model, width int) string {
				renders++
				return fmt.Sprintf("rendered at %d", width)
			},
		})
	}
	m.rewrapConversationWidth(80)
	m.rewrapConversationWidth(90)
	renderCount := renders
	m.rewrapConversationWidth(80)
	if renders != renderCount {
		t.Fatalf("returning to cached width rendered again: got %d renders, want %d", renders, renderCount)
	}
	if m.renderedConversationBytes == 0 || m.renderedConversationBytes > maxConversationRenderCacheBytes {
		t.Fatalf("render cache uses %d bytes, want 1..%d", m.renderedConversationBytes, maxConversationRenderCacheBytes)
	}
	m.clearRenderedConversationOutputs()
	if m.renderedConversationBytes != 0 {
		t.Fatalf("cleared render cache retains %d bytes", m.renderedConversationBytes)
	}
	m.outputs = make([]conversationOutput, 2)
	largeA, largeB := strings.Repeat("a", maxConversationRenderCacheBytes*3/4), strings.Repeat("b", maxConversationRenderCacheBytes*3/4)
	m.cacheConversationOutput(&m.outputs[0], 80, largeA)
	m.cacheConversationOutput(&m.outputs[1], 80, largeB)
	if m.renderedConversationBytes != len(largeB) || len(m.outputs[0].rendered) != 0 {
		t.Fatalf("global cache budget did not evict its oldest entry: bytes=%d old=%d new=%d", m.renderedConversationBytes, len(m.outputs[0].rendered), len(m.outputs[1].rendered))
	}
}

func TestRestylingOutputInvalidatesItsCachedRender(t *testing.T) {
	m := testModel(t)
	selected := false
	out := conversationOutput{
		text:       "plain",
		sourceSize: len("plain"),
		render: func(_ *model, _ int) string {
			if selected {
				return "selected"
			}
			return "plain"
		},
	}
	m.outputs = []conversationOutput{out}
	m.convWidth = 80
	m.outputs[0].place(&m.convLines, m.convWidth)
	m.outputBytes = len("plain")
	m.outputs[0].renderAt(m, m.convWidth)
	selected = true
	m.restyleOutput(&m.outputs[0])
	if got := m.outputs[0].text; got != "selected" {
		t.Fatalf("restyle used stale cached output %q", got)
	}
}

func TestThemeChangeClearsConversationRenderCache(t *testing.T) {
	m := testModel(t)
	m.outputs = []conversationOutput{{text: "rendered", sourceSize: len("source")}}
	m.convWidth = m.currentConversationWidth()
	m.cacheConversationOutput(&m.outputs[0], m.convWidth, "cached rendering")
	if m.renderedConversationBytes == 0 {
		t.Fatal("test setup did not populate the render cache")
	}
	m.applyTheme(!m.isDark)
	if m.renderedConversationBytes != 0 || len(m.outputs[0].rendered) != 0 {
		t.Fatal("theme change retained rendered conversation output")
	}
}

func TestWrapLiveTailBoundsLargeStreamingResponses(t *testing.T) {
	short := "first line\nsecond line"
	if got, want := wrapLiveTail(short, 20, 5), wrap(short, 20); got != want {
		t.Fatalf("short stream = %q, want %q", got, want)
	}

	old := strings.Repeat("old line that should scroll away\n", 300)
	got := wrapLiveTail(old+"latest visible text", 20, 5)
	if !strings.Contains(got, "latest visible text") {
		t.Fatalf("tail lost latest text: %q", got)
	}
	if strings.Count(got, "old line") >= 300 {
		t.Fatalf("tail was not bounded: %q", got)
	}
	if lipgloss.Height(got) > 5 {
		t.Fatalf("tail has %d rows, want at most 5: %q", lipgloss.Height(got), got)
	}

	ansiText := "before \x1b[31mred\x1b[0m after"
	if got, want := wrapLiveTail(ansiText, 20, 5), wrap(ansiText, 20); got != want {
		t.Fatalf("ANSI stream should use the full-wrap path: %q, want %q", got, want)
	}
}

func TestLiveThinkingUsesBoundedTail(t *testing.T) {
	m := testModel(t)
	m.showThinking = true
	m.running = true
	m.width, m.height = 24, 20
	m.thinking.WriteString(strings.Repeat("old thought line\n", 300) + "latest thought")
	got := plain(m.liveView())
	if !strings.Contains(got, "latest thought") || strings.Count(got, "old thought line") >= 300 {
		t.Fatalf("thinking tail not bounded or latest text lost: %q", got)
	}
}

func TestSessionInfoSidebarTogglePersistsWhileTypingAndResponding(t *testing.T) {
	m := testModel(t)
	m.setWidth(120)
	m.height = 30
	m.Update(outputMsg("conversation remains visible"))
	panel := plain(m.sessionInfoView())
	for _, want := range []string{"Session", "MCP", "Skills", "LSP"} {
		if !strings.Contains(panel, want) {
			t.Errorf("session info panel lacks %q: %q", want, panel)
		}
	}

	m.input.SetValue("draft stays intact")
	m.Update(press(tea.KeyF2))
	if !m.showInfo || m.input.Value() != "draft stays intact" {
		t.Fatalf("F2 should show the sidebar without changing the draft: showInfo=%v input=%q", m.showInfo, m.input.Value())
	}
	view := plain(m.View().Content)
	if !strings.Contains(view, "F2 to hide") || !strings.Contains(view, "conversation remains visible") || !strings.Contains(view, "draft stays intact") {
		t.Fatalf("sidebar, conversation, and composer should all remain visible: %q", view)
	}

	m.running = true
	m.stream.WriteString("streaming response")
	if view = plain(m.View().Content); !strings.Contains(view, "F2 to hide") || !strings.Contains(view, "streaming response") {
		t.Fatalf("sidebar should remain visible during a response: %q", view)
	}
	m.Update(press(tea.KeyF2))
	if m.showInfo {
		t.Fatal("F2 should hide the sidebar during a response")
	}
}

func TestSessionSidebarShowsOnlyActiveItemsAndFitsItsColumn(t *testing.T) {
	m := testModel(t)
	m.usedSkills = map[string]bool{"graphify": true}
	for _, width := range []int{100, 160} {
		sidebarWidth := min(max(width/3, 30), 44)
		out := m.sessionSidebar(sidebarWidth, 24)
		lines := strings.Split(out, "\n")
		if len(lines) != 24 {
			t.Errorf("width %d: sidebar has %d rows, want 24", width, len(lines))
		}
		for _, l := range lines {
			if w := lipgloss.Width(l); w != sidebarWidth-1 {
				t.Errorf("width %d: row is %d columns, want %d: %q", width, w, sidebarWidth-1, plain(l))
			}
		}
		text := plain(out)
		for _, want := range []string{"MCP", "LSP", "Skills", "/graphify", "F2 to hide"} {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: sidebar lacks %q: %s", width, want, text)
			}
		}
		for _, unwanted := range []string{"Permission mode", "Model:", "available"} {
			if strings.Contains(text, unwanted) {
				t.Errorf("width %d: sidebar still shows %q: %s", width, unwanted, text)
			}
		}
	}
}

func TestInfoCommandTogglesSidebar(t *testing.T) {
	m := testModel(t)
	m.command("/info")
	if !m.showInfo {
		t.Fatal("/info should show session info")
	}
	m.command("/info")
	if m.showInfo {
		t.Fatal("/info should hide session info")
	}
}

func TestFooterDropsHintsWhenNarrow(t *testing.T) {
	m := testModel(t)
	m.stats = agent.UsageInfo{ContextWindow: 1000, ContextTokens: 310}
	m.agent.SetEffort(llm.EffortHigh)

	m.width = 120
	wide := plain(m.statusLine())
	for _, want := range []string{"build", "shift+tab", "◆ m ollama", "effort high"} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide footer lacks %q: %q", want, wide)
		}
	}

	m.width = 50
	narrow := plain(m.statusLine())
	if strings.Contains(narrow, "\n") || lipgloss.Width(narrow) > 50 {
		t.Errorf("narrow footer should drop hints and fit on one line: %q", narrow)
	}

	m.width = 74
	if got := plain(m.statusLine()); !strings.Contains(got, "ollama") {
		t.Errorf("footer at 74 columns should keep the provider: %q", got)
	}

	m.agent.Perms().SetMode(permission.ModeYolo)
	if !strings.Contains(plain(m.statusLine()), "⚠ yolo") {
		t.Error("yolo should show in the mode chip")
	}
}

// Context usage is available in /info and status hook input, not in the
// built-in footer, where the estimate is easy to misinterpret.
func TestFooterOmitsContextUsage(t *testing.T) {
	m := testModel(t)
	for _, width := range []int{50, 74, 120} {
		m.width = width
		for _, stats := range []agent.UsageInfo{
			{ContextWindow: 200_000},
			{ContextWindow: 1_000_000, ContextTokens: 62_300},
		} {
			m.stats = stats
			got := plain(m.statusLine())
			for _, unwanted := range []string{"ctx", "▰", "▱", "%", "62k/1M", "0/200k"} {
				if strings.Contains(got, unwanted) {
					t.Errorf("footer at width %d shows context %q: %q", width, unwanted, got)
				}
			}
		}
	}
}

// A window can turn out smaller than the provider ran with. Both /info and
// the status hook input cap the share so neither reports more than 100%.
func TestContextPercentIsCappedInInfoAndStatusPayload(t *testing.T) {
	m := testModel(t)
	m.width = 200
	m.showInfo = true
	m.stats = agent.UsageInfo{ContextWindow: 128_000, ContextTokens: 151_040, Total: llm.Usage{Input: 151_040, Output: 10}}
	if got := contextPercent(m.stats); got != 100 {
		t.Errorf("contextPercent = %d, want it capped at 100", got)
	}
	panes := map[string]string{"status hook": m.statusPayload()}
	for _, rows := range m.sessionSections(60, 0) {
		panes["sidebar"] += plain(strings.Join(rows, "\n"))
	}
	for name, got := range panes {
		bad, want := "118%", "100%"
		if name == "status hook" {
			bad, want = `"used_percentage":118`, `"used_percentage":100`
		}
		if strings.Contains(got, bad) {
			t.Errorf("%s reports an uncapped context share: %q", name, got)
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s does not report the capped share: %q", name, got)
		}
	}
	// Nothing to divide by: report nothing rather than a bogus share.
	m.stats = agent.UsageInfo{ContextTokens: 500}
	if got := contextPercent(m.stats); got != 0 {
		t.Errorf("contextPercent without a window = %d", got)
	}
}

// checkPromptBox checks the frame a prompt is drawn in: a blank row, a
// rounded top border as wide as the conversation, the text with a gutter on
// the left and a closed edge on the right of every line, a matching bottom
// border and a closing blank row. Every framed row is exactly as wide as the
// conversation, so the right edge lines up.
func checkPromptBox(t *testing.T, name, got string, width int) {
	t.Helper()
	lines := strings.Split(got, "\n")
	n := len(lines)
	if n < 3 {
		t.Fatalf("%s: too few rows for a prompt band: %q", name, got)
	}
	if lines[0] != "" || lines[n-1] != "" {
		t.Errorf("%s: a prompt should open and close on a blank row: %q", name, got)
	}
	for i := 1; i <= n-2; i++ {
		l := lines[i]
		if !strings.HasPrefix(l, "▌ ") {
			t.Errorf("%s: content line without a gutter: %q in %q", name, l, got)
		}
		if lipgloss.Width(l) != width {
			t.Errorf("%s: band row is %d columns, want %d: %q", name, lipgloss.Width(l), width, l)
		}
	}
}

// Your own messages sit on a band with a gutter on every line, wrapped ones
// included, so they are told apart from the model's replies.
func TestUserMessageGutterOnEveryLine(t *testing.T) {
	m := testModel(t)
	m.setWidth(40)
	m.convWidth = 40
	got := plain(m.renderUserMessage("this prompt is long enough that it has to wrap over several rows\nand it has a hard newline too"))
	if n := len(strings.Split(got, "\n")); n < 5 {
		t.Fatalf("expected a wrapped message, got %q", got)
	}
	checkPromptBox(t, "wrapped", got, 40)
}

// Awkward prompts still render as one gutter block: a word longer than the
// conversation is broken rather than left to overflow, and trailing blank
// lines don't add gutter rows of their own.
func TestUserMessageGutterHandlesLongWordsAndBlankEnds(t *testing.T) {
	m := testModel(t)
	m.setWidth(40)
	m.convWidth = 40
	for name, text := range map[string]string{
		"long word":       strings.Repeat("unbreakable", 12),
		"trailing blank":  "a short prompt\n\n\n",
		"empty":           "",
		"wide characters": strings.Repeat("日本語のプロンプト ", 6),
	} {
		got := plain(m.renderUserMessage(text))
		checkPromptBox(t, name, got, 40)
		lines := strings.Split(got, "\n")
		last := strings.TrimPrefix(lines[len(lines)-2], "▌ ")
		if text != "" && strings.TrimSpace(last) == "" {
			t.Errorf("%s: trailing blank lines shouldn't add gutter rows: %q", name, got)
		}
	}
}

// Redrawn history (resume, branch, rewind) shows your prompts as you typed
// them, without the <system-note> block Larik put in front of them.
func TestHistoryHidesSystemNotes(t *testing.T) {
	m := testModel(t)
	m.setWidth(60)
	m.convWidth = 60
	history := []llm.Message{
		{Role: llm.RoleUser, Blocks: []llm.Block{llm.TextBlock("<system-note>\nPlan mode is on: explore and plan.\n</system-note>\n\nis it the browser tools?")}},
		{Role: llm.RoleAssistant, Blocks: []llm.Block{llm.TextBlock("No.")}},
	}
	got := plain(m.renderHistory(history, "resumed", 60))
	if strings.Contains(got, "system-note") || strings.Contains(got, "Plan mode is on") {
		t.Errorf("history should hide the note Larik added: %q", got)
	}
	if !strings.Contains(got, "▌ is it the browser tools?") {
		t.Errorf("history should still show the prompt itself: %q", got)
	}
}

func TestSidebarShowsProjectUsageAndTurnMetrics(t *testing.T) {
	m := testModel(t)
	m.project = projectInfo{name: "larik-hardness", branch: "main", files: 1, added: 4, available: true}
	m.stats = agent.UsageInfo{Model: "claude-sonnet", Total: llm.Usage{Input: 1200, Output: 340}, CostUSD: 0.02, ContextTokens: 1500, ContextWindow: 10000, Compactions: 2, CompactionMeasurements: 2, CompactionSavedTokens: 25_000}
	m.turnStats = turnStats{ModelTime: 7 * time.Second, ToolTime: 3500 * time.Millisecond, TTFTTotal: 10 * time.Second, TTFTCount: 1, Steps: 2, Compactions: 1, CompactionMeasurements: 1, CompactionSavedTokens: 16_000}
	var rows []string
	for _, sec := range m.sessionSections(40, 12) {
		rows = append(rows, sec...)
	}
	got := plain(strings.Join(rows, "\n"))
	for _, want := range []string{"Project", "larik-hardness", "main", "1 file · +4/−0", "Usage", "Input / output", "Session cost", "Compactions", "2 · ~25k saved", "Turn stats", "Model time", "Tool time", "Avg TTFT", "Steps", "Compression", "1 · ~16k saved"} {
		if !strings.Contains(got, want) {
			t.Errorf("sidebar missing %q:\n%s", want, got)
		}
	}
	for _, row := range rows {
		if lipgloss.Width(row) > 40 || strings.Contains(row, "\n") {
			t.Errorf("sidebar row wraps or overflows: %q", plain(row))
		}
	}
}

func TestAgentsSectionShowsRunningModelsThenRouting(t *testing.T) {
	m := testModel(t)
	m.setWidth(120)
	m.height = 30

	// Idle: the routing a delegated task would take.
	m.opts.Config.Roles = map[string]string{"worker": "ollama/cheap"}
	m.opts.Config.RoleOptions = map[string]config.RoleOption{"worker": {Isolation: "worktree"}}
	m.opts.Config.Roles["compact"] = "nvidia-nim/nvidia/nemotron-3.5-lightning"
	idle := plain(m.sessionSidebar(44, 24))
	// "⎇" marks the worktree option; a spec too long for the column keeps
	// the model name, which is what tells the rows apart.
	for _, want := range []string{"Agents", "idle", "worker", "ollama/cheap", "⎇", "nemotron-3.5-lightning"} {
		if !strings.Contains(idle, want) {
			t.Errorf("idle sidebar lacks %q: %q", want, idle)
		}
	}
	if strings.Contains(idle, "nvidia-nim") {
		t.Errorf("a long spec should lose its provider prefix, not its model: %q", idle)
	}

	// Running: one row per subagent, naming the model it runs on.
	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "one", ToolName: "task",
		Input: []byte(`{"action":"spawn","prompt":"find UI"}`)})
	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "child", ToolName: "read",
		Agent: "research: find UI", Model: "haiku-4-5", Input: []byte(`{"path":"view.go"}`)})
	busy := plain(m.sessionSidebar(44, 24))
	for _, want := range []string{"1 running", "research: find UI", "haiku-4-5"} {
		if !strings.Contains(busy, want) {
			t.Errorf("busy sidebar lacks %q: %q", want, busy)
		}
	}
	if strings.Contains(busy, "ollama/cheap") {
		t.Errorf("running subagents should replace the routing list: %q", busy)
	}

	// A role that inherits runs on the main model, which is what to show.
	m.taskModels = nil
	if got := plain(m.sessionSidebar(44, 24)); !strings.Contains(got, "research: find UI") || !strings.Contains(got, " m ") {
		t.Errorf("an inherited role should show the main model: %q", got)
	}
}

// A sidebar row that wraps onto a second line silently eats one of the
// column's rows, and the box pads the halves so the width check above still
// passes. Every row has to be one line that fits.
type taskStub struct{}

func (taskStub) ReadOnly() bool { return false }
func (taskStub) Spec() llm.ToolSpec {
	return llm.ToolSpec{Name: subagent.ToolName, Schema: []byte(`{"type":"object"}`)}
}
func (taskStub) Run(context.Context, *tools.Env, json.RawMessage) tools.Result { return tools.Result{} }

func TestAgentsSectionInCodeExecution(t *testing.T) {
	m := testModel(t)
	m.opts.Agents = subagent.Discover(nil)
	m.agent.SetTools(tools.Default().With(taskStub{}))

	// The model calls task directly in code execution, so delegation works.
	got := plain(m.sessionSidebar(44, 24))
	if strings.Contains(strings.ToLower(got), "agents unavailable") || !strings.Contains(got, "every role on the main model") {
		t.Fatalf("code execution should not make delegation unavailable: %q", got)
	}
	// Without the task tool it is unavailable whatever the execution.
	m.agent.SetTools(tools.Default())
	if got := plain(m.sessionSidebar(44, 24)); !strings.Contains(strings.ToLower(got), "agents unavailable") {
		t.Fatalf("sidebar should say agents are unavailable without the task tool: %q", got)
	}
}

func TestSidebarRowsNeverWrap(t *testing.T) {
	m := testModel(t)
	m.opts.Config.Roles = map[string]string{
		"smart":   "codex/gpt-6-sol",
		"worker":  "codex/gpt-6-luna",
		"explore": "claude-code-cli/sonnet",
		"compact": "nvidia-nim/nvidia/nemotron-3.5-lightning",
	}
	m.opts.Config.RoleOptions = map[string]config.RoleOption{
		"worker":  {Isolation: "worktree", Context: "minimal", MaxTurns: 12},
		"explore": {Context: "minimal"},
	}
	check := func(width int, what string) {
		t.Helper()
		for _, sec := range m.sessionSections(width, 3) {
			for _, r := range sec {
				if strings.Contains(r, "\n") {
					t.Errorf("%s at width %d: row wrapped: %q", what, width, plain(r))
				}
				if w := lipgloss.Width(r); w > width {
					t.Errorf("%s at width %d: row is %d columns: %q", what, width, w, plain(r))
				}
			}
		}
	}
	// The narrowest and widest sidebar: min(max(width/3, 30), 44) less its
	// border, padding and the gap before the conversation.
	for _, width := range []int{25, 39} {
		check(width, "idle")
	}

	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "one", ToolName: "task",
		Input: []byte(`{"action":"spawn","prompt":"track down why the sidebar layout wraps"}`)})
	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "child", ToolName: "read",
		Agent: "research: track down why the sidebar layout wraps", Model: "nvidia-nim/nvidia/nemotron-3.5-lightning",
		Input: []byte(`{"path":"view.go"}`)})
	for _, width := range []int{25, 39} {
		check(width, "running")
	}
}

// A spec is shortened from the left: the model name tells rows apart, the
// provider prefix repeats down the column.
func TestShortSpecKeepsTheModelName(t *testing.T) {
	for _, c := range []struct {
		spec  string
		width int
		want  string
	}{
		{"codex/gpt-6-sol", 20, "codex/gpt-6-sol"},            // fits whole
		{"claude-code-cli/sonnet", 12, "sonnet"},              // provider dropped
		{"nvidia-nim/nvidia/nemotron", 20, "nvidia/nemotron"}, // only as many leading segments as it takes
		{"nvidia-nim/nvidia/nemotron", 10, "nemotron"},        // all of them
		{"nemotron-3.5-lightning", 12, "…5-lightning"},        // nothing left to drop, so keep the tail
	} {
		if got := shortSpec(c.spec, c.width); got != c.want {
			t.Errorf("shortSpec(%q, %d) = %q, want %q", c.spec, c.width, got, c.want)
		}
		if w := lipgloss.Width(shortSpec(c.spec, c.width)); w > c.width {
			t.Errorf("shortSpec(%q, %d) is %d columns", c.spec, c.width, w)
		}
	}
}

func TestThinkingCollapsesToOneLine(t *testing.T) {
	m := testModel(t)
	msg := llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{
		{Type: llm.BlockThinking, Text: "first I will look\nthen I will answer"},
		{Type: llm.BlockText, Text: "done"},
	}}
	out := plain(m.renderAssistant(msg, 14*time.Second))
	if !strings.Contains(out, "Thought for 14s") || strings.Contains(out, "first I will look") {
		t.Fatalf("collapsed: %q", out)
	}
	m.toggleThinking()
	out = plain(m.renderAssistant(msg, 14*time.Second))
	if !strings.Contains(out, "first I will look") {
		t.Fatalf("ctrl+o should show thinking in full: %q", out)
	}
}

func TestLiveViewStatusLine(t *testing.T) {
	m := testModel(t)
	m.running, m.turnStart = true, time.Now().Add(-75*time.Second)
	m.handleEvent(agent.Event{Kind: agent.EvThinkingDelta, Text: strings.Repeat("x", 800)})
	for range 3 * motionFPS { // the count eases up to the estimate
		m.motion.step(m.turnChars / 4)
	}
	line := plain(m.liveView())
	for _, want := range []string{"Thinking…", "1m 15s", "~200 tokens", "ctrl+o to show thinking", "esc to interrupt"} {
		if !strings.Contains(line, want) {
			t.Errorf("status lacks %q: %q", want, line)
		}
	}
	if strings.Contains(line, "xxxx") {
		t.Error("collapsed thinking should not stream its text")
	}
	m.handleEvent(agent.Event{Kind: agent.EvTextDelta, Text: "Hello"})
	if m.thinkDur == 0 || !strings.Contains(plain(m.liveView()), "Responding…") {
		t.Errorf("text should end thinking: dur %v view %q", m.thinkDur, plain(m.liveView()))
	}
}

func TestComposerFillsTerminalWidth(t *testing.T) {
	m := testModel(t)
	for _, width := range []int{8, 30, 80, 120, 600} {
		m.setWidth(width)
		box := m.st.box.Width(max(m.width, 7)).Render(m.input.View())
		for _, line := range strings.Split(box, "\n") {
			if got := lipgloss.Width(line); got != width {
				t.Errorf("terminal %d: composer line width %d: %q", width, got, plain(line))
			}
		}
	}
}

func TestComposerStaysAtBottom(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	for _, height := range []int{14, 24} {
		m.height = height
		checkPinnedView(t, m)
	}
	m.input.SetValue("first\nsecond\nthird")
	checkPinnedView(t, m)
	m.running = true
	m.stream.WriteString(strings.Repeat("output line\n", 40))
	checkPinnedView(t, m)
	m.sessionPick = &picker{items: []pickItem{{label: "a session", value: "a"}}}
	checkPinnedView(t, m)
}

func TestPickersSitAboveComposer(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	m.height = 30
	m.Update(outputMsg("visible conversation"))
	m.palette = &picker{items: []pickItem{{label: "/model", detail: "pick a model"}}}
	assertPanelAtBottom(t, m, m.paletteView())
	m.palette = nil
	m.mpick = &modelPicker{list: picker{}}
	for i := range 30 {
		m.mpick.list.items = append(m.mpick.list.items, pickItem{label: fmt.Sprintf("ollama/model-%d", i), value: pickModel{provider: "ollama", model: "m"}})
	}
	for _, height := range []int{30, 16} {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: height})
		assertPanelAtBottom(t, m, m.modelPickerView())
		if m.view.Height() < 3 {
			t.Fatalf("model picker left only %d conversation rows", m.view.Height())
		}
	}
}

func TestInSessionPanelsShareBottomLayout(t *testing.T) {
	openers := []struct {
		name string
		open func(*model)
		want string
	}{
		{"settings", func(m *model) { m.openSettings("") }, "Settings"},
		{"providers", func(m *model) { m.openProviders() }, "Providers"},
		{"connect", func(m *model) { m.openWizard("") }, "Connect a provider"},
		{"routing", func(m *model) { m.openRouting(rtPreset) }, "Model routing"},
	}
	for _, tc := range openers {
		t.Run(tc.name, func(t *testing.T) {
			m := testModel(t)
			m.setWidth(80)
			m.Update(outputMsg("visible conversation"))
			tc.open(m)
			for _, height := range []int{30, 16} {
				m.height = height
				checkPanelLayout(t, m, tc.want)
			}
			m.input.SetValue("first\nsecond\nthird")
			checkPanelLayout(t, m, tc.want)
		})
	}
}

func TestLongPanelListsKeepSelectionVisible(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	m.height = 16
	m.Update(outputMsg("visible conversation"))
	m.openSettings("")
	for i := range 40 {
		m.settings.list.items = append(m.settings.list.items, pickItem{label: fmt.Sprintf("extra setting %02d", i), value: i})
	}
	m.settings.list.selectWhere(func(it pickItem) bool { return it.value == 39 })
	checkPanelLayout(t, m, "extra setting 39")
	m.settings = nil
	m.openProviders()
	for i := range 40 {
		m.provs.list.items = append(m.provs.list.items, pickItem{label: fmt.Sprintf("extra provider %02d", i), value: i})
	}
	m.provs.list.selectWhere(func(it pickItem) bool { return it.value == 39 })
	checkPanelLayout(t, m, "extra provider 39")
	m.provs = nil
	m.openWizard("")
	for i := range 40 {
		m.wizard.provList.items = append(m.wizard.provList.items, pickItem{label: fmt.Sprintf("extra wizard provider %02d", i), value: i})
	}
	m.wizard.provList.selectWhere(func(it pickItem) bool { return it.value == 39 })
	checkPanelLayout(t, m, "extra wizard provider 39")
	m.wizard = nil
	m.openRouting(rtPreset)
	m.routing.presets.selectWhere(func(it pickItem) bool { return it.label == "Edit current" })
	checkPanelLayout(t, m, "Edit current")
}

func TestLongPanelContentScrollsWithoutMovingComposer(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	m.height = 16
	m.Update(outputMsg("visible conversation"))
	m.openRouting(rtRoles)
	m.routing.err = strings.Repeat("long error detail ", 20)
	before := plain(m.View().Content)
	if m.panelView.TotalLineCount() <= m.panelView.Height() {
		t.Fatal("test panel should exceed its available rows")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown, Mod: tea.ModCtrl})
	after := plain(m.View().Content)
	if before == after || m.panelView.YOffset() == 0 {
		t.Fatal("Ctrl+Page Down should scroll overflowing panel content")
	}
	if !strings.Contains(after, "visible conversation") || !strings.HasSuffix(after, plain(m.composerView()+"\n"+m.statusLine())) {
		t.Fatalf("scrolling the panel moved the conversation or composer: %q", after)
	}
}

func checkPanelLayout(t *testing.T, m *model, panelText string) {
	t.Helper()
	view := plain(m.View().Content)
	if got := len(strings.Split(view, "\n")); got != m.height {
		t.Fatalf("panel layout has %d rows, want %d: %q", got, m.height, view)
	}
	if !strings.HasSuffix(view, plain(m.composerView()+"\n"+m.statusLine())) {
		t.Fatalf("composer and status should remain at bottom: %q", view)
	}
	if !strings.Contains(view, "visible conversation") || !strings.Contains(view, panelText) {
		t.Fatalf("conversation and %q should both be visible: %q", panelText, view)
	}
	if m.view.Height() < 3 {
		t.Fatalf("panel left only %d conversation rows", m.view.Height())
	}
}

func assertPanelAtBottom(t *testing.T, m *model, panel string) {
	t.Helper()
	view := plain(m.View().Content)
	want := plain(panel + "\n" + m.composerView() + "\n" + m.statusLine())
	if !strings.HasSuffix(view, want) {
		t.Fatalf("picker should sit directly above composer: %q", view)
	}
	if !strings.Contains(view, "visible conversation") {
		t.Fatalf("conversation should remain visible above picker: %q", view)
	}
	if got := len(strings.Split(view, "\n")); got != m.height {
		t.Fatalf("picker layout has %d rows, want %d", got, m.height)
	}
}

func TestConversationScrollsAboveComposer(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	m.height = 18
	m.Update(outputMsg("first response"))
	initial := m.View()
	if !initial.AltScreen || !strings.Contains(plain(initial.Content), "first response") {
		t.Fatalf("response should render in the conversation viewport: %q", plain(initial.Content))
	}
	var history strings.Builder
	for i := range 50 {
		fmt.Fprintf(&history, "line %02d\n", i)
	}
	m.Update(outputMsg(history.String()))
	bottom := plain(m.View().Content)
	if !strings.Contains(bottom, "line 49") || strings.Contains(bottom, "line 00") {
		t.Fatalf("viewport should follow the latest output: %q", bottom)
	}
	m.Update(press(tea.KeyPgUp))
	older := plain(m.View().Content)
	if older == bottom || !strings.Contains(older, "line 3") {
		t.Fatalf("Page Up should show older output: %q", older)
	}
	m.Update(outputMsg("latest while scrolled"))
	if strings.Contains(plain(m.View().Content), "latest while scrolled") {
		t.Fatal("new output should not jump a scrolled viewport to the bottom")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
	if !strings.Contains(plain(m.View().Content), "latest while scrolled") {
		t.Fatal("Ctrl+End should return to the newest output")
	}
	m.running = true
	m.stream.WriteString("streaming answer")
	if !strings.Contains(plain(m.View().Content), "streaming answer") {
		t.Fatal("live answer should share the conversation viewport")
	}
}

func checkPinnedView(t *testing.T, m *model) {
	t.Helper()
	view := plain(m.View().Content)
	lines := strings.Split(view, "\n")
	if len(lines) != m.height {
		t.Fatalf("view has %d rows, want %d", len(lines), m.height)
	}
	bottom := plain(m.composerView() + "\n" + m.statusLine())
	if !strings.HasSuffix(view, bottom) {
		t.Fatalf("composer and footer are not at bottom: %q", view)
	}
}

func TestReadCardBoundsPreview(t *testing.T) {
	m := testModel(t)
	m.setWidth(55)
	out := strings.Repeat("A", 200) + "\nsecond\nthird\nfourth\nfifth\n"
	e := agent.Event{ToolName: "read", Input: []byte(`{"path":"test.go"}`), Output: out}
	card := plain(m.renderToolCard(e))
	if !strings.Contains(card, "read 5 lines") || strings.Contains(card, "AAAA") {
		t.Fatalf("default read should be collapsed: %q", card)
	}
	m.verbose = true
	card = plain(m.renderToolCard(e))
	if !strings.Contains(card, "second") || !strings.Contains(card, "… +2 lines") || strings.Contains(card, "fourth") {
		t.Fatalf("verbose read should show only a short preview: %q", card)
	}
	for _, line := range strings.Split(card, "\n") {
		if lipgloss.Width(line) > 55 {
			t.Fatalf("preview overflows terminal: %q", line)
		}
	}
}

func TestParallelSubagentRowsTrackActivity(t *testing.T) {
	m := testModel(t)
	m.setWidth(90)
	m.height, m.running = 24, true
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	for _, label := range []string{"research: find UI", "build: write tests"} {
		if _, err := m.agent.StartBackground(label, func(ctx context.Context, _ func(agent.Event)) (string, bool) {
			select {
			case <-stop:
			case <-ctx.Done():
			}
			return "done", false
		}); err != nil {
			t.Fatal(err)
		}
	}
	// The spawn call has returned; the jobs alone keep the rows.
	spawn := []byte(`{"action":"spawn","prompt":"find UI"}`)
	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "one", ToolName: "task", Input: spawn})
	m.handleEvent(agent.Event{Kind: agent.EvToolEnd, ToolID: "one", ToolName: "task", Input: spawn, Output: "Started bg-1"})
	m.handleEvent(agent.Event{Kind: agent.EvToolStart, ToolID: "child", ToolName: "read", Agent: "research: find UI", Model: "haiku-4-5", Input: []byte(`{"path":"view.go"}`)})
	view := plain(m.liveView())
	// The row names the model each subagent runs on; one inherits the main model.
	for _, want := range []string{"Subagents (2 running)", "research: find UI · haiku-4-5", "build: write tests · m", "read(view.go)", "0 tools"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in %q", want, view)
		}
	}
	m.handleEvent(agent.Event{Kind: agent.EvToolEnd, ToolID: "child", ToolName: "read", Agent: "research: find UI"})
	if !strings.Contains(plain(m.liveView()), "1 tool") {
		t.Fatalf("completed call not counted: %q", plain(m.liveView()))
	}
}

func TestTaskCallHeads(t *testing.T) {
	m := testModel(t)
	for input, want := range map[string]string{
		`{"action":"spawn","kind":"build","prompt":"Add tests\nfor the parser"}`: "task › build(Add tests)",
		`{"action":"spawn","prompt":"Find callers"}`:                             "task › research(Find callers)",
		`{"action":"wait"}`:             "task › wait(all)",
		`{"action":"diff","id":"bg-2"}`: "task › diff(bg-2)",
	} {
		if got := plain(m.toolHead("task", []byte(input))); !strings.Contains(got, want) {
			t.Errorf("%s: head = %q, want %q", input, got, want)
		}
	}
}

func TestBackgroundSubagentVisibleBetweenTurns(t *testing.T) {
	m := testModel(t)
	m.setWidth(80)
	m.height = 24
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	id, err := m.agent.StartBackground("explore: inspect code", func(ctx context.Context, emit func(agent.Event)) (string, bool) {
		select {
		case <-stop:
		case <-ctx.Done():
		}
		return "done", false
	})
	if err != nil {
		t.Fatal(err)
	}
	view := plain(m.View().Content)
	for _, want := range []string{id, "explore: inspect code", "Background tasks running…"} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q in %q", want, view)
		}
	}
}

func TestShortPath(t *testing.T) {
	if got := shortPath("/a/b"); got != "/a/b" {
		t.Errorf("short path changed: %q", got)
	}
	long := "/private/tmp/claude-501/some-very-long-directory-name-here/another/project"
	if got := shortPath(long); got != "…/another/project" {
		t.Errorf("long path: %q", got)
	}
}

func TestShortPaths(t *testing.T) {
	m := testModel(t)
	cwd := m.opts.Config.Cwd
	home := homeDir()
	cases := []struct{ in, want string }{
		{cwd + "/b.go\n" + cwd + "/sub/a.txt", "b.go\nsub/a.txt"},
		{"Created " + cwd + "/hello.txt (1 line)", "Created hello.txt (1 line)"},
		{"in " + cwd, "in ."},
		{cwd + "-old/x.go", cwd + "-old/x.go"}, // a sibling whose name starts the same
		{"/etc/hosts", "/etc/hosts"},
		{home + "/Code/other/x.go", "~/Code/other/x.go"},
	}
	for _, c := range cases {
		if got := m.shortPaths(c.in); got != c.want {
			t.Errorf("shortPaths(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	card := plain(m.renderToolCard(agent.Event{ToolName: "grep", Input: []byte(`{"pattern":"TODO","path":"` + cwd + `/internal"}`), Output: cwd + "/internal/a.go:3: TODO"}))
	if strings.Contains(card, cwd) || !strings.Contains(card, "grep(TODO in internal)") || !strings.Contains(card, "internal/a.go:3: TODO") {
		t.Errorf("tool card should use short paths:\n%s", card)
	}
}

func TestResumedThinkingShowsSavedTime(t *testing.T) {
	m := testModel(t)
	msg := llm.Message{Role: llm.RoleAssistant, Blocks: []llm.Block{{Type: llm.BlockThinking, Text: "hmm", DurationMS: 14_200}, llm.TextBlock("hi")}}
	if out := plain(m.renderAssistant(msg, 0)); !strings.Contains(out, "Thought for 14s") {
		t.Fatalf("resumed history should show the saved time: %q", out)
	}
}

func TestFooterShowsEffortBarAndBudget(t *testing.T) {
	m := testModel(t)
	m.width = 140
	m.agent.SetEffort(llm.EffortMax)
	m.stats = agent.UsageInfo{CostUSD: 0.68}
	m.opts.Config.Budget = config.Budget{SessionUSD: 2}

	got := plain(m.statusLine())
	for _, want := range []string{"effort max █"} {
		if !strings.Contains(got, want) {
			t.Errorf("footer lacks %q: %q", want, got)
		}
	}
	if strings.Contains(got, "$") {
		t.Errorf("footer should leave the cost out below the budget's warn threshold: %q", got)
	}
	m.stats.CostUSD = 1.7
	if got := plain(m.statusLine()); !strings.Contains(got, "$1.70/$2.00") {
		t.Errorf("footer should show the cost once it nears the budget: %q", got)
	}

	// Amber at the warn threshold, red at the cap, plain below it.
	m.stats.CostUSD = 1.7
	warn := m.costText()
	m.stats.CostUSD = 2.1
	capped := m.costText()
	m.stats.CostUSD = 0.5
	low := m.costText()
	if warn == plain(warn) || capped == plain(capped) || warn == capped {
		t.Errorf("cost should be colored differently at warn and cap: %q %q", warn, capped)
	}
	if low != plain(low) {
		t.Errorf("cost below the warn threshold should be plain: %q", low)
	}
}

func TestToolTitleShowsTheToolBehindCallTool(t *testing.T) {
	got := toolTitle(tools.CallToolName, []byte(`{"tool":"mcp__github__create_issue","arguments":{"title":"Bug"}}`), nil)
	if !strings.Contains(got, "github › create_issue") || strings.Contains(got, "call_tool") {
		t.Errorf("a deferred tool should be titled as itself: %s", got)
	}
	if got := toolTitle(tools.ToolSearchName, []byte(`{"query":"create issue"}`), nil); !strings.Contains(got, "create issue") {
		t.Errorf("tool_search title: %s", got)
	}
}

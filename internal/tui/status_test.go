package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/catwalk/v3/pkg/catwalk"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
	"larik/internal/catalog"
	"larik/internal/provider"
	"larik/internal/sandbox"
	"larik/internal/session"
	"larik/internal/setup"
)

func plainStatus(s string) string { return ansi.Strip(s) }

func TestStatusFooterRuntimeAndMetrics(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(160, 24)
	m.runtime = provider.RuntimeInfo{Effort: "high", Auth: "ChatGPT"}
	m.shellPolicy = sandbox.Summary{Mode: "project", Network: "local", Environment: "filter"}
	w, guard := 200000, 5.0
	m.ag.Cfg.ContextWindow, m.ag.Cfg.MaxCostUSD = &w, &guard
	m.ag.Prices = &agent.Prices{In: 1}
	m.meta.LastContext, m.meta.ContextSource, m.meta.ContextTurn = 84000, "reported", 3
	m.meta.CostUSD, m.meta.CostSource = .12, "estimated"
	got := plainStatus(m.meter())
	for _, want := range []string{"t/m", "effort high", "shell project", "net local", "ctx 42% 84k/200k", "est $0.12/$5.00"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %q", want, got)
		}
	}
	if strings.Count(got, "\n") != 0 {
		t.Fatal(got)
	}
	details := m.statusDetails()
	if !strings.Contains(details, "not subscription billing") || !strings.Contains(details, "last-request input") {
		t.Fatal(details)
	}
	m.meta.ContextSource = "estimated"
	if got, _ := m.contextLabel(); !strings.Contains(got, "~42%") {
		t.Fatal(got)
	}
	m.meta.LastContext = 250000
	if got, _ := m.contextLabel(); !strings.Contains(got, "~125%") {
		t.Fatal(got)
	}
	m.ag.Cfg.ContextWindow = nil
	if got, _ := m.contextLabel(); strings.Contains(got, "%") {
		t.Fatal(got)
	}
	m.meta.CostKnown = false
	if got := m.costLabel(); !strings.Contains(got, "partial $0.12") {
		t.Fatal(got)
	}
	m.meta.CostUSD = 0
	if got := m.costLabel(); got != "cost unknown" {
		t.Fatal(got)
	}
}

func TestStatusShellScopeAndPendingChanges(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.ag.Cfg.Sandbox.Mode, m.ag.Cfg.Sandbox.Network = "project", "none" // saved/configured is not constructed policy
	if got := m.shellLabel(); got != "shell unrestricted" {
		t.Fatal(got)
	}
	if strings.Contains(m.meter(), "net none") {
		t.Fatal("inactive network restriction advertised")
	}
	m.shellPolicy = sandbox.Summary{Mode: "project", Network: "none", Environment: "clean", Write: []string{"/extra"}}
	if got := m.shellLabel(); got != "shell project+" {
		t.Fatal(got)
	}
	m.runtime = provider.RuntimeInfo{Delegated: true, Permission: "allow", Auth: "agent-managed"}
	if got := plainStatus(m.meter()); !strings.Contains(got, "agent unconfined") || strings.Contains(got, "net none") {
		t.Fatal(got)
	}
	if got := m.statusDetails(); !strings.Contains(got, "Permission requests: allow") || !strings.Contains(got, "not confined") {
		t.Fatal(got)
	}
	m.bang = true
	if got := m.shellLabel(); got != "user shell unrestricted" {
		t.Fatal(got)
	}
	m.bang = false
	m.configRestart, m.untrusted = true, true
	m.restartFields = []string{"reasoning_effort", "sandbox.mode"}
	got := m.statusDetails()
	for _, want := range []string{"Pending: reasoning_effort", "Pending: sandbox.mode", "instructions off", "restart required"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q", want)
		}
	}
	m.resize(20, 8)
	if got := plainStatus(m.meter()); !strings.Contains(got, "WARN") || !strings.Contains(got, "+") {
		t.Fatal(got)
	}
}

func TestStatusLayoutMatrix(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Title = "custom/非常に長いモデル名e\u0301🙂-very-long-id-with-more-parts"
	m.runtime = provider.RuntimeInfo{Effort: "high"}
	m.shellPolicy = sandbox.Summary{Mode: "project", Network: "none", Environment: "filter"}
	m.untrusted, m.configRestart = true, true
	w := 200000
	m.ag.Cfg.ContextWindow = &w
	m.meta.LastContext, m.meta.ContextSource = 180000, "reported"
	for _, width := range []int{1, 10, 20, 40, 60, 80, 120, 160} {
		for _, height := range []int{1, 5, 8, 12, 16, 24, 40} {
			t.Run(fmt.Sprintf("%dx%d", width, height), func(t *testing.T) {
				m.resize(width, height)
				for _, row := range strings.Split(m.meter(), "\n") {
					if lipgloss.Width(row) > width {
						t.Fatalf("footer overflow: %q", row)
					}
				}
				if got := strings.Count(m.meter(), "\n") + 1; got != 1 {
					t.Fatalf("footer rows %d", got)
				}
				checkScreen(t, m.View().Content, width, height)
				m.openStatus()
				checkScreen(t, m.View().Content, width, height)
				m.statusPane = nil
			})
		}
	}
}
func checkScreen(t *testing.T, content string, width, height int) {
	t.Helper()
	rows := strings.Split(content, "\n")
	if len(rows) != height {
		t.Fatalf("height %d != %d", len(rows), height)
	}
	for _, row := range rows {
		if lipgloss.Width(row) > width {
			t.Fatalf("width %d > %d: %q", lipgloss.Width(row), width, row)
		}
	}
}

func TestStatusInspectorPreservesDraftAndReceivesEvents(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.ta.SetValue("unsent draft")
	m.add(kInfo, strings.Repeat("earlier history\n", 100))
	m.layout()
	m.vp.GotoTop()
	offset := m.vp.YOffset()
	blocks, hist := len(m.blocks), len(m.hist)
	m.captureStatus()
	m.running, m.taskStarted = true, time.Now()
	m.command("/status")
	if m.statusPane == nil {
		t.Fatal("cannot inspect while running")
	}
	m.Update(tea.PasteMsg{Content: "do not send this"})
	m.Update(deltaMsg("streaming underneath"))
	m.Update(meterMsg{session.Meta{LastContext: 50, ContextSource: "reported"}, 100})
	if m.meta.LastContext != 50 || *m.statusCfg.ContextWindow != 100 {
		t.Fatal("usage not updated")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.statusPane != nil || m.ta.Value() != "unsent draft" || m.vp.YOffset() != offset || len(m.hist) != hist || len(m.blocks) != blocks {
		t.Fatal("inspector changed draft/history/scroll")
	}
	if !strings.Contains(m.stream.String(), "streaming underneath") {
		t.Fatal("stream lost")
	}
	m.running = false
}

func TestStatusPermissionPreemptsInspector(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.command("/status")
	reply := make(chan bool, 1)
	m.Update(permissionMsg{"echo test", reply})
	if m.statusPane != nil || m.permPick == nil {
		t.Fatal("permission hidden behind status")
	}
	m.command("/status")
	if m.statusPane != nil {
		t.Fatal("status hid permission picker")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if <-reply {
		t.Fatal("escape must deny")
	}
}

func TestStatusSubmitIsNotHistoryOrSteering(t *testing.T) {
	m, _, _ := newTestModel(t)
	before := len(m.hist)
	m.running = true
	typeEnter(m, "/status")
	if m.statusPane == nil || m.ta.Value() != "" || len(m.hist) != before {
		t.Fatal("status submitted as chat")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.running = false
	typeText(m, "/stat")
	if m.sug == nil || len(m.sug.items) != 1 || m.sug.items[0].insert != "/status" {
		t.Fatal("completion missing")
	}
	m.command("/help")
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "/status") {
		t.Fatal("help missing")
	}
}

func TestStatusRuntimeSwitchAndFailure(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Build = func(spec string) (*setup.Result, error) {
		if spec == "broken" {
			return nil, fmt.Errorf("broken")
		}
		return &setup.Result{Provider: &provider.Responses{Model: "next", ReasoningEffort: "low"}, Auth: "no auth", Target: catalog.Target{ProviderID: "custom", APIType: catwalk.TypeResponses, Model: catwalk.Model{ID: "next"}}}, nil
	}
	m.command("/model next")
	if m.runtime.Effort != "low" || m.runtime.Auth != "no auth" || m.opt.Title != "custom/next" {
		t.Fatal(m.runtime)
	}
	m.command("/model broken")
	if m.runtime.Effort != "low" || m.opt.Title != "custom/next" {
		t.Fatal("failed switch changed status")
	}
	m.opt.NewProvider = func(string) (*setup.Result, string, error) {
		return &setup.Result{Provider: &provider.ClaudeCode{Permission: "deny"}, Target: catalog.Target{ProviderID: "claude-code", APIType: setup.ClaudeType, Model: catwalk.Model{ID: "default"}}}, "", nil
	}
	m.opt.Providers = func() []Choice { return []Choice{{Spec: "claude-code"}} }
	m.command("/provider claude-code")
	if m.shellLabel() != "agent unconfined" || m.runtime.Effort != "" || m.runtime.Permission != "deny" {
		t.Fatal(m.runtime)
	}
}

func TestStatusInspectorCancellation(t *testing.T) {
	m, _, _ := newTestModel(t)
	ctx, cancel := context.WithCancel(context.Background())
	m.captureStatus()
	m.running, m.cancel = true, cancel
	m.openStatus()
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if ctx.Err() == nil {
		t.Fatal("inspector prevented interruption")
	}
	m.running = false
}

func TestStatusTextStripsTerminalControls(t *testing.T) {
	got := statusText("safe\x1b[31m red\x1b[0m\n\x1b]0;not-a-title\x07next\r")
	if strings.ContainsAny(got, "\x1b\n\r\x07") || strings.Contains(got, "not-a-title") {
		t.Fatalf("unsafe %q", got)
	}
}

func TestSingleLineStatusKeepsEssentialFields(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.opt.Title = "openai/gpt-test"
	m.runtime = provider.RuntimeInfo{Effort: "high"}
	m.shellPolicy = sandbox.Summary{Mode: "project", Network: "all", Environment: "filter"}
	w := 200000
	m.ag.Cfg.ContextWindow = &w
	m.ag.Prices = &agent.Prices{In: 1}
	m.meta.LastContext, m.meta.ContextSource = 84000, "reported"
	m.meta.CostUSD, m.meta.CostSource = .12, "estimated"
	for _, height := range []int{12, 24, 40} {
		m.resize(80, height)
		got := plainStatus(m.meter())
		for _, want := range []string{"openai/gpt-test", "high", "shell", "ctx 42%", "est $0.12"} {
			if !strings.Contains(got, want) {
				t.Fatalf("missing %q: %s", want, got)
			}
		}
		if strings.Contains(got, "\n") || lipgloss.Width(got) > 80 {
			t.Fatal(got)
		}
	}
}

func TestFitStatusUsesFullWidthWithoutUnnecessaryOmissions(t *testing.T) {
	tests := []struct {
		name     string
		width    int
		segments []statusSegment
		want     string
	}{
		{"exact field", 10, []statusSegment{{full: "abcdefghij", compact: "abcdefghij", priority: 60}}, "abcdefghij"},
		{"full expansion", 10, []statusSegment{{full: "abcdefghij", compact: "abc", priority: 60}}, "abcdefghij"},
		{"multiple exact fields", 12, []statusSegment{{full: "abcd", priority: 60}, {full: "efghi", priority: 50}}, "abcd · efghi"},
		{"compact expands with other fields", 15, []statusSegment{{full: "abcdefghij", compact: "abc", priority: 60}, {full: "xy", priority: 50}}, "abcdefghij · xy"},
		{"real overflow reserves marker", 14, []statusSegment{{full: "abcdefghij", priority: 60}, {full: "klmnop", priority: 50}}, "abcdefghij · +"},
		{"warning wins selection", 10, []statusSegment{{full: "abcdefghij", priority: 60}, {full: "WARN", priority: 100, warning: true}}, "WARN · +"},
		{"terminal cells not bytes", 4, []statusSegment{{full: "界🙂", compact: "x", priority: 60}}, "界🙂"},
		{"sanitized field", 3, []statusSegment{{full: "\x1b[31mabc\x1b[0m", priority: 60}}, "abc"},
		{"empty sanitized fields", 3, []statusSegment{{full: " \n\r ", priority: 60}}, ""},
		{"full shorter than compact", 3, []statusSegment{{full: "abc", compact: "abcdef", priority: 60}}, "abc"},
		{"marker only", 1, []statusSegment{{full: "long", priority: 60}}, "+"},
		{"zero width", 0, []statusSegment{{full: "x", priority: 60}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := plainStatus(fitStatus(tt.width, tt.segments))
			if got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if lipgloss.Width(got) > tt.width || strings.Contains(got, "\n") {
				t.Fatalf("overflow: %q", got)
			}
		})
	}
}

func TestUserShellStartsFreshStatusClocks(t *testing.T) {
	m, ch, _ := newTestModel(t)
	stale := time.Now().Add(-time.Hour)
	m.taskStarted, m.stageStarted, m.lastActivity = stale, stale, stale
	m.timingContext = context.Background()
	before := time.Now()
	m.shell("printf shell-clock-fixture")
	defer func() { m.Update(waitFor[bangMsg](t, ch)) }()
	after := time.Now()
	for name, stamp := range map[string]time.Time{"task": m.taskStarted, "stage": m.stageStarted, "activity": m.lastActivity} {
		if stamp.Before(before) || stamp.After(after) {
			t.Errorf("%s clock not reset: %s", name, stamp)
		}
	}
	if m.timingContext != nil {
		t.Error("user shell retained the previous model-task trace")
	}
	if got := plainStatus(m.meter()); !strings.Contains(got, "task ") || strings.Contains(got, "60.0m") {
		t.Fatal(got)
	}
	if got := plainStatus(m.View().Content); strings.Contains(got, "quiet ") {
		t.Fatal("stale quiet-time indicator")
	}
}

func TestStatusFooterDelegatedAgent(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(200, 24)
	m.opt.Title = "claude-code/opus"
	m.runtime = provider.RuntimeInfo{Delegated: true, Permission: "ask", Auth: "agent-managed", Reported: "claude-opus-x[1m]"}
	got := plainStatus(m.meter())
	if strings.Contains(got, "Shift+Tab") || strings.Contains(got, "BUILD") {
		t.Fatalf("no Plan toggle or static BUILD for a delegated agent: %s", got)
	}
	if strings.Contains(got, "cost unknown") {
		t.Fatalf("hide permanent cost unknown from delegated agent footer: %s", got)
	}
	if !strings.Contains(got, "claude-code/opus (claude-opus-x[1m])") || !strings.Contains(got, "requests ask") {
		t.Fatal(got)
	}
	if d := m.statusDetails(); !strings.Contains(d, "Model in use (agent-reported): claude-opus-x[1m]") || !strings.Contains(d, "Agent's own allow rules") {
		t.Fatal(d)
	}

	m.runtime.AgentPermissionMode = "acceptEdits"
	if got := plainStatus(m.meter()); !strings.Contains(got, "requests ask · acceptEdits") {
		t.Fatal(got)
	}
	m.runtime.AgentPermissionMode = "bypassPermissions"
	if got := plainStatus(m.meter()); !strings.Contains(got, "requests bypass") || strings.Contains(got, "requests ask") {
		t.Fatal(got)
	}
	if d := m.statusDetails(); !strings.Contains(d, "runs every tool without asking") {
		t.Fatal(d)
	}
	m.resize(70, 24) // narrow: a bypass still shows, ahead of usage fields
	if got := plainStatus(m.meter()); !strings.Contains(got, "requests bypass") {
		t.Fatal(got)
	}
	if got := plainStatus(m.meter()); !strings.Contains(got, "agent open") && !strings.Contains(got, "agent unconfined") {
		t.Fatalf("expected agent unconfined/open on narrow footer: %s", got)
	}

	// The reported model refreshes from the provider between tasks; an alias-only title stays as asked.
	m.runtime.Reported = ""
	if got := m.titleLabel(); got != "claude-code/opus" {
		t.Fatal(got)
	}
	m.runtime.Reported = "opus"
	if got := m.titleLabel(); got != "claude-code/opus" {
		t.Fatalf("no duplicate when the report matches: %s", got)
	}
}

func TestShiftTabExplainsPlanIsUnavailableForDelegatedAgents(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(120, 24)
	m.runtime = provider.RuntimeInfo{Delegated: true, Permission: "ask"}
	m.update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	if m.statusConfig().EffectiveMode() != "build" {
		t.Fatal("mode changed")
	}
	if last := m.blocks[len(m.blocks)-1].text; !strings.Contains(last, "Plan mode is not available") {
		t.Fatal(last)
	}
}

func TestStatusFooterRookPolicy(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(200, 24)
	m.runtime = provider.RuntimeInfo{Delegated: true, Policy: "rook", Permission: "allow"}
	if got := plainStatus(m.meter()); !strings.Contains(got, "agent unconfined") || !strings.Contains(got, "requests auto") {
		t.Fatal(got)
	}
	m.runtime = provider.RuntimeInfo{Delegated: true, Policy: "rook", Permission: "ask", AgentSandboxed: true, AgentPermissionMode: "acceptEdits"}
	got := plainStatus(m.meter())
	if !strings.Contains(got, "agent bash sandboxed") || !strings.Contains(got, "requests auto") || strings.Contains(got, "auto · sandboxed") || strings.Contains(got, "unconfined") {
		t.Fatal(got)
	}
	if d := m.statusDetails(); !strings.Contains(d, "match larik (sandbox on)") {
		t.Fatal(d)
	}
}

func TestStatusShowsSavedAgentModelAfterResume(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.resize(200, 24)
	m.opt.Title = "claude-code/opus"
	m.runtime = provider.RuntimeInfo{Delegated: true, Permission: "ask"}
	m.ag.Sess.Meta.AgentModel = "claude-opus-x"
	m.captureStatus() // the provider has not reported yet in this run
	if got := plainStatus(m.meter()); !strings.Contains(got, "claude-code/opus (claude-opus-x)") {
		t.Fatal(got)
	}
}

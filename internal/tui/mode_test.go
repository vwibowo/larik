package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"larik-rook/internal/configui"
	"larik-rook/internal/provider"
)

func TestModeCommandsAndShellGuard(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.command("/plan")
	if m.ag.Cfg.Mode != "plan" {
		t.Fatal(m.ag.Cfg.Mode)
	}
	m.resize(100, 24)
	if got := plainStatus(m.meter()); !strings.Contains(got, "PLAN") || !strings.Contains(got, "shell disabled") {
		t.Fatal(got)
	}
	if cmd := m.shell("touch forbidden"); cmd != nil || m.running {
		t.Fatal("Plan allowed a shell command")
	}
	m.running = true
	m.command("/build")
	if m.ag.Cfg.Mode != "plan" {
		t.Fatal("mode changed during task")
	}
	m.running = false
	m.command("/build")
	if m.ag.Cfg.Mode != "build" {
		t.Fatal(m.ag.Cfg.Mode)
	}
	if got := plainStatus(m.meter()); !strings.Contains(got, "BUILD") {
		t.Fatal(got)
	}
}

func modeKeys() []tea.KeyPressMsg {
	return []tea.KeyPressMsg{{Code: tea.KeyTab, Mod: tea.ModShift}, {Code: tea.KeyF4}}
}

func TestModeShortcutsPreserveDraftAndCursor(t *testing.T) {
	for _, key := range modeKeys() {
		t.Run(key.String(), func(t *testing.T) {
			m, _, _ := newTestModel(t)
			m.resize(100, 24)
			m.ta.SetValue("unfinished plan\nkeep this draft")
			press(m, tea.KeyPressMsg{Code: tea.KeyLeft})
			value, line, column := m.ta.Value(), m.ta.Line(), m.ta.LineInfo().ColumnOffset
			history, items := len(m.hist), len(m.ag.Sess.Items)
			for _, want := range []string{"plan", "build"} {
				press(m, key)
				if m.ag.Cfg.EffectiveMode() != want {
					t.Fatalf("want %s, got %s", want, m.ag.Cfg.Mode)
				}
				if m.ta.Value() != value || m.ta.Line() != line || m.ta.LineInfo().ColumnOffset != column {
					t.Fatal("shortcut changed draft or cursor")
				}
				if m.running || len(m.hist) != history || len(m.ag.Sess.Items) != items {
					t.Fatal("shortcut submitted a task")
				}
			}
		})
	}
}

func TestModeShortcutsDoNotCompleteSuggestions(t *testing.T) {
	m, _, _ := newTestModel(t)
	typeText(m, "/mod")
	if m.sug == nil {
		t.Fatal("expected completion list")
	}
	press(m, modeKeys()[0])
	if m.ta.Value() != "/mod" || m.ag.Cfg.Mode != "plan" {
		t.Fatal("toggle accepted completion or lost draft")
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyTab})
	if m.ta.Value() != "/model " {
		t.Fatalf("Tab no longer completes: %q", m.ta.Value())
	}
}

func TestModeShortcutsBlockedWhileRunningOrDelegated(t *testing.T) {
	for _, key := range modeKeys() {
		m, _, _ := newTestModel(t)
		m.ta.SetValue("keep this")
		m.captureStatus()
		m.running = true
		press(m, key)
		if m.ag.Cfg.EffectiveMode() != "build" || m.ta.Value() != "keep this" {
			t.Fatal("changed active task")
		}
		m.running = false
		m.ag.Prov = &provider.ClaudeCode{}
		press(m, key)
		if m.ag.Cfg.EffectiveMode() != "build" || m.ta.Value() != "keep this" {
			t.Fatal("delegated Plan shortcut succeeded")
		}
		if !strings.Contains(m.blocks[len(m.blocks)-1].text, "delegated") {
			t.Fatal("missing reason")
		}
	}
}

func TestModeShortcutsLeaveModalsInControl(t *testing.T) {
	for _, key := range modeKeys() {
		for _, modal := range []string{"picker", "status", "tools", "messages", "review", "permission", "config"} {
			t.Run(key.String()+"/"+modal, func(t *testing.T) {
				m, _, _ := newTestModel(t)
				m.ta.SetValue("saved draft")
				switch modal {
				case "picker":
					m.pick = &picker{title: "pick", all: []Choice{{Spec: "one"}}}
				case "status":
					m.openStatus()
				case "tools":
					m.openTools()
				case "messages", "review":
					var assistant *block
					m, _, assistant = messageTestModel(t)
					m.ta.SetValue("saved draft")
					if modal == "review" {
						messageClickBlock(t, m, assistant)
						messageClick(m, 5, m.vp.Height()+4)
					} else {
						m.selectMessages()
					}
				case "permission":
					m.Update(permissionMsg{desc: "Allow?", reply: make(chan bool, 1)})
				case "config":
					m.opt.Config = &configui.Options{Home: t.TempDir(), Workdir: m.ag.Cfg.Workdir}
					m.command("/config")
				}
				press(m, key)
				if m.ag.Cfg.EffectiveMode() != "build" || m.ta.Value() != "saved draft" {
					t.Fatal("mode shortcut escaped a modal")
				}
			})
		}
	}
}

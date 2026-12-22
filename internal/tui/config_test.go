package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"larik-rook/internal/config"
	"larik-rook/internal/configui"
)

func TestConfigModalPreservesChatAndBlocksRunning(t *testing.T) {
	m, _, _ := newTestModel(t)
	opt := configui.Options{Home: t.TempDir(), Workdir: m.ag.Cfg.Workdir}
	m.opt.Config = &opt
	m.configBase = config.Document{}
	m.ta.SetValue("unsent draft")
	history := len(m.hist)
	blocks := len(m.blocks)
	m.running = true
	m.command("/config")
	if m.conf != nil {
		t.Fatal("opened config while a turn was running")
	}
	m.running = false
	m.blocks = m.blocks[:blocks]
	m.command("/config")
	if m.conf == nil {
		t.Fatal("config did not open")
	}
	if !strings.Contains(m.View().Content, "Configuration") {
		t.Fatal("chat view not replaced")
	}
	m.Update(tea.PasteMsg{Content: "private config search"})
	if m.ta.Value() != "unsent draft" || len(m.hist) != history || len(m.blocks) != blocks {
		t.Fatal("config input leaked to chat")
	}
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 18})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.conf != nil {
		t.Fatal("clean config modal did not close")
	}
	if m.width != 60 || m.height != 18 {
		t.Fatal("parent lost terminal resize")
	}
	if m.ta.Value() != "unsent draft" || len(m.hist) != history {
		t.Fatal("chat draft/history not restored")
	}
}
func TestConfigCompletionAndHelp(t *testing.T) {
	m, _, _ := newTestModel(t)
	typeText(m, "/conf")
	if m.sug == nil || len(m.sug.items) != 1 || m.sug.items[0].insert != "/config" {
		t.Fatal("config completion missing")
	}
	m.command("/help")
	if !strings.Contains(m.blocks[len(m.blocks)-1].text, "/config") {
		t.Fatal("config help missing")
	}
}

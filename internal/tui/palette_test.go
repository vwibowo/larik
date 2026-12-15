package tui

import (
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"larik/internal/agent"
	"larik/internal/checkpoint"
	"larik/internal/config"
	"larik/internal/llm/openaicompat"
	"larik/internal/permission"
	"larik/internal/session"
	"larik/internal/status"
	"larik/internal/tools"
)

// testModel is a TUI model around an agent that is never run.
func testModel(t *testing.T) *model {
	t.Helper()
	dir := t.TempDir()
	return testModelAt(t, dir, dir)
}

// testModelAt is testModel working in dir, keeping its session,
// checkpoints and config under state.
func testModelAt(t *testing.T, dir, state string) *model {
	t.Helper()
	t.Setenv(status.TabEnv, "")
	sess, err := session.Create(filepath.Join(state, "sessions"), session.Meta{Cwd: dir, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sess.Close() })
	a := agent.New(agent.Options{
		Provider:    openaicompat.New("ollama", "", "http://127.0.0.1:1/v1"),
		Model:       "m",
		Cwd:         dir,
		Tools:       tools.Default(),
		Perms:       permission.NewChecker(permission.ModeBuild, permission.Rules{}, dir),
		Session:     sess,
		Checkpoints: checkpoint.New(filepath.Join(state, "ckpt"), dir),
	})
	cfg := &config.Config{Cwd: dir, ConfigDir: filepath.Join(state, "config"), Providers: map[string]config.ProviderConfig{}}
	return newModel(Options{Agent: a, Config: cfg})
}

func typeText(m *model, s string) {
	for _, r := range s {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func paletteLabels(m *model) []string {
	var out []string
	for _, it := range m.palette.visible() {
		out = append(out, it.label)
	}
	return out
}

func TestPaletteFiltersAndRanksExactFirst(t *testing.T) {
	m := testModel(t)
	typeText(m, "/mo")
	// Prefix matches lead; /memory only contains "mo", so it follows them.
	if got := paletteLabels(m); len(got) != 3 || got[0] != "/model" || got[1] != "/mode" || got[2] != "/memory" {
		t.Fatalf("/mo: %v", got)
	}
	typeText(m, "de")
	if got := paletteLabels(m); got[0] != "/mode" {
		t.Fatalf("an exact match should lead: %v", got)
	}
	m.Update(press(tea.KeyTab))
	if m.input.Value() != "/mode " || m.palette != nil {
		t.Fatalf("tab should complete and close: %q %v", m.input.Value(), m.palette != nil)
	}
}

func TestPaletteEnterRunsOrCompletes(t *testing.T) {
	m := testModel(t)
	m.opts.SessionDir = filepath.Join(m.opts.Config.Cwd, "sessions")
	typeText(m, "/sess")
	m.Update(press(tea.KeyEnter))
	if m.sessionPick == nil || m.input.Value() != "" {
		t.Fatalf("/sessions should open the session picker, got input %q", m.input.Value())
	}
	m.Update(press(tea.KeyEscape))

	m.input.Reset()
	m.syncPalette()
	typeText(m, "/mod")
	m.Update(press(tea.KeyDown)) // /model → /mode
	m.Update(press(tea.KeyEnter))
	if m.modePick == nil || m.input.Value() != "" {
		t.Fatalf("enter on /mode should run it and open the mode picker")
	}
	m.Update(typedKey('3'))
	if m.modePick != nil || m.agent.Perms().Mode() != permission.ModePlan {
		t.Fatalf("3 should pick plan mode, got %s", m.agent.Perms().Mode())
	}
}

func TestConfigPaletteSuggestsSettingNamesAndCurrentValues(t *testing.T) {
	m := testModel(t)
	typeText(m, "/config noti")
	got := paletteLabels(m)
	if len(got) != 1 || got[0] != "/config notifications=" {
		t.Fatalf("editable config key suggestions = %v", got)
	}
	item := m.palette.visible()[0]
	if !strings.Contains(item.detail, "current: Off") || item.note != "off|bell|desktop" {
		t.Fatalf("suggestion should show its current value and accepted values: %+v", item)
	}
	m.Update(press(tea.KeyEnter))
	if m.input.Value() != "/config notifications=" || m.palette != nil {
		t.Fatalf("enter should complete an editable setting for its value: %q", m.input.Value())
	}
}

func TestConfigPaletteOpensNativeWebEditor(t *testing.T) {
	m := testModel(t)
	typeText(m, "/config web_search")
	rows := m.palette.visible()
	if len(rows) != 1 || rows[0].label != "/config web_search" || rows[0].note != "/config web-search" {
		t.Fatalf("native editor suggestion = %+v", rows)
	}
	m.Update(press(tea.KeyEnter))
	if m.settings == nil || m.settings.endpoint == nil || m.settings.endpoint.kind != "web" {
		t.Fatal("/config web_search should open the native editor")
	}
}

func TestConfigPaletteContainsEveryEditableSetting(t *testing.T) {
	m := testModel(t)
	typeText(m, "/config ")
	rows := m.palette.visible()
	want := len(settingSpecs)
	if len(rows) != want {
		t.Fatalf("/config suggestions show %d settings, want %d", len(rows), want)
	}
}

func TestPaletteEscHidesUntilInputChanges(t *testing.T) {
	m := testModel(t)
	typeText(m, "/c")
	m.Update(press(tea.KeyEscape))
	if m.palette != nil || m.input.Value() != "/c" {
		t.Fatal("esc should close the palette and keep the input")
	}
	typeText(m, "o")
	if m.palette == nil {
		t.Fatal("typing again should reopen the palette")
	}
	m.input.SetValue("/usr/bin/env foo")
	m.syncPalette()
	if m.palette != nil {
		t.Fatal("input with a space is not a command being typed")
	}
}

func TestModePickerListsYolo(t *testing.T) {
	m := testModel(t)
	m.openModePicker()
	if n := len(m.modePick.items); n != 4 {
		t.Fatalf("want all 4 modes, got %d", n)
	}
	if it, _ := m.modePick.selected(); it.value != permission.ModeBuild {
		t.Fatalf("cursor should start on the current mode, got %v", it.value)
	}
	m.Update(press(tea.KeyEscape))
	if m.modePick != nil || m.agent.Perms().Mode() != permission.ModeBuild {
		t.Fatal("esc should close without changing the mode")
	}
}

func typedKey(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

package tui

import (
	"testing"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"larik/internal/config"
)

type noopMsg struct{}

func blinks(f *textinput.Model) bool { return f.Styles().Cursor.Blink }

// The composer draws its own cursor, so it must stop blinking itself when the
// terminal (e.g. a Larik Desktop pane) loses the focus, and resume on return.
func TestComposerCursorHoldsStillWhileUnfocused(t *testing.T) {
	m := testModel(t)
	if !m.input.Styles().Cursor.Blink {
		t.Fatal("cursor should blink before the terminal reports focus")
	}
	if !m.View().ReportFocus {
		t.Fatal("view should always ask for focus reports")
	}

	m.Update(tea.BlurMsg{})
	if m.input.Styles().Cursor.Blink {
		t.Fatal("cursor still blinks after blur")
	}
	if !m.input.Focused() {
		t.Fatal("blur must not take keyboard focus from the composer")
	}
	m.applyTheme(!m.isDark)
	if m.input.Styles().Cursor.Blink {
		t.Fatal("theme change restarted blinking while unfocused")
	}

	_, cmd := m.Update(tea.FocusMsg{})
	if !m.input.Styles().Cursor.Blink {
		t.Fatal("cursor should blink again after focus")
	}
	if cmd == nil {
		t.Fatal("focus should return a command restarting the blink")
	}
}

// /config fields, and fields that open while unfocused, hold still too.
func TestConfigFieldsHoldStillWhileUnfocused(t *testing.T) {
	m := testModel(t)
	ti := textinput.New()
	ti.Focus()
	m.settings = &settingsPanel{input: &ti}

	m.Update(tea.BlurMsg{})
	if blinks(&ti) {
		t.Fatal("/config field still blinks after blur")
	}
	if !ti.Focused() {
		t.Fatal("blur must not take keyboard focus from the field")
	}

	// A field opened while unfocused is caught on the next message.
	w, _ := newWizard(m.opts.Config, false)
	w.newField("Key", "", "", true)
	m.wizard = w
	m.Update(noopMsg{})
	if blinks(&w.fields[0]) {
		t.Fatal("field opened while unfocused blinks")
	}

	m.Update(tea.FocusMsg{})
	if !blinks(&ti) || !blinks(&w.fields[0]) {
		t.Fatal("fields should blink again after focus")
	}
}

// The first-run setup wizard runs on its own, so it asks for focus reports
// and holds its fields still itself.
func TestSetupWizardHoldsStillWhileUnfocused(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg, err := config.Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := newWizard(cfg, true)
	w.newField("Key", "", "", true)
	s := &setupModel{w: w, st: newStyles(true), width: 80, height: 24}
	if !s.View().ReportFocus {
		t.Fatal("setup view should ask for focus reports")
	}

	s.Update(tea.BlurMsg{})
	if blinks(&w.fields[0]) {
		t.Fatal("setup field still blinks after blur")
	}
	w.newField("URL", "", "", false)
	s.Update(noopMsg{})
	if blinks(&w.fields[1]) {
		t.Fatal("setup field added while unfocused blinks")
	}

	s.Update(tea.FocusMsg{})
	if !blinks(&w.fields[0]) || !blinks(&w.fields[1]) {
		t.Fatal("setup fields should blink again after focus")
	}
}

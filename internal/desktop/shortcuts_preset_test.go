package desktop

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestKeyboardPresets(t *testing.T) {
	sidebarTestPrefs(t)
	for _, tc := range []struct{ preset, newTab, nextTab string }{
		{"mac", "CmdOrCtrl+T", "CmdOrCtrl+Shift+]"},
		{"windows", "Ctrl+Shift+T", "Ctrl+Tab"},
		{"linux", "Ctrl+Shift+T", "Ctrl+PageDown"},
	} {
		t.Run(tc.preset, func(t *testing.T) {
			prefs.KeyboardPreset = tc.preset
			if got := effectiveAccel(&cmdNewTab); got != tc.newTab {
				t.Fatalf("New Tab = %q, want %q", got, tc.newTab)
			}
			if got := effectiveAccel(&cmdNextTab); got != tc.nextTab {
				t.Fatalf("Next Tab = %q, want %q", got, tc.nextTab)
			}
			for _, cmd := range commands {
				if acc := effectiveAccel(cmd); acc != "" {
					if _, _, ok := parseCustomShortcut(acc); !ok {
						t.Errorf("cannot dispatch %s: %q", cmd.Title, acc)
					}
				}
			}
		})
	}
}

func TestKeyboardPresetPersistenceAndOverride(t *testing.T) {
	sidebarTestPrefs(t)
	decoded, err := decodeSettings([]byte(`{"keyboardPreset":"mac","shortcuts":{"New Tab":"CmdOrCtrl+Shift+J"}}`))
	if err != nil {
		t.Fatal(err)
	}
	prefs = decoded
	if prefs.KeyboardPreset != "mac" || effectiveAccel(&cmdNewTab) != "CmdOrCtrl+Shift+J" {
		t.Fatalf("lost preset or override: %+v", prefs)
	}
	delete(prefs.Shortcuts, "New Tab")
	if effectiveAccel(&cmdNewTab) != "CmdOrCtrl+T" {
		t.Fatal("reset did not restore selected preset")
	}
	decoded, err = decodeSettings([]byte(`{"keyboardPreset":"unknown"}`))
	if err != nil || decoded.KeyboardPreset != "" {
		t.Fatalf("invalid preset did not fall back to system: %+v, %v", decoded, err)
	}
}

func TestKeyboardPresetVisibleInSettings(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	tt := ui.NewTester(a.settingsView, 1000, 700)
	if err := tt.Click("Keyboard Shortcuts"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Keyboard preset") || !tt.HasText("System default") {
		t.Fatal("keyboard preset selector is missing")
	}
	if err := tt.Click("System default"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("macOS"); err != nil {
		t.Fatal(err)
	}
	if prefs.KeyboardPreset != "mac" || effectiveAccel(&cmdNewTab) != "CmdOrCtrl+T" {
		t.Fatal("selecting macOS did not apply its bindings")
	}
	data, err := os.ReadFile(settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	saved, err := decodeSettings(data)
	if err != nil || saved.KeyboardPreset != "mac" {
		t.Fatal("selected preset was not saved")
	}
}

package desktop

import (
	"encoding/json"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSettingsPaneSectionsFollowRegistry(t *testing.T) {
	want := []string{"App", "Themes", "Terminal", "Workspace", "Browser", "Files", "Database", "Agents", "Keyboard Shortcuts"}
	if len(settingsEntries) != len(want) {
		t.Fatalf("Settings sections: got %d, want %d", len(settingsEntries), len(want))
	}
	for i, title := range want {
		if settingsEntries[i].title != title || settingsEntries[i].render == nil {
			t.Fatalf("Settings section %d: %+v", i, settingsEntries[i])
		}
	}
	for _, plugin := range panePlugins.All() {
		entry := settingsEntries[plugin.Settings.Order]
		if entry.title != plugin.Name || entry.group != plugin.Settings.Group || entry.keywords != plugin.Settings.Keywords {
			t.Fatalf("Settings metadata differs for %s: %+v", plugin.Kind, entry)
		}
	}
}

func TestSettingsNavigationAndLayout(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{}
	tt := ui.NewTester(a.settingsView, 920, 630)
	if err := tt.Click("Browser"); err != nil {
		t.Fatal(err)
	}
	if a.settingsSection != 4 || !tt.HasText("Default search engine") {
		t.Fatal("Browser settings were not shown")
	}
	if dir := os.Getenv("LARIK_SETTINGS_SCREENSHOT_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "settings-browser-light.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	tt.SetDark(true)
	tt.SetSize(760, 560)
	if !tt.HasText("Default search engine") {
		t.Fatal("narrow dark Browser settings disappeared")
	}
	if dir := os.Getenv("LARIK_SETTINGS_SCREENSHOT_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "settings-browser-dark-narrow.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if err := tt.Click("Themes"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Light themes") {
		t.Fatal("theme gallery was not shown")
	}
	if dir := os.Getenv("LARIK_SETTINGS_SCREENSHOT_DIR"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "settings-themes-dark-narrow.png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	if err := tt.Click("Search settings"); err != nil {
		t.Fatal(err)
	}
	tt.Type("database")
	if a.settingsSection != 6 || !tt.HasText("Rows per page") {
		t.Fatal("settings search did not navigate to Database")
	}
}

func TestShortcutRecorder(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{}
	tt := ui.NewTester(a.settingsView, 920, 630)
	if err := tt.Click("Keyboard Shortcuts"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Change shortcut for New Tab"); err != nil {
		t.Fatal(err)
	}
	mods := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mods = ui.Cmd
	}
	tt.Key(mods|ui.Shift, ui.KeyK)
	if got := prefs.Shortcuts["New Tab"]; got != "CmdOrCtrl+Shift+K" {
		t.Fatalf("recorded %q", got)
	}
	if !tt.HasText(shortcutLabel("CmdOrCtrl+Shift+K")) {
		t.Fatal("custom shortcut is not visible")
	}
	if err := tt.Click("Reset all"); err != nil {
		t.Fatal(err)
	}
	if len(prefs.Shortcuts) != 0 {
		t.Fatalf("reset retained bindings: %+v", prefs.Shortcuts)
	}
}

func TestExpandedSettingsDefaultsAndValidation(t *testing.T) {
	p, err := decodeSettings([]byte(`{"fontSize":13,"browserEnabled":false,"resumeAgents":false,"searchEngine":"invalid","scrollSpeed":20,"desktopOpacity":2,"newTabPlacement":"invalid","shortcuts":{"Missing":"CmdOrCtrl+K"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if p.FontSize != 13 || p.browserOn() || p.resumeAgentsOn() || p.SearchEngine != "duckduckgo" || p.ScrollSpeed != 1 || p.DesktopOpacity != 1 || p.NewTabPlacement != "after-current" || len(p.Shortcuts) != 0 {
		t.Fatalf("decoded settings: %+v", p)
	}
	legacy, err := decodeSettings([]byte(`{"fontSize":12}`))
	if err != nil {
		t.Fatal(err)
	}
	if !legacy.browserOn() || !legacy.resumeAgentsOn() || legacy.ScrollSpeed != 1 || legacy.DesktopOpacity != 1 {
		t.Fatalf("legacy defaults: %+v", legacy)
	}
	transparent, err := decodeSettings([]byte(`{"desktopOpacity":0.65}`))
	if err != nil || transparent.DesktopOpacity != 0.65 {
		t.Fatalf("desktop opacity: %+v, %v", transparent, err)
	}
	tooLow, err := decodeSettings([]byte(`{"desktopOpacity":0.2}`))
	if err != nil || tooLow.DesktopOpacity != 1 {
		t.Fatalf("invalid desktop opacity: %+v, %v", tooLow, err)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	round, err := decodeSettings(b)
	if err != nil || round.browserOn() || round.resumeAgentsOn() {
		t.Fatalf("round trip: %+v, %v", round, err)
	}
}

func TestBrowserSearchEnginePreference(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	for engine, want := range map[string]string{
		"duckduckgo": "https://duckduckgo.com/?q=two+words",
		"google":     "https://www.google.com/search?q=two+words",
		"bing":       "https://www.bing.com/search?q=two+words",
	} {
		prefs.SearchEngine = engine
		if got := browserURL("two words"); got != want {
			t.Errorf("%s: %q", engine, got)
		}
		if got := browserURL("example.com"); got != "https://example.com" {
			t.Errorf("address changed: %q", got)
		}
	}
}

func TestDisabledBrowserKeepsSavedPanes(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	disabled := false
	prefs.BrowserEnabled = &disabled
	a := &App{}
	p := &Pane{empty: true}
	a.startBrowserSaved(p, &savedBrowser{URL: "https://example.com"})
	if p.browserState() == nil || p.browserState().URL != "https://example.com" {
		t.Fatal("saved browser pane was lost")
	}
	a.newBrowserTab()
	if len(a.tabs) != 0 {
		t.Fatal("new browser tab opened while Browser disabled")
	}
}

func TestBrowserDownloadChoices(t *testing.T) {
	folder := t.TempDir()
	called := false
	choose := func(name string) (string, error) { called = true; return filepath.Join(folder, name), nil }
	path, canceled, err := browserDownloadDestination(true, folder, "report.txt", choose)
	if err != nil || canceled || !called || path != filepath.Join(folder, "report.txt") {
		t.Fatalf("prompted download: %q %v %v", path, canceled, err)
	}
	path, canceled, err = browserDownloadDestination(true, folder, "report.txt", func(string) (string, error) { return "", nil })
	if err != nil || !canceled || path != "" {
		t.Fatal("canceling save dialog did not cancel download")
	}
	called = false
	path, canceled, err = browserDownloadDestination(false, folder, "report.txt", choose)
	defer releaseDownloadPath(path)
	if err != nil || canceled || called || path != filepath.Join(folder, "report.txt") {
		t.Fatalf("folder download: %q %v %v", path, canceled, err)
	}
}

func TestTerminalThemeSelection(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	prefs.LightTerminalTheme, prefs.DarkTerminalTheme = "3024 Day", "3024 Night"
	light, dark := selectedTerminalThemes()
	if light == lightTerm || dark == darkTerm || light.Background == dark.Background {
		t.Fatal("selected Ghostty themes were not applied")
	}
	decoded, err := decodeSettings([]byte(`{"lightTerminalTheme":"missing-theme","darkTerminalTheme":"3024 Night"}`))
	if err != nil || decoded.LightTerminalTheme != "" || decoded.DarkTerminalTheme != "3024 Night" {
		t.Fatalf("theme validation: %+v, %v", decoded, err)
	}
}

func TestWorkspacePlacementAndEqualize(t *testing.T) {
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	a := &App{}
	a.newTab("/tmp")
	first := a.tabs[0]
	a.newTab("/tmp")
	a.selectTab(0)
	prefs.NewTabPlacement = "end"
	a.newTab("/tmp")
	if a.tabs[0] != first || a.active != 2 {
		t.Fatalf("end placement: active=%d", a.active)
	}
	a.selectTab(0)
	prefs.NewTabPlacement = "after-current"
	a.newTab("/tmp")
	if a.active != 1 {
		t.Fatalf("after current: active=%d", a.active)
	}
	a.split(false)
	a.tab().Root.Ratio = 0.8
	prefs.EqualizeOnSplit = true
	a.split(false)
	if a.tab().Root.Ratio == 0.8 {
		t.Fatal("split did not equalize existing layout")
	}
}

func TestCustomShortcutCaptureAndValidation(t *testing.T) {
	mods := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mods = ui.Cmd
	}
	acc, err := capturedShortcut(mods|ui.Shift, ui.KeyK)
	if err != nil || acc != "CmdOrCtrl+Shift+K" {
		t.Fatalf("capture: %q, %v", acc, err)
	}
	gotMods, key, ok := parseCustomShortcut(acc)
	if !ok || gotMods != mods|ui.Shift || key != ui.KeyK {
		t.Fatalf("parse: %v %v %v", gotMods, key, ok)
	}
	if _, err := capturedShortcut(mods, ui.KeyQ); err == nil {
		t.Fatal("accepted reserved quit shortcut")
	}
	if _, err := capturedShortcut(0, ui.KeyK); err == nil {
		t.Fatal("accepted unmodified key")
	}
	validated := validatedShortcuts(map[string]string{"New Tab": acc, "Settings…": "bad", "unknown": acc})
	if len(validated) != 1 || validated["New Tab"] != acc {
		t.Fatalf("validated: %+v", validated)
	}
	if got := validatedShortcuts(map[string]string{"New Tab": "CmdOrCtrl+Shift+K", "Settings…": "CmdOrCtrl+Shift+K"}); len(got) != 0 {
		t.Fatalf("duplicate shortcuts retained: %+v", got)
	}
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	prefs.Shortcuts = map[string]string{"New Tab": acc}
	if other := (&App{}).shortcutConflict(&cmdSettings, acc); !strings.Contains(other, "New Tab") {
		t.Fatalf("conflict: %q", other)
	}
}

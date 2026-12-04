package rexapp

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rexapp/internal/rex"
)

// Pane defaults are copied into new panes and saved with the layout.
type settings struct {
	Appearance          string  `json:"appearance,omitempty"`
	FontSize            float32 `json:"fontSize,omitempty"` // legacy key; now the terminal default
	WindowBlur          bool    `json:"windowBlur"`
	SidebarHidden       bool    `json:"sidebarHidden,omitempty"`
	SidebarWidth        float32 `json:"sidebarWidth,omitempty"`
	BrowserZoom         float64 `json:"browserZoom"`
	DownloadFolder      string  `json:"downloadFolder,omitempty"`
	FilesShowHidden     bool    `json:"filesShowHidden"`
	FilesShowIgnored    bool    `json:"filesShowIgnored"`
	FilesWrap           bool    `json:"filesWrap"`
	DatabasePageSize    int     `json:"databasePageSize"`
	DatabaseShowBrowser bool    `json:"databaseShowBrowser"`
}

const defaultFontSize = 11.6

var prefs = defaultSettings()

func defaultSettings() settings {
	return settings{FontSize: defaultFontSize, WindowBlur: true, SidebarWidth: defaultSidebarWidth, BrowserZoom: 1,
		DatabasePageSize: 100, DatabaseShowBrowser: true}
}

func settingsPath() string { return filepath.Join(rex.Dir(), "settings.json") }

func decodeSettings(b []byte) (settings, error) {
	p := defaultSettings()
	if err := json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if p.Appearance != "" && p.Appearance != "light" && p.Appearance != "dark" {
		p.Appearance = ""
	}
	if p.FontSize < 6 || p.FontSize > 40 {
		p.FontSize = defaultFontSize
	}
	if p.SidebarWidth < sidebarMinWidth || p.SidebarWidth > sidebarMaxWidth {
		p.SidebarWidth = defaultSidebarWidth
	}
	if p.BrowserZoom < 0.25 || p.BrowserZoom > 5 {
		p.BrowserZoom = 1
	}
	switch p.DatabasePageSize {
	case 25, 50, 100, 250, 500:
	default:
		p.DatabasePageSize = 100
	}
	if p.DownloadFolder != "" && !filepath.IsAbs(p.DownloadFolder) {
		p.DownloadFolder = ""
	}
	return p, nil
}

func loadSettings() {
	prefs = defaultSettings()
	if b, err := os.ReadFile(settingsPath()); err == nil {
		if decoded, err := decodeSettings(b); err == nil {
			prefs = decoded
		}
	}
	applyAppearance()
}

func saveSettings() error {
	b, err := json.MarshalIndent(prefs, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(rex.Dir(), 0o700); err != nil {
		return err
	}
	path := settingsPath()
	tmp, err := os.CreateTemp(rex.Dir(), "settings-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err = tmp.Chmod(0o600); err == nil {
		_, err = tmp.Write(b)
	}
	if err == nil {
		err = tmp.Close()
	} else {
		tmp.Close()
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func applyAppearance() {
	switch prefs.Appearance {
	case "light":
		mygo.Theme.SetSource(mygo.ThemeLight)
	case "dark":
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}

func (a *App) savePreferences() {
	if err := saveSettings(); err != nil {
		a.settingsError = fmt.Sprintf("Could not save settings: %v", err)
	} else {
		a.settingsError = ""
	}
	if a.settingsWin != nil {
		a.settingsWin.Invalidate()
	}
}

func (a *App) setAppearance(v string) {
	prefs.Appearance = v
	applyAppearance()
	for value, item := range a.appearanceMenus {
		item.SetChecked(value == v)
	}
	a.savePreferences()
}

func (a *App) setWindowBlur(on bool) {
	prefs.WindowBlur = on
	if a.win != nil {
		a.win.SetVibrancy(desktopWindowVibrancy())
		a.win.Invalidate()
	}
	if a.settingsWin != nil {
		a.settingsWin.SetVibrancy(windowVibrancy())
		a.settingsWin.Invalidate()
	}
	a.savePreferences()
}

func windowVibrancy() mygo.Vibrancy {
	if prefs.WindowBlur && runtime.GOOS != "linux" {
		return mygo.VibrancyUnderWindow
	}
	return mygo.VibrancyNone
}

func desktopWindowVibrancy() mygo.Vibrancy {
	if prefs.WindowBlur && runtime.GOOS != "linux" {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

func (a *App) toggleSidebar() {
	prefs.SidebarHidden = !prefs.SidebarHidden
	a.savePreferences()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) setDefaultFontSize(size float32) {
	prefs.FontSize = min(max(size, 6), 40)
	a.savePreferences()
}

// setFontSize changes only the focused terminal. Settings changes the default.
func (a *App) setFontSize(size float32) {
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.term != nil {
		p := t.Focus
		p.fontSize = min(max(size, 6), 40)
		font := termFont
		font.Size = p.fontSize
		p.term.SetFont(font)
		a.changed()
	}
}

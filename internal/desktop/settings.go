package desktop

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"

	"larik/internal/desktop/rex"
	"larik/internal/desktop/team"
)

// Pane defaults are copied into new panes and saved with the layout.
type settings struct {
	Appearance string `json:"appearance,omitempty"`
	// Theme is the id of the theme that colors the window and its panes; ""
	// is Larik's own.
	Theme           string  `json:"theme,omitempty"`
	FontSize        float32 `json:"fontSize,omitempty"` // legacy key; now the terminal default
	CopyOnSelect    bool    `json:"copyOnSelect,omitempty"`
	ScrollSpeed     float32 `json:"scrollSpeed,omitempty"`
	ResumeAgents    *bool   `json:"resumeAgents,omitempty"`
	AgentNotify     string  `json:"agentNotify,omitempty"` // "", "always" or "off"
	WindowBlur      bool    `json:"windowBlur"`
	DesktopOpacity  float64 `json:"desktopOpacity"`
	NewTabPlacement string  `json:"newTabPlacement,omitempty"`
	EqualizeOnSplit bool    `json:"equalizeOnSplit,omitempty"`
	// UndoCloseSeconds is how long a closed terminal can come back with
	// Reopen Closed Pane; 0 ends it at once.
	UndoCloseSeconds int `json:"undoClose"`
	// HideSingleTab hides the tab strip while the window has one tab.
	HideSingleTab bool `json:"hideSingleTab,omitempty"`
	// CloseNoConfirm closes panes and tabs in which programs run without
	// asking first.
	CloseNoConfirm bool `json:"closeNoConfirm,omitempty"`
	// TeamNoConfirm quits while the AI team has work without asking
	// first.
	TeamNoConfirm bool `json:"teamNoConfirm,omitempty"`
	// TaskBoardKanban shows Task Boards as columns of cards, a kanban,
	// rather than a list of sections.
	TaskBoardKanban     bool              `json:"taskBoardKanban,omitempty"`
	SidebarHidden       bool              `json:"sidebarHidden,omitempty"`
	SidebarWidth        float32           `json:"sidebarWidth,omitempty"`
	BrowserZoom         float64           `json:"browserZoom"`
	BrowserEnabled      *bool             `json:"browserEnabled,omitempty"`
	SearchEngine        string            `json:"searchEngine,omitempty"`
	TerminalLinksInApp  bool              `json:"terminalLinksInApp,omitempty"`
	AskDownloadLocation bool              `json:"askDownloadLocation,omitempty"`
	DownloadFolder      string            `json:"downloadFolder,omitempty"`
	FilesShowHidden     bool              `json:"filesShowHidden"`
	FilesShowIgnored    bool              `json:"filesShowIgnored"`
	FilesWrap           bool              `json:"filesWrap"`
	DatabasePageSize    int               `json:"databasePageSize"`
	DatabaseShowBrowser bool              `json:"databaseShowBrowser"`
	DatabaseTimeout     int               `json:"databaseTimeout,omitempty"`
	Shortcuts           map[string]string `json:"shortcuts,omitempty"`
	KeyboardPreset      string            `json:"keyboardPreset,omitempty"`
	// Launchers are the user's own buttons of the empty pane.
	Launchers []launcher `json:"launchers,omitempty"`
	// Team is the Workspace's AI team; nil is the default one.
	Team *team.Config `json:"team,omitempty"`
	// Machines are the other machines the user added by hand, and
	// HiddenHosts the hosts of ~/.ssh/config left out of the picker.
	Machines []machine `json:"machines,omitempty"`
	// TrayHidden leaves Desktop's icon out of the menu bar: closing the
	// window then ends the app as before, its sessions running on.
	TrayHidden bool `json:"trayHidden,omitempty"`
	// QuitKeepsTray makes ⌘Q close the window and leave Desktop in the
	// menu bar (macOS); the menu bar's Quit then ends it.
	QuitKeepsTray bool     `json:"quitKeepsTray,omitempty"`
	HiddenHosts   []string `json:"hiddenHosts,omitempty"`
}

const defaultFontSize = 11.6

var prefs = defaultSettings()

func defaultSettings() settings {
	resume, browser := true, true
	return settings{FontSize: defaultFontSize, WindowBlur: true, DesktopOpacity: 1, SidebarWidth: defaultSidebarWidth, BrowserZoom: 1,
		DatabasePageSize: 100, DatabaseShowBrowser: true, DatabaseTimeout: 10, ScrollSpeed: 1, ResumeAgents: &resume, UndoCloseSeconds: defaultUndoClose,
		BrowserEnabled: &browser, SearchEngine: "duckduckgo", NewTabPlacement: "after-current"}
}

func (p settings) browserOn() bool      { return p.BrowserEnabled == nil || *p.BrowserEnabled }
func (p settings) resumeAgentsOn() bool { return p.ResumeAgents == nil || *p.ResumeAgents }

func (a *App) applyTerminalSettings() {
	light, dark := selectedTerminalThemes()
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.terminal() == nil {
				continue
			}
			p.terminal().SetTheme(light, dark)
			p.terminal().SetScrollMultiplier(terminal.ScrollMultiplier{Precision: prefs.ScrollSpeed, Discrete: 3 * prefs.ScrollSpeed})
			copyMode := terminal.CopyOnSelectNone
			if prefs.CopyOnSelect {
				copyMode = terminal.CopyOnSelectClipboard
			}
			p.terminal().SetCopyOnSelect(copyMode)
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func settingsPath() string { return filepath.Join(rex.Dir(), "settings-v2.json") }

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
	if p.Team != nil {
		p.Team.UpgradeRoles()
	}
	if p.ScrollSpeed < 0.25 || p.ScrollSpeed > 4 {
		p.ScrollSpeed = 1
	}
	if math.IsNaN(p.DesktopOpacity) || p.DesktopOpacity < 0.3 || p.DesktopOpacity > 1 {
		p.DesktopOpacity = 1
	}
	if p.ResumeAgents == nil {
		v := true
		p.ResumeAgents = &v
	}
	if p.BrowserEnabled == nil {
		v := true
		p.BrowserEnabled = &v
	}
	switch p.AgentNotify {
	case agentNotifyInactive, agentNotifyAlways, agentNotifyOff:
	default:
		p.AgentNotify = agentNotifyInactive
	}
	if !slices.ContainsFunc(undoCloseChoices, func(c struct {
		label   string
		seconds int
	}) bool {
		return c.seconds == p.UndoCloseSeconds
	}) {
		p.UndoCloseSeconds = defaultUndoClose
	}
	if p.NewTabPlacement != "after-current" && p.NewTabPlacement != "end" {
		p.NewTabPlacement = "after-current"
	}
	switch p.SearchEngine {
	case "duckduckgo", "google", "bing":
	default:
		p.SearchEngine = "duckduckgo"
	}
	if p.Theme == larikThemeID || themeByID(p.Theme).id != p.Theme {
		p.Theme = ""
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
	switch p.DatabaseTimeout {
	case 10, 30, 60, 300:
	default:
		p.DatabaseTimeout = 10
	}
	if p.DownloadFolder != "" && !filepath.IsAbs(p.DownloadFolder) {
		p.DownloadFolder = ""
	}
	p.Shortcuts = validatedShortcuts(p.Shortcuts)
	switch p.KeyboardPreset {
	case "", "mac", "linux", "windows":
	default:
		p.KeyboardPreset = ""
	}
	p.Machines = validMachines(p.Machines)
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
	publishTeam()
}

func saveSettings() error {
	publishTeam()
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

// setTheme chooses the theme that colors the windows and the terminals.
func (a *App) setTheme(id string) {
	if id == larikThemeID {
		id = ""
	}
	prefs.Theme = id
	if a.win != nil {
		a.win.SetVibrancy(desktopWindowVibrancy())
	}
	if a.settingsWin != nil {
		a.settingsWin.SetVibrancy(windowVibrancy())
		a.settingsWin.Invalidate()
	}
	a.applyTerminalSettings()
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

func (a *App) setDesktopOpacity(opacity float64) {
	prefs.DesktopOpacity = math.Round(min(max(opacity, 0.3), 1)*100) / 100
	if a.win != nil {
		a.win.SetVibrancy(desktopWindowVibrancy())
		a.win.SetOpacity(prefs.DesktopOpacity)
		a.win.Invalidate()
	}
	a.savePreferences()
}

func windowVibrancy() mygo.Vibrancy {
	if !activeTheme().isLarik() {
		return mygo.VibrancyNone // a theme's face is opaque
	}
	if prefs.WindowBlur && runtime.GOOS != "linux" {
		return mygo.VibrancyUnderWindow
	}
	return mygo.VibrancyNone
}

func desktopWindowVibrancy() mygo.Vibrancy {
	if !prefs.WindowBlur || !activeTheme().isLarik() {
		return mygo.VibrancyNone
	}
	switch runtime.GOOS {
	case "darwin":
		if prefs.DesktopOpacity < 1 {
			return mygo.VibrancyUnderWindow
		}
		return mygo.VibrancySidebar
	case "windows":
		if prefs.DesktopOpacity < 1 {
			return mygo.VibrancyAcrylic
		}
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

// searchPanes shows the sidebar and gives its search the focus; a window
// too narrow for the sidebar opens the command palette, which finds panes
// too.
func (a *App) searchPanes() {
	if a.windowWidth > 0 && a.windowWidth < sidebarMinRoom {
		a.openPalette()
		return
	}
	if prefs.SidebarHidden {
		a.toggleSidebar()
	}
	a.searchFocus = true
	a.focusReq = nil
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
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.terminal() != nil {
		p := t.Focus
		p.terminalState().FontSize = min(max(size, 6), 40)
		font := termFont
		font.Size = p.terminalFontSize()
		p.terminal().SetFont(font)
		a.changed()
	}
}

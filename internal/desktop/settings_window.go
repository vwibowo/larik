package desktop

import (
	"fmt"
	"larik/internal/desktop/skill"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	browserplugin "larik/internal/desktop/plugins/browser"
	databaseplugin "larik/internal/desktop/plugins/database"
	filesplugin "larik/internal/desktop/plugins/files"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

type settingsEntry struct {
	title, group, keywords string
	order                  int
	render                 func(*App)
}

var settingsEntries = buildSettingsEntries()

func buildSettingsEntries() []settingsEntry {
	entries := []settingsEntry{
		{"App", "General", "window blur translucent transparent background sidebar opacity", 0, (*App).windowSettings},
		{"Themes", "General", "appearance theme system light dark ghostty color palette", 1, (*App).appearanceSettings},
		{"Workspace", "Workspace", "tab placement after current end split equalize launcher launchers button script run command url empty new pane custom project", 3, (*App).workspaceSettings},
		{"Agents", "Agents", "agents skills codex claude install integration grant access", 7, (*App).agentSettings},
		{"Keyboard Shortcuts", "Keyboard & Advanced", "keyboard shortcut keys commands reset customize binding", 9, (*App).shortcutSettings},
	}
	views := map[string]func(*App){
		"terminal": (*App).terminalSettings,
		"browser":  (*App).browserSettings,
		"files":    (*App).filesSettings,
		"database": (*App).databaseSettings,
		"tasks":    (*App).teamSettings,
	}
	for _, plugin := range panePlugins.All() {
		view := views[plugin.Kind]
		if view == nil || plugin.Settings.Group == "" {
			panic("pane plugin has no Settings view: " + plugin.Kind)
		}
		entries = append(entries, settingsEntry{plugin.Name, plugin.Settings.Group, plugin.Settings.Keywords, plugin.Settings.Order, view})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	for i := 1; i < len(entries); i++ {
		if entries[i-1].order == entries[i].order {
			panic("duplicate Desktop Settings order")
		}
	}
	return entries
}

func (a *App) openSettings() {
	if a.settingsAgentName == "" {
		a.settingsAgentName = "other-agent"
	}
	if a.settingsWin != nil {
		a.settingsWin.Show()
		a.settingsWin.Focus()
		return
	}
	opts := mygo.WindowOptions{Title: "Settings", Width: 1000, Height: 700,
		MinWidth: 700, MinHeight: 500, MaxWidth: 1400, MaxHeight: 950,
		DisableFullScreen: true, Hidden: true, StateKey: "settings-v3", Transparent: true,
		Vibrancy: windowVibrancy(), Content: ui.View(a.settingsView)}
	if runtime.GOOS == "darwin" {
		opts.TitleBarStyle = mygo.TitleBarHidden
		opts.TrafficLightPosition = &mygo.Point{X: 20, Y: 24}
	}
	w := mygo.NewWindow(opts)
	a.settingsWin = w
	w.OnFocus(func() { a.keepMainVibrant(true) })
	w.OnBlur(func() { a.keepMainVibrant(false) })
	w.OnClosed(func() {
		a.keepMainVibrant(false)
		a.settingsRecording = ""
		a.refreshMenuShortcuts()
		if a.settingsWin == w {
			a.settingsWin = nil
		}
	})
	w.Show()
	w.Focus()
	a.keepMainVibrant(true)
}

// macOS normally fades an unfocused window's vibrancy to opaque gray. Keep
// the main window translucent while the separate Settings window has focus.
func (a *App) keepMainVibrant(settingsFocused bool) {
	if runtime.GOOS == "darwin" && a.win != nil {
		a.win.SetActiveAppearance(settingsFocused)
	}
}

// settingsLook is what the Settings window's elements are made for.
type settingsLook struct {
	theme       string
	dark, glass bool
}

func (a *App) settingsView() {
	c := ui.Current()
	rev := a.revision()
	// The root does not see the window's overlays, and this window is not
	// the main one: its input bumps the revision too.
	c.Root().ObserveInput(func(ui.InputEvent) { a.bump() })
	ui.Watch(pane.Live(rev, func() string { return activeTheme().id }), func(string, string) { applyDesktopTheme() })
	ui.DynamicOn(func() settingsLook {
		rev.Track()
		return settingsLook{activeTheme().id, c.Theme().Dark, windowVibrancy() != mygo.VibrancyNone}
	}, func(look settingsLook) { a.settingsBody(look) })
}

func (a *App) settingsBody(look settingsLook) {
	c := ui.Current()
	rev := a.revision()
	themed := look.theme != "" && !activeTheme().isLarik()
	background, sidebar := style.Hex("#f5f5f7"), style.Hex("#e9e9ee")
	if look.dark {
		background, sidebar = style.Hex("#1c1c1e"), style.Hex("#252529")
	}
	if themed {
		background, sidebar = style.Palette.Background, colorsOf().panel
	} else if look.glass {
		if look.dark {
			background = style.RGBA(28, 28, 30, 195)
			sidebar = style.RGBA(38, 38, 40, 185)
		} else {
			background = style.RGBA(245, 245, 247, 195)
			sidebar = style.RGBA(235, 235, 241, 170)
		}
	}
	c.Root().Style(style.Background(background))
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(220), style.Height(style.Fill), style.Padding(0, 12, 18, 12), style.Gap(0), style.Background(sidebar), style.BorderColor(style.Palette.
			Border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
			ui.Box().Style(style.Width(style.Fill), style.Height(70)).DragWindow()
			ui.SearchField(pane.Ptr(rev, &a.settingsSearch)).
				Placeholder("Search settings").
				OnChange(func() {
					for i := range settingsEntries {
						if settingsMatches(i, a.settingsSearch) {
							a.settingsSection = i
							break
						}
					}
					a.bump()
				}).Key("settings-search").
				Style(style.Width(style.Fill), style.Height(29)).Label("Search settings")

			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(pane.Live(rev, func() string { return a.settingsSearch }), func(query string) {
					group, visible := "", 0
					for i, entry := range settingsEntries {
						if !settingsMatches(i, query) {
							continue
						}
						visible++
						currentGroup := entry.group
						if query != "" {
							currentGroup = "Results"
						}
						if currentGroup != group {
							group = currentGroup
							ui.Text(group).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(18, 8, 6, 8))
						}
						chosen := style.Hex("#c7dcf7")
						if themed {
							chosen = style.Palette.Accent.Alpha(0.24)
						} else if look.dark {
							chosen = style.Hex("#20568e")
						}
						picked := pane.Bool(rev, func() bool { return a.settingsSection == i })
						row := ui.Box().Key("settings-section-"+entry.title).Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(6),
							pane.Attr(rev, func() style.Attr {
								if picked() {
									return style.Background(chosen)
								}
								return style.Hover(style.Background(style.Palette.Text.Alpha(0.07)))
							})).Focusable().Role(ui.RoleButton).Label(entry.title)
						row.Children(func() {
							ui.Text(entry.title).Style(style.FontSize(13), style.FontWeight(550), style.TextColor(func() style.Color {
								if picked() && look.dark && !themed {
									return style.Hex("#ffffff")
								}
								return style.Palette.Text
							}))
						})
						row.OnClick(func() {
							a.settingsSection = i
							a.bump()
						})
					}
					if visible == 0 {
						settingsHint("No matching settings")
					}
				})
			})
		})
		ui.ScrollView().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(20, 28), style.Gap(16)).Children(func() {
				ui.Text("Settings").Style(style.FontSize(17), style.FontWeight(style.Bold))
				ui.DynamicOn(pane.Live(rev, func() int { return a.settingsSection }), func(section int) {
					entry := settingsEntries[section]
					ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
						ui.Text(entry.title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
						entry.render(a)
					})
				})
				errText := pane.Live(rev, func() string { return a.settingsError })
				ui.Show(func() bool { return errText() != "" }, func() {
					ui.Text(errText).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				})
				notice := pane.Live(rev, func() string { return a.settingsNotice })
				ui.Show(func() bool { return notice() != "" }, func() {
					ui.Text(notice).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				})
			})
		})
	})
}

func settingsMatches(i int, query string) bool {
	entry := settingsEntries[i]
	choices := strings.Fields(strings.ToLower(entry.title + " " + entry.keywords))
	for _, word := range strings.Fields(strings.ToLower(query)) {
		matched := false
		for _, choice := range choices {
			if strings.HasPrefix(choice, word) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func settingsHint(s string) {
	ui.Text(s).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.MaxWidth(450))
}

func settingsGroup(title string, content func()) {
	c := ui.Current()
	card := style.Hex("#ffffff")
	if c.Theme().Dark {
		card = style.Hex("#2c2c2e")
	}
	if !activeTheme().isLarik() {
		card = colorsOf().panel
	} else if windowVibrancy() != mygo.VibrancyNone {
		if c.Theme().Dark {
			card = style.RGBA(36, 36, 39, 210)
		} else {
			card = style.RGBA(255, 255, 255, 195)
		}
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
		if title != "" {
			ui.Text(title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(0, 2))
		}
		ui.Column().Style(style.Width(style.Fill), style.Background(card), style.Radius(11), style.BorderWidth(1), style.BorderColor(style.Palette.Border)).Children(content)
	})
}

func settingsDivider() {
	ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(style.Palette.Border))
}

func settingsRow(title, description string, control func()) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(550))
			if description != "" {
				settingsHint(description)
			}
		})
		control()
	})
}

func (a *App) settingsChrome() pane.SettingsChrome {
	return pane.SettingsChrome{
		Rev:   a.revision(),
		Group: func(title string, content func()) { settingsGroup(title, content) },
		Row:   func(title, description string, control func()) { settingsRow(title, description, control) },
		RowLive: func(title string, description func() string, control func()) {
			settingsRowLive(a.revision(), title, description, control)
		},
		Divider: func() { settingsDivider() },
		Hint:    func(message string) { settingsHint(message) },
	}
}

// settingsRowLive is settingsRow with a description that follows the
// revision.
func settingsRowLive(rev *pane.Rev, title string, description func() string, control func()) {
	text := pane.Live(rev, description)
	ui.Row().Style(style.Width(style.Fill), style.Padding(14, 16), style.Gap(16), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Text(title).Style(style.FontSize(13), style.FontWeight(550))
			ui.Text(text).Style(style.FontSize(11.5), style.TextColor(style.Palette.TextMuted), style.MaxWidth(450))
		})
		control()
	})
}

// settingsSwitch is a switch of a setting: get reads it, set changes it
// as the user turns it.
func (a *App) settingsSwitch(key, label string, get func() bool, set func(bool)) ui.Element {
	on := pane.Field(a.revision(), get, set)
	return ui.Switch(on, "").Key(key).Label(label)
}

// settingsSelect is a menu of a setting's choices, by their labels.
func (a *App) settingsSelect(key string, labels []string, get func() string, set func(string)) ui.Element {
	choice := pane.Field(a.revision(), get, set)
	return ui.Select(choice, labels).Key(key)
}

func (a *App) windowSettings() {
	settingsGroup("", func() {
		settingsRow("Blurred window background", "Blur the Desktop background where supported; with reduced opacity, blur extends behind the panes.", func() {
			if runtime.GOOS != "linux" {
				a.settingsSwitch("window-blur", "Blurred window background", func() bool { return prefs.WindowBlur }, a.setWindowBlur)
			}
		})
		settingsDivider()
		settingsRow("Desktop opacity", "Set transparency for the entire Desktop window, including pane content.", func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				value := pane.Field(a.revision(), func() float64 { return prefs.DesktopOpacity }, a.setDesktopOpacity)
				ui.Slider(value, 0.3, 1).Key("desktop-opacity").Style(style.Width(160))
				ui.Text(pane.Live(a.revision(), func() string { return fmt.Sprintf("%.0f%%", prefs.DesktopOpacity*100) })).Style(style.FontSize(12))
			})
		})
	})
}

func (a *App) appearanceSettings() {
	rev := a.revision()
	settingsGroup("", func() {
		settingsRow("Appearance", "Choose the app’s color scheme.", func() {
			a.settingsSelect("appearance", []string{"System", "Light", "Dark"},
				func() string {
					return map[string]string{"": "System", "light": "Light", "dark": "Dark"}[prefs.Appearance]
				},
				func(v string) { a.setAppearance(map[string]string{"System": "", "Light": "light", "Dark": "dark"}[v]) }).Style(style.Width(150))
		})
	})
	settingsGroup("Theme", func() {
		settingsRow("Search themes", "A theme colors the window, its panes, and the terminals. Each has a light and a dark kind that Appearance picks between.", func() {
			ui.SearchField(pane.Ptr(rev, &a.settingsThemeSearch)).Placeholder("Search themes").Key("theme-search").Style(style.Width(210))
		})
		settingsDivider()
		ui.DynamicOn(pane.Live(rev, func() string { return a.settingsThemeSearch }), func(query string) {
			a.themeGallery(query)
		})
	})
}

// themeGallery lists the themes as cards that show each as it looks now:
// its panes' face, its text, its accent and the colors of its terminals.
// The Settings window is made anew as the theme changes.
func (a *App) themeGallery(query string) {
	dark := ui.Untrack(ui.Current().Theme).Dark
	chosen := activeTheme().id
	ui.Column().Style(style.Padding(12, 16), style.Gap(9)).Children(func() {
		shown := 0
		ui.Box().Style(style.Columns(style.Repeat(3, style.Fr(1))), style.Gap(8), style.Width(style.Fill)).Children(func() {
			for _, th := range desktopThemes() {
				if query != "" && !strings.Contains(strings.ToLower(th.name), strings.ToLower(query)) {
					continue
				}
				shown++
				id, name := th.id, th.name
				look := th.preview(dark)
				accent := look.Palette[4]
				if !th.isLarik() {
					accent = th.variant(dark).primary
				}
				border := style.Of(style.BorderWidth(1), style.BorderColor(style.Palette.Border))
				if chosen == id {
					border = style.Of(style.BorderWidth(2), style.BorderColor(style.Palette.Accent))
				}
				card := ui.Column().Key("theme-"+id).Style(style.Padding(9), style.Gap(6), style.Radius(8), style.Background(look.Background), border).
					Focusable().Role(ui.RoleButton).Label(name)
				card.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(accent), style.NoShrink(true))
						ui.Text(name).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(look.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
					for row := 0; row < 2; row++ {
						ui.Row().Style(style.Gap(2)).Children(func() {
							for _, color := range look.Palette[row*8 : row*8+8] {
								ui.Box().Style(style.Width(8), style.Height(8), style.Radius(2), style.Background(color))
							}
						})
					}
				})
				card.OnClick(func() {
					a.setTheme(id)
					a.bump()
				})
			}
		})
		if shown == 0 {
			settingsHint("No matching themes")
		}
	})
}

func (a *App) terminalSettings() {
	terminalplugin.Settings(terminalplugin.SettingsOptions{
		Chrome: a.settingsChrome(), FontSize: &prefs.FontSize, CopyOnSelect: &prefs.CopyOnSelect,
		ScrollSpeed: &prefs.ScrollSpeed, ResumeAgents: prefs.resumeAgentsOn(),
		SetResumeAgents:    func(value bool) { prefs.ResumeAgents = &value },
		SetDefaultFontSize: a.setDefaultFontSize, Apply: a.applyTerminalSettings, Save: a.savePreferences,
	})
}

func (a *App) workspaceSettings() {
	save := func() { a.savePreferences() }
	settingsGroup("Tabs and splits", func() {
		settingsRow("New tab placement", "Place a new tab after the current tab or at the end.", func() {
			a.settingsSelect("tab-placement", []string{"After current", "At end"},
				func() string {
					return map[string]string{"after-current": "After current", "end": "At end"}[prefs.NewTabPlacement]
				},
				func(v string) {
					prefs.NewTabPlacement = map[string]string{"After current": "after-current", "At end": "end"}[v]
					save()
				}).Style(style.Width(140))
		})
		settingsDivider()
		settingsRow("Equalize splits on create", "Make every split in the tab equal when creating a new pane.", func() {
			a.settingsSwitch("equalize-splits", "Equalize splits on create", func() bool { return prefs.EqualizeOnSplit },
				func(on bool) { prefs.EqualizeOnSplit = on; save() })
		})
		settingsDivider()
		settingsRow("Hide the tab bar with one tab", "Show tabs in the title bar only when the window has more than one.", func() {
			a.settingsSwitch("hide-single-tab", "Hide the tab bar with one tab", func() bool { return prefs.HideSingleTab },
				func(on bool) { prefs.HideSingleTab = on; save() })
		})
		settingsDivider()
		trayName := "menu bar"
		if runtime.GOOS != "darwin" {
			trayName = "system tray"
		}
		settingsRow("Show Larik in the "+trayName, "Closing the window keeps Desktop there, listing agents that wait on you on every machine. Quit ends it.", func() {
			a.settingsSwitch("show-tray", "Show Larik in the "+trayName, func() bool { return !prefs.TrayHidden }, func(on bool) {
				prefs.TrayHidden = !on
				save()
				applyTrayPref(a)
			})
		})
		if runtime.GOOS == "darwin" {
			settingsDivider()
			settingsRow("⌘Q keeps Larik in the menu bar", "⌘Q closes the window instead of quitting, so Desktop keeps watching your agents. Quit Larik Desktop in the menu bar ends it.", func() {
				a.settingsSwitch("quit-keeps-tray", "⌘Q keeps Larik in the menu bar", func() bool { return prefs.QuitKeepsTray && trayOn() }, func(on bool) {
					prefs.QuitKeepsTray = on
					save()
					a.syncQuitMenu()
				}).Disabled(pane.Bool(a.revision(), func() bool { return !trayOn() }))
			})
		}
		settingsDivider()
		settingsRow("Ask before closing a running program", "Closing a pane or tab in which a program other than the shell runs, such as an agent or a dev server, asks first.", func() {
			a.settingsSwitch("confirm-close", "Ask before closing a running program", func() bool { return !prefs.CloseNoConfirm },
				func(on bool) { prefs.CloseNoConfirm = !on; save() })
		})
		settingsDivider()
		settingsRow("Ask before quitting while the AI team works", "Quitting Larik Desktop while tasks run, wait or are queued asks first, since no task starts or is reviewed while it is quit.", func() {
			a.settingsSwitch("confirm-team", "Ask before quitting while the AI team works", func() bool { return !prefs.TeamNoConfirm },
				func(on bool) { prefs.TeamNoConfirm = !on; save() })
		})
		settingsDivider()
		settingsRow("Undo Close", "How long a closed pane or tab can come back with Reopen Closed Pane, its terminals still running.", func() {
			var labels []string
			for _, o := range undoCloseChoices {
				labels = append(labels, o.label)
			}
			a.settingsSelect("undo-close", labels, func() string {
				for _, o := range undoCloseChoices {
					if o.seconds == prefs.UndoCloseSeconds {
						return o.label
					}
				}
				return ""
			}, func(v string) {
				for _, o := range undoCloseChoices {
					if o.label == v {
						prefs.UndoCloseSeconds = o.seconds
					}
				}
				save()
			}).Style(style.Width(140))
		})
	})
	a.launcherSettings()
}

func (a *App) browserSettings() {
	browserplugin.Settings(browserplugin.SettingsOptions{
		Chrome: a.settingsChrome(), Enabled: prefs.browserOn(),
		SetEnabled: func(value bool) {
			prefs.BrowserEnabled = &value
			a.savePreferences()
			a.bump()
		},
		SearchEngine: &prefs.SearchEngine, TerminalLinksInApp: &prefs.TerminalLinksInApp, BrowserZoom: &prefs.BrowserZoom,
		DownloadFolder: &prefs.DownloadFolder, AskDownloadLocation: &prefs.AskDownloadLocation,
		ChooseDownloadFolder: a.chooseDownloadFolder, ClearData: a.clearBrowserData, Save: a.savePreferences,
	})
}

func (a *App) chooseDownloadFolder() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.settingsWin, Title: "Choose Download Folder", Directory: true, DefaultPath: prefs.DownloadFolder})
	if err != nil {
		a.settingsError = err.Error()
		return
	}
	if len(paths) == 0 {
		return
	}
	path := filepath.Clean(paths[0])
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		a.settingsError = "Choose an available folder."
		return
	}
	prefs.DownloadFolder = path
	a.savePreferences()
}

func (a *App) clearBrowserData(kind mygo.SiteData) {
	all := kind == mygo.SiteDataAll
	what := "cookies"
	if all {
		what = "all website data"
	}
	confirmed, err := runPrivacyAction(kind, func() (bool, error) {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.settingsWin, Type: mygo.MessageWarning,
			Title: "Clear " + what + "?", Message: "This clears " + what + " for every Larik browser pane.",
			Detail:  "You may be signed out of websites. Open pages may need to be reloaded.",
			Buttons: []string{"Cancel", "Clear"}, DefaultButton: 0, CancelButton: 0, DestructiveButtons: []int{1}})
		return err == nil && res.Button == 1, err
	}, func(kind mygo.SiteData) error {
		if err := mygo.DefaultSession().ClearData(kind); err != nil {
			return err
		}
		if runtime.GOOS == "darwin" {
			for _, machine := range a.machines() {
				if machine.remote() {
					session, err := remoteBrowserSession(machine.Target)
					if err != nil {
						return err
					}
					if err := session.ClearData(kind); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		a.settingsError = err.Error()
		return
	}
	if !confirmed {
		return
	}
	a.settingsError = ""
	a.settingsNotice = "Cleared " + what + ". Reload open pages to see the change."
	a.bump()
}

func runPrivacyAction(kind mygo.SiteData, confirm func() (bool, error), clear func(mygo.SiteData) error) (bool, error) {
	ok, err := confirm()
	if err != nil || !ok {
		return false, err
	}
	return true, clear(kind)
}

func (a *App) filesSettings() {
	filesplugin.Settings(filesplugin.SettingsOptions{
		Chrome: a.settingsChrome(), ShowHidden: &prefs.FilesShowHidden, ShowIgnored: &prefs.FilesShowIgnored,
		Wrap: &prefs.FilesWrap, Save: a.savePreferences,
	})
}

func (a *App) databaseSettings() {
	databaseplugin.Settings(databaseplugin.SettingsOptions{
		Chrome: a.settingsChrome(), PageSize: &prefs.DatabasePageSize,
		ShowBrowser: &prefs.DatabaseShowBrowser, Timeout: &prefs.DatabaseTimeout,
		Save: func() { a.savePreferences(); a.applyDatabaseTimeout() },
	})
}

func (a *App) agentSettings() {
	c := ui.Current()
	settingsGroup("Attention", func() {
		settingsRow("Notify when an agent needs you", "A pane rings and the Dock icon counts it whenever an agent waits for you or finishes out of sight. This chooses when a system notification joins them.", func() {
			labels := map[string]string{agentNotifyInactive: "When Larik is in the background", agentNotifyAlways: "When the pane is out of sight", agentNotifyOff: "Never"}
			a.settingsSelect("agent-notify", []string{labels[agentNotifyInactive], labels[agentNotifyAlways], labels[agentNotifyOff]},
				func() string { return labels[prefs.AgentNotify] },
				func(v string) {
					for value, label := range labels {
						if label == v {
							prefs.AgentNotify = value
						}
					}
					a.savePreferences()
				}).Style(style.Width(230))
		})
	})
	settingsGroup("Larik", func() {
		settingsRow("Skill included", "The larik-desktop skill ships inside Larik. Start a new Larik session and run /skills to find it.", func() {})
	})
	settingsGroup("Other coding agents", func() {
		settingsRow("1. Choose a skills folder", "Codex: ~/.codex/skills/larik-desktop · Claude Code: ~/.claude/skills/larik-desktop · Other agents: their Agent Skills folder.", func() {})
		settingsDivider()
		settingsRow("2. Name this agent", "Use a unique lowercase name for its revocable Desktop grant.", func() {
			ui.TextInputBase(pane.Ptr(a.revision(), &a.settingsAgentName)).Placeholder("other-agent").Key("desktop-agent-name").Style(style.Width(170)).Label("Agent name")
		})
		settingsDivider()
		settingsRow("3. Install the skill", "Copy the template, save it as SKILL.md in that folder, then start a new agent session.", func() {
			ui.Button("Copy skill").Key("copy-desktop-skill").OnClick(func() {
				skill, err := externalAgentSkill(a.settingsAgentName)
				if err != nil {
					a.settingsError, a.settingsNotice = err.Error(), ""
				} else {
					c.WriteClipboard(skill)
					a.settingsError, a.settingsNotice = "", "Skill template copied. Save it as SKILL.md in the chosen folder."
				}
				a.bump()
			})
		})
		settingsDivider()
		settingsRow("4. Grant access", "Ask the agent to use Larik Desktop. Its first control command asks you to allow access in Desktop. Revoke it with larik desktop control --agent NAME access revoke.", func() {})
	})
}

func (a *App) shortcutSettings() {
	rev := a.revision()
	settingsGroup("Commands", func() {
		settingsRow("Keyboard preset", "Use the same shortcut layout when switching machines. Custom shortcuts take precedence.", func() {
			labels := map[string]string{"": "System default", "mac": "macOS", "linux": "Linux", "windows": "Windows"}
			a.settingsSelect("keyboard-preset", []string{"System default", "macOS", "Linux", "Windows"},
				func() string { return labels[prefs.KeyboardPreset] },
				func(v string) {
					for id, label := range labels {
						if label == v {
							prefs.KeyboardPreset = id
							break
						}
					}
					a.refreshMenuShortcuts()
					a.savePreferences()
				}).Style(style.Width(160))
		})
		settingsDivider()
		settingsRow("Search shortcuts", "Choose a command, then press Control, Super, or Alt with a key (Command or Option on macOS).", func() {
			ui.SearchField(pane.Ptr(rev, &a.settingsShortcutSearch)).Placeholder("Search commands").Key("shortcut-search").Style(style.Width(220))
		})
		settingsDivider()
		settingsRow("Reset all shortcuts", "Restore Larik’s default bindings.", func() {
			ui.Button("Reset all").Key("shortcuts-reset-all").OnClick(func() {
				prefs.Shortcuts = nil
				a.settingsRecording = ""
				a.refreshMenuShortcuts()
				a.savePreferences()
				a.bump()
			})
		})
		ui.DynamicOn(pane.Live(rev, func() string { return a.settingsShortcutSearch }), func(query string) {
			for _, cmd := range shortcutCommandList() {
				if query != "" && !strings.Contains(strings.ToLower(cmd.Title+" "+effectiveKeys(cmd)), strings.ToLower(query)) {
					continue
				}
				settingsDivider()
				settingsRow(cmd.Title, "", func() { a.shortcutRecorder(cmd) })
			}
		})
	})
}

// shortcutRecorder shows a command's keys and records new ones: a click,
// then the keys pressed.
func (a *App) shortcutRecorder(cmd *command) {
	rev := a.revision()
	ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
		label := pane.Live(rev, func() string {
			if a.settingsRecording == cmd.Title {
				return "Press keys…"
			}
			if label := effectiveKeys(cmd); label != "" {
				return label
			}
			return "Add shortcut"
		})
		recorder := ui.ButtonBase().Key("record-"+cmd.Title).Style(style.Padding(5, 10), style.Radius(6), style.Background(style.Palette.Surface)).Focusable().Role(ui.RoleButton).Label("Change shortcut for " + cmd.Title)
		recorder.Children(func() { ui.Text(label).Style(style.FontSize(11)) })
		recorder.OnClick(func() {
			a.settingsRecording = cmd.Title
			a.settingsError = ""
			a.refreshMenuShortcuts()
			recorder.Focus()
			a.bump()
		})
		recorder.OnKey(func(ev ui.KeyEvent) bool {
			if a.settingsRecording != cmd.Title {
				return false
			}
			defer a.bump()
			if ev.Key == ui.KeyEscape {
				a.settingsRecording = ""
				a.refreshMenuShortcuts()
				return true
			}
			acc, err := capturedShortcut(ev.Mods, ev.Key)
			if err == nil {
				if other := a.shortcutConflict(cmd, acc); other != "" {
					err = fmt.Errorf("Shortcut already used by %s", other)
				}
			}
			if err != nil {
				a.settingsError = err.Error()
				return true
			}
			if prefs.Shortcuts == nil {
				prefs.Shortcuts = map[string]string{}
			}
			prefs.Shortcuts[cmd.Title] = acc
			a.settingsRecording, a.settingsError = "", ""
			a.refreshMenuShortcuts()
			a.savePreferences()
			return true
		})
		ui.Show(pane.Bool(rev, func() bool { return prefs.Shortcuts[cmd.Title] != "" }), func() {
			ui.Button("Reset").Key("reset-" + cmd.Title).OnClick(func() {
				delete(prefs.Shortcuts, cmd.Title)
				a.settingsRecording = ""
				a.refreshMenuShortcuts()
				a.savePreferences()
				a.bump()
			})
		})
	})
}

func externalAgentSkill(agentName string) (string, error) {
	if err := validateAgentName(agentName); err != nil {
		return "", err
	}
	return skill.Text(agentName), nil
}

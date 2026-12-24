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

func (a *App) settingsView() {
	c := ui.Current()
	applyDesktopTheme()
	t := c.Theme()
	themed := !activeTheme().isLarik()
	glass := windowVibrancy() != mygo.VibrancyNone
	background, sidebar := style.Hex("#f5f5f7"), style.Hex("#e9e9ee")
	if t.Dark {
		background, sidebar = style.Hex("#1c1c1e"), style.Hex("#252529")
	}
	if themed {
		background, sidebar = style.Palette.Background, colorsOf().panel
	} else if glass {
		if t.Dark {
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
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.settingsSearch in a *ui.Signal and pass it
			ui.SearchField(&a.settingsSearch).
				Placeholder("Search settings").
				OnChange(func() {
					for i := range settingsEntries {
						if settingsMatches(i, a.settingsSearch) {
							a.settingsSection = i
							break
						}
					}
				}).Key("settings-search").
				Style(style.Width(style.Fill), style.Height(29)).Label("Search settings")

			ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				group, visible := "", 0
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i, entry := range settingsEntries {
					if !settingsMatches(i, a.settingsSearch) {
						continue
					}
					visible++
					currentGroup := entry.group
					if a.settingsSearch != "" {
						currentGroup = "Results"
					}
					if currentGroup != group {
						group = currentGroup
						ui.Text(group).Style(style.FontSize(11), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(18, 8, 6, 8))
					}
					row := ui.Box().Key("settings-section-"+entry.title).Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(6)).Focusable().Role(ui.RoleButton).Label(entry.title)
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if i == a.settingsSection {
						if themed {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(style.Palette.Accent.Alpha(0.24))
						} else if t.Dark {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(style.Hex("#20568e"))
						} else {
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							row.Background(style.Hex("#c7dcf7"))
						}
					} else if row.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						row.Background(style.Palette.Text.Alpha(0.07))
					}
					row.Children(func() {
						color := style.Palette.Text
						if i == a.settingsSection && t.Dark && !themed {
							color = style.Hex("#ffffff")
						}
						ui.Text(entry.title).Style(style.FontSize(13), style.FontWeight(550), style.TextColor(color))
					})
					// TODO(mygo 1.0): this handler changes a.settingsSection, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					row.OnClick(func() {
						a.settingsSection = i
					})
				}
				if visible == 0 {
					settingsHint("No matching settings")
				}
			})
		})
		ui.ScrollView().Style(style.Grow(1), style.Height(style.Fill), style.MinWidth(0)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(20, 28), style.Gap(16)).Children(func() {
				ui.Text("Settings").Style(style.FontSize(17), style.FontWeight(style.Bold))
				entry := settingsEntries[a.settingsSection]
				ui.Text(entry.title).Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
				entry.render(a)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.settingsError != "" {
					ui.Text(a.settingsError).Style(style.FontSize(12), style.TextColor(style.Palette.Danger))
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.settingsNotice != "" {
					ui.Text(a.settingsNotice).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted))
				}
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

func settingsChrome() pane.SettingsChrome {
	return pane.SettingsChrome{
		Group:   func(title string, content func()) { settingsGroup(title, content) },
		Row:     func(title, description string, control func()) { settingsRow(title, description, control) },
		Divider: func() { settingsDivider() },
		Hint:    func(message string) { settingsHint(message) },
	}
}

func (a *App) windowSettings() {
	settingsGroup("", func() {
		settingsRow("Blurred window background", "Blur the Desktop background where supported; with reduced opacity, blur extends behind the panes.", func() {
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep prefs.WindowBlur in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if runtime.GOOS != "linux" && ui.Switch(&prefs.WindowBlur).Key("window-blur").Label("Blurred window background").Changed() {
				a.setWindowBlur(prefs.WindowBlur)
			}
		})
		settingsDivider()
		settingsRow("Desktop opacity", "Set transparency for the entire Desktop window, including pane content.", func() {
			ui.Row().Style(style.Gap(10), style.Align(style.Center)).Children(func() {
				value := prefs.DesktopOpacity
				// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Slider(&value, 0.3, 1).Key("desktop-opacity").Style(style.Width(160)).Changed() {
					a.setDesktopOpacity(value)
				}
				ui.Textf("%.0f%%", prefs.DesktopOpacity*100).Style(style.FontSize(12))
			})
		})
	})
}

func (a *App) appearanceSettings() {
	settingsGroup("", func() {
		settingsRow("Appearance", "Choose the app’s color scheme.", func() {
			appearance := map[string]string{"": "System", "light": "Light", "dark": "Dark"}[prefs.Appearance]
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep appearance in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&appearance, []string{"System", "Light", "Dark"}).Key("appearance").Style(style.Width(150)).Changed() {
				v := map[string]string{"System": "", "Light": "light", "Dark": "dark"}[appearance]
				a.setAppearance(v)
			}
		})
	})
	settingsGroup("Theme", func() {
		settingsRow("Search themes", "A theme colors the window, its panes, and the terminals. Each has a light and a dark kind that Appearance picks between.", func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.settingsThemeSearch in a *ui.Signal and pass it
			ui.SearchField(&a.settingsThemeSearch).Placeholder("Search themes").Key("theme-search").Style(style.Width(210))
		})
		settingsDivider()
		a.themeGallery()
	})
}

// themeGallery lists the themes as cards that show each as it looks now:
// its panes' face, its text, its accent and the colors of its terminals.
func (a *App) themeGallery() {
	c := ui.Current()
	dark := c.Theme().Dark
	chosen := activeTheme().id
	ui.Column().Style(style.Padding(12, 16), style.Gap(9)).Children(func() {
		shown := 0
		ui.Box().Style(style.Columns(style.Repeat(3, style.Fr(1))), style.Gap(8), style.Width(style.Fill)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, th := range desktopThemes() {
				if a.settingsThemeSearch != "" && !strings.Contains(strings.ToLower(th.name), strings.ToLower(a.settingsThemeSearch)) {
					continue
				}
				shown++
				id, name := th.id, th.name
				look := th.preview(dark)
				accent := look.Palette[4]
				if !th.isLarik() {
					accent = th.variant(dark).primary
				}
				// TODO(mygo 1.0): .Background(look.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				card := ui.Column().Key("theme-"+id).Style(style.Padding(9), style.Gap(6), style.Radius(8), style.Background(look.Background), style.BorderWidth(1), style.BorderColor(style.Palette.
					Border)).Focusable().Role(ui.RoleButton).Label(name)
				if chosen == id {
					// TODO(mygo 1.0): .BorderColor is an attribute now: put s.BorderColor(…) in the element's Style, given a signal or a function of the state
					// TODO(mygo 1.0): .BorderWidth is an attribute now: put s.BorderWidth(…) in the element's Style, given a signal or a function of the state
					card.BorderWidth(2).BorderColor(style.Palette.Accent)
				}
				card.Children(func() {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .Background(accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(accent), style.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(look.Foreground) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(name).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(look.Foreground), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
					for row := 0; row < 2; row++ {
						ui.Row().Style(style.Gap(2)).Children(func() {
							for _, color := range look.Palette[row*8 : row*8+8] {
								// TODO(mygo 1.0): .Background(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Box().Style(style.Width(8), style.Height(8), style.Radius(2), style.Background(color))
							}
						})
					}
				})
				card.OnClick(func() {
					a.setTheme(id)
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
		Chrome: settingsChrome(), FontSize: &prefs.FontSize, CopyOnSelect: &prefs.CopyOnSelect,
		ScrollSpeed: &prefs.ScrollSpeed, ResumeAgents: prefs.resumeAgentsOn(),
		SetResumeAgents:    func(value bool) { prefs.ResumeAgents = &value },
		SetDefaultFontSize: a.setDefaultFontSize, Apply: a.applyTerminalSettings, Save: a.savePreferences,
	})
}

func (a *App) workspaceSettings() {
	settingsGroup("Tabs and splits", func() {
		settingsRow("New tab placement", "Place a new tab after the current tab or at the end.", func() {
			choice := map[string]string{"after-current": "After current", "end": "At end"}[prefs.NewTabPlacement]
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&choice, []string{"After current", "At end"}).Key("tab-placement").Style(style.Width(140)).Changed() {
				prefs.NewTabPlacement = map[string]string{"After current": "after-current", "At end": "end"}[choice]
				a.savePreferences()
			}
		})
		settingsDivider()
		settingsRow("Equalize splits on create", "Make every split in the tab equal when creating a new pane.", func() {
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep prefs.EqualizeOnSplit in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&prefs.EqualizeOnSplit).Key("equalize-splits").Changed() {
				a.savePreferences()
			}
		})
		settingsDivider()
		settingsRow("Hide the tab bar with one tab", "Show tabs in the title bar only when the window has more than one.", func() {
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep prefs.HideSingleTab in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&prefs.HideSingleTab).Key("hide-single-tab").Changed() {
				a.savePreferences()
			}
		})
		settingsDivider()
		trayName := "menu bar"
		if runtime.GOOS != "darwin" {
			trayName = "system tray"
		}
		settingsRow("Show Larik in the "+trayName, "Closing the window keeps Desktop there, listing agents that wait on you on every machine. Quit ends it.", func() {
			shown := !prefs.TrayHidden
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep shown in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&shown).Key("show-tray").Changed() {
				prefs.TrayHidden = !shown
				a.savePreferences()
				applyTrayPref(a)
			}
		})
		if runtime.GOOS == "darwin" {
			settingsDivider()
			settingsRow("⌘Q keeps Larik in the menu bar", "⌘Q closes the window instead of quitting, so Desktop keeps watching your agents. Quit Larik Desktop in the menu bar ends it.", func() {
				on := prefs.QuitKeepsTray && trayOn()
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Switch(&on).Key("quit-keeps-tray").Disabled(!trayOn()).Changed() {
					prefs.QuitKeepsTray = on
					a.savePreferences()
					a.syncQuitMenu()
				}
			})
		}
		settingsDivider()
		settingsRow("Ask before closing a running program", "Closing a pane or tab in which a program other than the shell runs, such as an agent or a dev server, asks first.", func() {
			ask := !prefs.CloseNoConfirm
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep ask in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&ask).Key("confirm-close").Changed() {
				prefs.CloseNoConfirm = !ask
				a.savePreferences()
			}
		})
		settingsDivider()
		settingsRow("Ask before quitting while the AI team works", "Quitting Larik Desktop while tasks run, wait or are queued asks first, since no task starts or is reviewed while it is quit.", func() {
			ask := !prefs.TeamNoConfirm
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep ask in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&ask).Key("confirm-team").Changed() {
				prefs.TeamNoConfirm = !ask
				a.savePreferences()
			}
		})
		settingsDivider()
		settingsRow("Undo Close", "How long a closed pane or tab can come back with Reopen Closed Pane, its terminals still running.", func() {
			var labels []string
			choice := ""
			for _, o := range undoCloseChoices {
				labels = append(labels, o.label)
				if o.seconds == prefs.UndoCloseSeconds {
					choice = o.label
				}
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&choice, labels).Key("undo-close").Style(style.Width(140)).Changed() {
				for _, o := range undoCloseChoices {
					if o.label == choice {
						prefs.UndoCloseSeconds = o.seconds
					}
				}
				a.savePreferences()
			}
		})
	})
	a.launcherSettings()
}

func (a *App) browserSettings() {
	browserplugin.Settings(browserplugin.SettingsOptions{
		Chrome: settingsChrome(), Enabled: prefs.browserOn(),
		SetEnabled: func(value bool) {
			prefs.BrowserEnabled = &value
			a.savePreferences()
			if a.win != nil {
				// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
				a.win.Invalidate()
			}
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
	if a.settingsWin != nil {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		a.settingsWin.Invalidate()
	}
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
		Chrome: settingsChrome(), ShowHidden: &prefs.FilesShowHidden, ShowIgnored: &prefs.FilesShowIgnored,
		Wrap: &prefs.FilesWrap, Save: a.savePreferences,
	})
}

func (a *App) databaseSettings() {
	databaseplugin.Settings(databaseplugin.SettingsOptions{
		Chrome: settingsChrome(), PageSize: &prefs.DatabasePageSize,
		ShowBrowser: &prefs.DatabaseShowBrowser, Timeout: &prefs.DatabaseTimeout,
		Save: func() { a.savePreferences(); a.applyDatabaseTimeout() },
	})
}

func (a *App) agentSettings() {
	c := ui.Current()
	settingsGroup("Attention", func() {
		settingsRow("Notify when an agent needs you", "A pane rings and the Dock icon counts it whenever an agent waits for you or finishes out of sight. This chooses when a system notification joins them.", func() {
			labels := map[string]string{agentNotifyInactive: "When Larik is in the background", agentNotifyAlways: "When the pane is out of sight", agentNotifyOff: "Never"}
			choice := labels[prefs.AgentNotify]
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&choice, []string{labels[agentNotifyInactive], labels[agentNotifyAlways], labels[agentNotifyOff]}).Key("agent-notify").Style(style.Width(230)).Changed() {
				for value, label := range labels {
					if label == choice {
						prefs.AgentNotify = value
					}
				}
				a.savePreferences()
			}
		})
	})
	settingsGroup("Larik", func() {
		settingsRow("Skill included", "The larik-desktop skill ships inside Larik. Start a new Larik session and run /skills to find it.", func() {})
	})
	settingsGroup("Other coding agents", func() {
		settingsRow("1. Choose a skills folder", "Codex: ~/.codex/skills/larik-desktop · Claude Code: ~/.claude/skills/larik-desktop · Other agents: their Agent Skills folder.", func() {})
		settingsDivider()
		settingsRow("2. Name this agent", "Use a unique lowercase name for its revocable Desktop grant.", func() {
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep a.settingsAgentName in a *ui.Signal and pass it
			ui.TextInputBase(&a.settingsAgentName).Placeholder("other-agent").Key("desktop-agent-name").Style(style.Width(170)).Label("Agent name")
		})
		settingsDivider()
		settingsRow("3. Install the skill", "Copy the template, save it as SKILL.md in that folder, then start a new agent session.", func() {
			// TODO(mygo 1.0): this handler changes a.settingsError, a.settingsNotice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Copy skill").Key("copy-desktop-skill").OnClick(func() {
				skill, err := externalAgentSkill(a.settingsAgentName)
				if err != nil {
					a.settingsError, a.settingsNotice = err.Error(), ""
				} else {
					// TODO(mygo 1.0): c.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
					c.Services().WriteClipboard(skill)
					a.settingsError, a.settingsNotice = "", "Skill template copied. Save it as SKILL.md in the chosen folder."
				}
			})
		})
		settingsDivider()
		settingsRow("4. Grant access", "Ask the agent to use Larik Desktop. Its first control command asks you to allow access in Desktop. Revoke it with larik desktop control --agent NAME access revoke.", func() {})
	})
}

func (a *App) shortcutSettings() {
	settingsGroup("Commands", func() {
		settingsRow("Keyboard preset", "Use the same shortcut layout when switching machines. Custom shortcuts take precedence.", func() {
			labels := map[string]string{"": "System default", "mac": "macOS", "linux": "Linux", "windows": "Windows"}
			choice := labels[prefs.KeyboardPreset]
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&choice, []string{"System default", "macOS", "Linux", "Windows"}).Key("keyboard-preset").Style(style.Width(160)).Changed() {
				for id, label := range labels {
					if label == choice {
						prefs.KeyboardPreset = id
						break
					}
				}
				a.refreshMenuShortcuts()
				a.savePreferences()
			}
		})
		settingsDivider()
		settingsRow("Search shortcuts", "Choose a command, then press Control, Super, or Alt with a key (Command or Option on macOS).", func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep a.settingsShortcutSearch in a *ui.Signal and pass it
			ui.SearchField(&a.settingsShortcutSearch).Placeholder("Search commands").Key("shortcut-search").Style(style.Width(220))
		})
		settingsDivider()
		settingsRow("Reset all shortcuts", "Restore Larik’s default bindings.", func() {
			// TODO(mygo 1.0): this handler changes prefs.Shortcuts, a.settingsRecording, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Reset all").Key("shortcuts-reset-all").OnClick(func() {
				prefs.Shortcuts = nil
				a.settingsRecording = ""
				a.refreshMenuShortcuts()
				a.savePreferences()
			})
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, cmd := range shortcutCommandList() {
			if a.settingsShortcutSearch != "" && !strings.Contains(strings.ToLower(cmd.Title+" "+effectiveKeys(cmd)), strings.ToLower(a.settingsShortcutSearch)) {
				continue
			}
			settingsDivider()
			cmd := cmd
			settingsRow(cmd.Title, "", func() {
				ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
					label := effectiveKeys(cmd)
					if label == "" {
						label = "Add shortcut"
					}
					if a.settingsRecording == cmd.Title {
						label = "Press keys…"
					}
					recorder := ui.ButtonBase().Key("record-"+cmd.Title).Style(style.Padding(5, 10), style.Radius(6), style.Background(style.Palette.Surface)).Focusable().Role(ui.RoleButton).Label("Change shortcut for " + cmd.Title)
					recorder.Children(func() { ui.Text(label).Style(style.FontSize(11)) })
					// TODO(mygo 1.0): this handler changes a.settingsError, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					recorder.OnClick(func() {
						a.settingsRecording = cmd.Title
						a.settingsError = ""
						a.refreshMenuShortcuts()
						recorder.Focus()
					})
					// TODO(mygo 1.0): HandleInput is gone: use OnPointer, OnPointerMove, OnKey, OnScroll and OnTouch
					recorder.HandleInput(func(ev ui.InputEvent) bool {
						if a.settingsRecording != cmd.Title || ev.Kind != ui.InputKeyDown {
							return false
						}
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
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if prefs.Shortcuts[cmd.Title] != "" && ui.Button("Reset").Key("reset-"+cmd.Title).Clicked() {
						delete(prefs.Shortcuts, cmd.Title)
						a.settingsRecording = ""
						a.refreshMenuShortcuts()
						a.savePreferences()
					}
				})
			})
		}
	})
}

func externalAgentSkill(agentName string) (string, error) {
	if err := validateAgentName(agentName); err != nil {
		return "", err
	}
	return skill.Text(agentName), nil
}

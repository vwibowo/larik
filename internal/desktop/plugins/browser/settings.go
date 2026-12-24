package browser

import (
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/pane"
	"strconv"
)

type SettingsOptions struct {
	Chrome               pane.SettingsChrome
	Enabled              bool
	SetEnabled           func(bool)
	SearchEngine         *string
	TerminalLinksInApp   *bool
	BrowserZoom          *float64
	DownloadFolder       *string
	AskDownloadLocation  *bool
	ChooseDownloadFolder func()
	ClearData            func(mygo.SiteData)
	Save                 func()
}

func Settings(options SettingsOptions) {
	options.Chrome.Group("Browsing", func() {
		options.Chrome.Row("Enable Browser", "Show Browser as a choice for new panes. Existing browser panes stay available.", func() {
			v := options.Enabled
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&v).Key("browser-enabled").Changed() {
				options.SetEnabled(v)
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Default search engine", "Used when the address bar contains search terms.", func() {
			choice := map[string]string{"duckduckgo": "DuckDuckGo", "google": "Google", "bing": "Bing"}[*options.SearchEngine]
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&choice, []string{"DuckDuckGo", "Google", "Bing"}).Key("search-engine").Style(s.Width(150)).Changed() {
				*options.SearchEngine = map[string]string{"DuckDuckGo": "duckduckgo", "Google": "google", "Bing": "bing"}[choice]
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Open terminal links in Larik", "Command-click a web link in a terminal to open a new Browser tab.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.TerminalLinksInApp).Key("terminal-links").Changed() {
				options.Save()
			}
		})
	})
	options.Chrome.Group("New browser panes", func() {
		options.Chrome.Row("Default zoom", "Initial page scale.", func() {
			zoom := strconv.Itoa(int(*options.BrowserZoom*100+0.5)) + "%"
			zoomChoices := []string{"25%", "50%", "75%", "90%", "100%", "110%", "125%", "150%", "200%", "250%", "300%", "400%", "500%"}
			found := false
			for _, option := range zoomChoices {
				if option == zoom {
					found = true
					break
				}
			}
			if !found {
				zoomChoices = append(zoomChoices, zoom)
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep zoom in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&zoom, zoomChoices).Key("browser-zoom").Style(s.Width(115)).Changed() {
				n, _ := strconv.Atoi(zoom[:len(zoom)-1])
				*options.BrowserZoom = float64(n) / 100
				options.Save()
			}
		})
		options.Chrome.Divider()
		folder := *options.DownloadFolder
		if folder == "" {
			folder = "System Downloads"
		}
		options.Chrome.Row("Downloads", folder, func() {
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button("Choose…").Key("choose-downloads").OnClick(func() {
					options.ChooseDownloadFolder()
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if *options.DownloadFolder != "" && ui.Button("Reset").Key("reset-downloads").Clicked() {
					*options.DownloadFolder = ""
					options.Save()
				}
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ask where to save downloads", "Show a save dialog for every browser download.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.AskDownloadLocation).Key("ask-downloads").Changed() {
				options.Save()
			}
		})
	})
	options.Chrome.Group("Website data", func() {
		options.Chrome.Row("Cookies", "Sign out of websites.", func() {
			ui.Button("Clear Cookies…").Key("clear-cookies").OnClick(func() {
				options.ClearData(mygo.SiteDataCookies)
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("All website data", "Cookies, storage, and caches.", func() {
			ui.Button("Clear All…").Key("clear-site-data").OnClick(func() {
				options.ClearData(mygo.SiteDataAll)
			})
		})
	})
	options.Chrome.Hint("Clearing website data affects all browser panes. Open pages may need to be reloaded.")
}

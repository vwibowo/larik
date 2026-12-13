package browser

import (
	"github.com/egoist/mygo"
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

func Settings(c *ui.Context, options SettingsOptions) {
	options.Chrome.Group("Browsing", func() {
		options.Chrome.Row("Enable Browser", "Show Browser as a choice for new panes. Existing browser panes stay available.", func() {
			v := options.Enabled
			if ui.Switch(c.Key("browser-enabled"), &v).Changed() {
				options.SetEnabled(v)
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Default search engine", "Used when the address bar contains search terms.", func() {
			choice := map[string]string{"duckduckgo": "DuckDuckGo", "google": "Google", "bing": "Bing"}[*options.SearchEngine]
			if ui.Select(c.Key("search-engine"), &choice, []string{"DuckDuckGo", "Google", "Bing"}).Width(150).Changed() {
				*options.SearchEngine = map[string]string{"DuckDuckGo": "duckduckgo", "Google": "google", "Bing": "bing"}[choice]
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Open terminal links in Larik", "Command-click a web link in a terminal to open a new Browser tab.", func() {
			if ui.Switch(c.Key("terminal-links"), options.TerminalLinksInApp).Changed() {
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
			if ui.Select(c.Key("browser-zoom"), &zoom, zoomChoices).Width(115).Changed() {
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
			ui.Row(c).Gap(6).Children(func() {
				if ui.Button(c.Key("choose-downloads"), "Choose…").Clicked() {
					options.ChooseDownloadFolder()
				}
				if *options.DownloadFolder != "" && ui.Button(c.Key("reset-downloads"), "Reset").Clicked() {
					*options.DownloadFolder = ""
					options.Save()
				}
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ask where to save downloads", "Show a save dialog for every browser download.", func() {
			if ui.Switch(c.Key("ask-downloads"), options.AskDownloadLocation).Changed() {
				options.Save()
			}
		})
	})
	options.Chrome.Group("Website data", func() {
		options.Chrome.Row("Cookies", "Sign out of websites.", func() {
			if ui.Button(c.Key("clear-cookies"), "Clear Cookies…").Clicked() {
				options.ClearData(mygo.SiteDataCookies)
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("All website data", "Cookies, storage, and caches.", func() {
			if ui.Button(c.Key("clear-site-data"), "Clear All…").Clicked() {
				options.ClearData(mygo.SiteDataAll)
			}
		})
	})
	options.Chrome.Hint("Clearing website data affects all browser panes. Open pages may need to be reloaded.")
}

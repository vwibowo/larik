package browser

import (
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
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

var (
	engineNames = map[string]string{"duckduckgo": "DuckDuckGo", "google": "Google", "bing": "Bing"}
	engineKeys  = map[string]string{"DuckDuckGo": "duckduckgo", "Google": "google", "Bing": "bing"}
	zoomChoices = []string{"25%", "50%", "75%", "90%", "100%", "110%", "125%", "150%", "200%", "250%", "300%", "400%", "500%"}
)

func zoomText(z float64) string { return strconv.Itoa(int(z*100+0.5)) + "%" }

func Settings(options SettingsOptions) {
	rev := options.Chrome.Rev
	enabled := ui.NewSignal(options.Enabled)
	engine := pane.Field(rev, func() string { return engineNames[*options.SearchEngine] }, func(v string) {
		*options.SearchEngine = engineKeys[v]
	})
	terminalLinks := pane.Ptr(rev, options.TerminalLinksInApp)
	askDownloads := pane.Ptr(rev, options.AskDownloadLocation)
	zoom := pane.Field(rev, func() string { return zoomText(*options.BrowserZoom) }, func(v string) {
		n, _ := strconv.Atoi(strings.TrimSuffix(v, "%"))
		*options.BrowserZoom = float64(n) / 100
	})
	options.Chrome.Group("Browsing", func() {
		options.Chrome.Row("Enable Browser", "Show Browser as a choice for new panes. Existing browser panes stay available.", func() {
			ui.Switch(enabled, "").Label("Enable Browser").Key("browser-enabled").OnChange(func() {
				options.SetEnabled(enabled.Peek())
				options.Save()
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Default search engine", "Used when the address bar contains search terms.", func() {
			ui.Select(engine, []string{"DuckDuckGo", "Google", "Bing"}).Label("Default search engine").Key("search-engine").Style(s.Width(150)).OnChange(options.Save)
		})
		options.Chrome.Divider()
		options.Chrome.Row("Open terminal links in Larik", "Command-click a web link in a terminal to open a new Browser tab.", func() {
			ui.Switch(terminalLinks, "").Label("Open terminal links in Larik").Key("terminal-links").OnChange(options.Save)
		})
	})
	options.Chrome.Group("New browser panes", func() {
		options.Chrome.Row("Default zoom", "Initial page scale.", func() {
			choices := pane.Live(rev, func() []string {
				if z := zoomText(*options.BrowserZoom); !slices.Contains(zoomChoices, z) {
					return append(slices.Clone(zoomChoices), z)
				}
				return zoomChoices
			})
			ui.Select(zoom, choices).Label("Default zoom").Key("browser-zoom").Style(s.Width(115)).OnChange(options.Save)
		})
		options.Chrome.Divider()
		options.Chrome.RowLive("Downloads", func() string {
			if *options.DownloadFolder == "" {
				return "System Downloads"
			}
			return *options.DownloadFolder
		}, func() {
			ui.Row().Style(s.Gap(6)).Children(func() {
				ui.Button("Choose…").Key("choose-downloads").OnClick(func() {
					options.ChooseDownloadFolder()
					rev.Bump()
				})
				ui.Show(pane.Bool(rev, func() bool { return *options.DownloadFolder != "" }), func() {
					ui.Button("Reset").Key("reset-downloads").OnClick(func() {
						*options.DownloadFolder = ""
						options.Save()
						rev.Bump()
					})
				})
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ask where to save downloads", "Show a save dialog for every browser download.", func() {
			ui.Switch(askDownloads, "").Label("Ask where to save downloads").Key("ask-downloads").OnChange(options.Save)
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

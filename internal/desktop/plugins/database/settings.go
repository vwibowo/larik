package database

import (
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type SettingsOptions struct {
	Chrome      pane.SettingsChrome
	PageSize    *int
	ShowBrowser *bool
	// Timeout is how long one query or other database operation may run, in seconds.
	Timeout *int
	Save    func()
}

var timeoutLabels = []string{"10 seconds", "30 seconds", "1 minute", "5 minutes"}
var timeoutSeconds = []int{10, 30, 60, 300}

func Settings(options SettingsOptions) {
	rev := options.Chrome.Rev
	options.Chrome.Group("", func() {
		options.Chrome.Row("Rows per page", "Number of rows in the data grid.", func() {
			rows := pane.Field(rev, func() string { return strconv.Itoa(*options.PageSize) }, func(v string) {
				*options.PageSize, _ = strconv.Atoi(v)
			})
			ui.Select(rows, []string{"25", "50", "100", "250", "500"}).Key("database-rows").Style(style.Width(100)).Label("Rows per page").
				OnChange(options.Save)
		})
		options.Chrome.Divider()
		options.Chrome.Row("Object sidebar", "Show schemas and tables on the left.", func() {
			ui.Switch(pane.Ptr(rev, options.ShowBrowser), "").Key("database-browser").Label("Show object sidebar").OnChange(options.Save)
		})
		if options.Timeout != nil {
			options.Chrome.Divider()
			options.Chrome.Row("Query time limit", "How long a query, page, or commit may run before it stops. Cancel stops a query sooner.", func() {
				label := pane.Field(rev, func() string {
					for i, s := range timeoutSeconds {
						if s == *options.Timeout {
							return timeoutLabels[i]
						}
					}
					return timeoutLabels[0]
				}, func(label string) {
					for i, l := range timeoutLabels {
						if l == label {
							*options.Timeout = timeoutSeconds[i]
						}
					}
				})
				ui.Select(label, timeoutLabels).Key("database-timeout").Style(style.Width(130)).Label("Query time limit").OnChange(options.Save)
			})
		}
	})
}

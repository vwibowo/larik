package database

import (
	"strconv"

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

func Settings(c *ui.Context, options SettingsOptions) {
	options.Chrome.Group("", func() {
		options.Chrome.Row("Rows per page", "Number of rows in the data grid.", func() {
			rows := strconv.Itoa(*options.PageSize)
			if ui.Select(c.Key("database-rows"), &rows, []string{"25", "50", "100", "250", "500"}).Width(100).Changed() {
				*options.PageSize, _ = strconv.Atoi(rows)
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Object sidebar", "Show schemas and tables on the left.", func() {
			if ui.Switch(c.Key("database-browser"), options.ShowBrowser).Label("Show object sidebar").Changed() {
				options.Save()
			}
		})
		if options.Timeout != nil {
			options.Chrome.Divider()
			options.Chrome.Row("Query time limit", "How long a query, page, or commit may run before it stops. Cancel stops a query sooner.", func() {
				label := timeoutLabels[0]
				for i, s := range timeoutSeconds {
					if s == *options.Timeout {
						label = timeoutLabels[i]
					}
				}
				if ui.Select(c.Key("database-timeout"), &label, timeoutLabels).Width(130).Label("Query time limit").Changed() {
					for i, l := range timeoutLabels {
						if l == label {
							*options.Timeout = timeoutSeconds[i]
						}
					}
					options.Save()
				}
			})
		}
	})
}

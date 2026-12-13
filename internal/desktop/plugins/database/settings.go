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
	Save        func()
}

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
	})
}

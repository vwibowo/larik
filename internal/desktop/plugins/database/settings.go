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
	options.Chrome.Group("", func() {
		options.Chrome.Row("Rows per page", "Number of rows in the data grid.", func() {
			rows := strconv.Itoa(*options.PageSize)
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep rows in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&rows, []string{"25", "50", "100", "250", "500"}).Key("database-rows").Style(style.Width(100)).Changed() {
				*options.PageSize, _ = strconv.Atoi(rows)
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Object sidebar", "Show schemas and tables on the left.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.ShowBrowser).Key("database-browser").Label("Show object sidebar").Changed() {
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
				// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep label in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Select(&label, timeoutLabels).Key("database-timeout").Style(style.Width(130)).Label("Query time limit").Changed() {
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

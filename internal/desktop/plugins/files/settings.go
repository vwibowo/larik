package files

import (
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type SettingsOptions struct {
	Chrome                  pane.SettingsChrome
	ShowHidden, ShowIgnored *bool
	Wrap                    *bool
	Save                    func()
}

func Settings(options SettingsOptions) {
	options.Chrome.Group("", func() {
		options.Chrome.Row("Hidden files", "Show dotfiles and hidden items.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.ShowHidden).Key("files-hidden").Label("Show hidden files").Changed() {
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ignored files", "Include files ignored by Git.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.ShowIgnored).Key("files-ignored").Label("Show ignored files").Changed() {
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Wrap preview text", "Keep long lines inside the preview.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.Wrap).Key("files-wrap").Label("Wrap preview text").Changed() {
				options.Save()
			}
		})
	})
}

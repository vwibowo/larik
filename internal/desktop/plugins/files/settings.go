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

func Settings(c *ui.Context, options SettingsOptions) {
	options.Chrome.Group("", func() {
		options.Chrome.Row("Hidden files", "Show dotfiles and hidden items.", func() {
			if ui.Switch(c.Key("files-hidden"), options.ShowHidden).Label("Show hidden files").Changed() {
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ignored files", "Include files ignored by Git.", func() {
			if ui.Switch(c.Key("files-ignored"), options.ShowIgnored).Label("Show ignored files").Changed() {
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Wrap preview text", "Keep long lines inside the preview.", func() {
			if ui.Switch(c.Key("files-wrap"), options.Wrap).Label("Wrap preview text").Changed() {
				options.Save()
			}
		})
	})
}

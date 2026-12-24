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
	rev := options.Chrome.Rev
	hidden := pane.Ptr(rev, options.ShowHidden)
	ignored := pane.Ptr(rev, options.ShowIgnored)
	wrap := pane.Ptr(rev, options.Wrap)
	options.Chrome.Group("", func() {
		options.Chrome.Row("Hidden files", "Show dotfiles and hidden items.", func() {
			ui.Switch(hidden, "").Key("files-hidden").Label("Show hidden files").OnChange(options.Save)
		})
		options.Chrome.Divider()
		options.Chrome.Row("Ignored files", "Include files ignored by Git.", func() {
			ui.Switch(ignored, "").Key("files-ignored").Label("Show ignored files").OnChange(options.Save)
		})
		options.Chrome.Divider()
		options.Chrome.Row("Wrap preview text", "Keep long lines inside the preview.", func() {
			ui.Switch(wrap, "").Key("files-wrap").Label("Wrap preview text").OnChange(options.Save)
		})
	})
}

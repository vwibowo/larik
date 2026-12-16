package terminal

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type SettingsOptions struct {
	Chrome             pane.SettingsChrome
	FontSize           *float32
	CopyOnSelect       *bool
	ScrollSpeed        *float32
	ResumeAgents       bool
	SetResumeAgents    func(bool)
	SetDefaultFontSize func(float32)
	Apply              func()
	Save               func()
}

func Settings(c *ui.Context, options SettingsOptions) {
	options.Chrome.Group("", func() {
		options.Chrome.Row("Default text size", "For new terminals.", func() {
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				value := float64(*options.FontSize)
				if ui.Slider(c.Key("terminal-size"), &value, 6, 40).Width(160).Changed() {
					options.SetDefaultFontSize(float32(value))
				}
				ui.Text(c, fmt.Sprintf("%.1f pt", *options.FontSize)).FontSize(12)
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Copy on selection", "Copy terminal text when selection ends.", func() {
			if ui.Switch(c.Key("copy-on-select"), options.CopyOnSelect).Changed() {
				options.Apply()
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Scroll speed", "Adjust wheel and trackpad scrolling.", func() {
			value := float64(*options.ScrollSpeed)
			if ui.Slider(c.Key("scroll-speed"), &value, 0.25, 4).Width(160).Changed() {
				*options.ScrollSpeed = float32(value)
				options.Apply()
				options.Save()
			}
			ui.Text(c, fmt.Sprintf("%.1f×", *options.ScrollSpeed)).FontSize(12)
		})
		options.Chrome.Divider()
		options.Chrome.Row("Resume agents after a restart", "After a computer restart, start interrupted Larik conversations, Claude Code and Codex again, and programs that say how (OSC 7577). Live sessions remain attached after a normal Quit.", func() {
			v := options.ResumeAgents
			if ui.Switch(c.Key("resume-agents"), &v).Changed() {
				options.SetResumeAgents(v)
				options.Save()
			}
		})
	})
	options.Chrome.Hint("Use View ▸ Bigger Text or Smaller Text to adjust the focused terminal.")
}

package terminal

import (
	s "github.com/egoist/mygo/style"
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

func Settings(options SettingsOptions) {
	options.Chrome.Group("", func() {
		options.Chrome.Row("Default text size", "For new terminals.", func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				value := float64(*options.FontSize)
				// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Slider(&value, 6, 40).Key("terminal-size").Style(s.Width(160)).Changed() {
					options.SetDefaultFontSize(float32(value))
				}
				ui.Textf("%.1f pt", *options.FontSize).Style(s.FontSize(12))
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Copy on selection", "Copy terminal text when selection ends.", func() {
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(options.CopyOnSelect).Key("copy-on-select").Changed() {
				options.Apply()
				options.Save()
			}
		})
		options.Chrome.Divider()
		options.Chrome.Row("Scroll speed", "Adjust wheel and trackpad scrolling.", func() {
			value := float64(*options.ScrollSpeed)
			// TODO(mygo 1.0): ui.Slider takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Slider(&value, 0.25, 4).Key("scroll-speed").Style(s.Width(160)).Changed() {
				*options.ScrollSpeed = float32(value)
				options.Apply()
				options.Save()
			}
			ui.Textf("%.1f×", *options.ScrollSpeed).Style(s.FontSize(12))
		})
		options.Chrome.Divider()
		options.Chrome.Row("Resume agents after a restart", "After a computer restart, start interrupted Larik conversations, Claude Code and Codex again, and programs that say how (OSC 7577). Live sessions remain attached after a normal Quit.", func() {
			v := options.ResumeAgents
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&v).Key("resume-agents").Changed() {
				options.SetResumeAgents(v)
				options.Save()
			}
		})
	})
	options.Chrome.Hint("Use View ▸ Bigger Text or Smaller Text to adjust the focused terminal.")
}

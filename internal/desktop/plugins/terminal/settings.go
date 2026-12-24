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

// Settings shows the Terminal section of Desktop Settings. Its controls
// start from the options' values and write back as the user changes them.
func Settings(options SettingsOptions) {
	fontSize := ui.NewSignal(float64(*options.FontSize))
	copyOnSelect := ui.NewSignal(*options.CopyOnSelect)
	scrollSpeed := ui.NewSignal(float64(*options.ScrollSpeed))
	resumeAgents := ui.NewSignal(options.ResumeAgents)
	options.Chrome.Group("", func() {
		options.Chrome.Row("Default text size", "For new terminals.", func() {
			ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Slider(fontSize, 6, 40).Key("terminal-size").Label("Default text size").Style(s.Width(160)).OnChange(func() {
					options.SetDefaultFontSize(float32(fontSize.Peek()))
				})
				ui.Textf("%.1f pt", fontSize).Style(s.FontSize(12))
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Copy on selection", "Copy terminal text when selection ends.", func() {
			ui.Switch(copyOnSelect, "").Label("Copy on selection").Key("copy-on-select").OnChange(func() {
				*options.CopyOnSelect = copyOnSelect.Peek()
				options.Apply()
				options.Save()
			})
		})
		options.Chrome.Divider()
		options.Chrome.Row("Scroll speed", "Adjust wheel and trackpad scrolling.", func() {
			ui.Slider(scrollSpeed, 0.25, 4).Key("scroll-speed").Label("Scroll speed").Style(s.Width(160)).OnChange(func() {
				*options.ScrollSpeed = float32(scrollSpeed.Peek())
				options.Apply()
				options.Save()
			})
			ui.Textf("%.1f×", scrollSpeed).Style(s.FontSize(12))
		})
		options.Chrome.Divider()
		options.Chrome.Row("Resume agents after a restart", "After a computer restart, start interrupted Larik conversations, Claude Code and Codex again, and programs that say how (OSC 7577). Live sessions remain attached after a normal Quit.", func() {
			ui.Switch(resumeAgents, "").Label("Resume agents after a restart").Key("resume-agents").OnChange(func() {
				options.SetResumeAgents(resumeAgents.Peek())
				options.Save()
			})
		})
	})
	options.Chrome.Hint("Use View ▸ Bigger Text or Smaller Text to adjust the focused terminal.")
}

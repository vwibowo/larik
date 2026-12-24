package pane

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// SolidEditorPopups gives a code editor's completions, hover card, find bar
// and go to line bar the pane's own color, opaque: the Desktop theme leaves
// surfaces transparent, which would show the code under them through.
func SolidEditorPopups(st *editor.State, theme *ui.Theme) {
	bg := theme.Background
	bg.A = 255
	st.RenderCompletions = func(c *ui.Context, panel ui.Element, m *editor.CompletionMenu) {
		editor.DefaultCompletions(c, panel, m)
		panel.Background(bg)
	}
	st.RenderHover = func(c *ui.Context, panel ui.Element, h *editor.HoverCard) {
		editor.DefaultHover(c, panel, h)
		panel.Background(bg)
	}
	st.RenderFindBar = func(c *ui.Context, bar ui.Element, f *editor.FindBar) {
		editor.DefaultFindBar(c, bar, f)
		bar.Background(bg)
	}
	st.RenderGoToLine = func(c *ui.Context, bar ui.Element, g *editor.GoToLineBar) {
		editor.DefaultGoToLine(c, bar, g)
		bar.Background(bg)
	}
}

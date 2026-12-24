package pane

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// SolidEditorPopups gives a code editor's completions, hover card, find bar
// and go to line bar the pane's own color, opaque: the Desktop theme leaves
// surfaces transparent, which would show the code under them through. The
// color is read from theme as each popup is made, so it follows a theme
// change.
func SolidEditorPopups(st *editor.State, theme *ui.Theme) {
	solid := func(el ui.Element) {
		bg := theme.Background
		bg.A = 255
		el.Style(s.Background(bg))
	}
	st.RenderCompletions = func(panel ui.Element, m *editor.CompletionMenu) {
		editor.DefaultCompletions(panel, m)
		solid(panel)
	}
	st.RenderHover = func(panel ui.Element, h *editor.HoverCard) {
		editor.DefaultHover(panel, h)
		solid(panel)
	}
	st.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		editor.DefaultFindBar(bar, f)
		solid(bar)
	}
	st.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
		editor.DefaultGoToLine(bar, g)
		solid(bar)
	}
}

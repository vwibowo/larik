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
	st.RenderCompletions = func(panel ui.Element, m *editor.CompletionMenu) {
		editor.DefaultCompletions(panel, m)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		panel.Background(bg)
	}
	st.RenderHover = func(panel ui.Element, h *editor.HoverCard) {
		editor.DefaultHover(panel, h)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		panel.Background(bg)
	}
	st.RenderFindBar = func(bar ui.Element, f *editor.FindBar) {
		editor.DefaultFindBar(bar, f)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		bar.Background(bg)
	}
	st.RenderGoToLine = func(bar ui.Element, g *editor.GoToLineBar) {
		editor.DefaultGoToLine(bar, g)
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		bar.Background(bg)
	}
}

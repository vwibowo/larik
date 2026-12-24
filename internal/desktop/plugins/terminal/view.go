package terminal

import (
	mygoterminal "github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// View builds the Terminal plugin's content inside a host pane card.
func View(term *mygoterminal.Terminal) ui.Element {
	return mygoterminal.View(term).Style(s.Width(s.Fill), s.Height(s.Fill))
}

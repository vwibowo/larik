package terminal

import (
	mygoterminal "github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"
)

// View builds the Terminal plugin's content inside a host pane card.
func View(c *ui.Context, term *mygoterminal.Terminal) ui.Element {
	return mygoterminal.View(c, term).Fill()
}

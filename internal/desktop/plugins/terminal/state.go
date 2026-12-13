package terminal

import (
	"encoding/json"

	mygoterminal "github.com/egoist/mygo/plugins/terminal"

	"larik/internal/desktop/rex"
)

// State owns one terminal view and its attached session stream. The Desktop
// host owns the session ID and decides whether to kill or detach it.
type State struct {
	Term     *mygoterminal.Terminal
	Stream   *rex.Stream
	FontSize float32
}

func (*State) Kind() string { return "terminal" }

func (s *State) Save() json.RawMessage {
	saved := Saved{FontSize: s.FontSize}
	if s.Term != nil {
		saved.Cols, saved.Rows = s.Term.Size()
	}
	b, _ := json.Marshal(saved)
	return b
}

func (s *State) Close() {
	if s.Term != nil {
		s.Term.Close()
		s.Term = nil
	}
}

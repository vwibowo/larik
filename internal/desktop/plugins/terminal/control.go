package terminal

import (
	"errors"
	"strings"

	mygoterminal "github.com/egoist/mygo/plugins/terminal"
)

type ControlRequest struct {
	Action string
	Limit  int
	Text   string
	Enter  bool
}

// Control handles the Terminal plugin's read and send actions after the host
// has authorized the caller and resolved a pane ID.
func Control(term *mygoterminal.Terminal, request ControlRequest) (any, error) {
	if term == nil {
		return nil, errors.New("pane is not a terminal")
	}
	switch request.Action {
	case "read":
		limit := request.Limit
		if limit <= 0 || limit > 200 {
			limit = 50
		}
		lines := strings.Split(term.Text(), "\n")
		if len(lines) > limit {
			lines = lines[len(lines)-limit:]
		}
		text := strings.Join(lines, "\n")
		if len(text) > 128<<10 {
			text = text[len(text)-(128<<10):]
		}
		return map[string]any{"text": text}, nil
	case "send":
		if len(request.Text) > 64<<10 {
			return nil, errors.New("terminal input exceeds 64 KiB")
		}
		text := request.Text
		if request.Enter {
			text += "\r"
		}
		term.Send([]byte(text))
		return map[string]any{"sent": len(text)}, nil
	default:
		return nil, errors.New("unknown Terminal action")
	}
}

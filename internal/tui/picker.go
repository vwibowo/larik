package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Choice is one line a picker offers: Spec is what is acted on, Detail is shown dimmed beside it.
type Choice struct{ Spec, Detail string }

const pickRows = 10

// picker is a list the person moves through with the arrow keys; typing filters it.
type picker struct {
	title  string
	all    []Choice
	filter string
	sel    int // index into visible()
	onPick func(Choice)
	// onClose runs when the list closes without a choice (esc, or enter with nothing to pick).
	onClose func()
}

func (p *picker) visible() []int {
	f := strings.ToLower(p.filter)
	var out []int
	for i, c := range p.all {
		if f == "" || strings.Contains(strings.ToLower(c.Spec+" "+c.Detail), f) {
			out = append(out, i)
		}
	}
	return out
}

// height is the rows the picker takes: a title line, the rows, a "more" line and the border.
func (p *picker) height() int { return min(max(len(p.visible()), 1), pickRows) + 6 }

// key handles a key; done is true when the picker should close.
func (p *picker) key(msg tea.KeyPressMsg) (done bool) {
	vis := p.visible()
	switch s := msg.String(); s {
	case "esc", "ctrl+c":
		if p.onClose != nil {
			p.onClose()
		}
		return true
	case "enter":
		if len(vis) > 0 {
			p.onPick(p.all[vis[p.sel]])
		} else if p.onClose != nil {
			p.onClose()
		}
		return true
	case "up":
		p.sel--
	case "down":
		p.sel++
	case "pgup":
		p.sel -= pickRows
	case "pgdown":
		p.sel += pickRows
	case "backspace":
		if r := []rune(p.filter); len(r) > 0 {
			p.filter = string(r[:len(r)-1])
		}
	case "ctrl+u":
		p.filter = ""
	default:
		if msg.Text != "" {
			p.filter += msg.Text
		}
	}
	p.sel = max(0, min(p.sel, len(p.visible())-1))
	return false
}

func (p *picker) view(width int) string {
	vis := p.visible()
	rows := min(max(len(vis), 1), pickRows)
	top := max(0, min(p.sel-rows/2, len(vis)-rows)) // keep the selection in the middle of the window
	help := "↑↓ move · type filter · enter pick · esc cancel"
	if width < 72 {
		help = "↑↓ move · enter pick · esc cancel"
	}
	lines := []string{accent.Render(p.title), dim.Render(help), "  " + p.filter + dim.Render("▏")}
	if len(vis) == 0 {
		lines = append(lines, dim.Render("  no match"))
	}
	for i := top; i < top+rows && i < len(vis); i++ {
		c := p.all[vis[i]]
		line := fmt.Sprintf("%s  %s", c.Spec, dim.Render(c.Detail))
		if i == p.sel {
			line = accent.Render("▸ ") + lipgloss.NewStyle().Bold(true).Render(c.Spec) + "  " + dim.Render(c.Detail)
		} else {
			line = "  " + line
		}
		lines = append(lines, lipgloss.NewStyle().MaxWidth(width-4).Render(line))
	}
	if more := len(vis) - (top + rows); more > 0 {
		lines = append(lines, dim.Render(fmt.Sprintf("  … %d more", more)))
	} else {
		lines = append(lines, "")
	}
	return boxSty.Width(width).Render(strings.Join(lines, "\n"))
}

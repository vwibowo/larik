package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
	"larik/internal/textutil"
	"larik/internal/tools"
)

// A tool card prints collapsed: a few lines of its output or diff, or a
// run of calls as one summary. A click on it, or ctrl+o for all of them,
// shows it in full. The card keeps what it was made from, so it is
// rendered again when that changes or the window is resized.

// toolCard is the state of one card in the conversation.
type toolCard struct{ expanded bool }

// expandedLines is how many lines of output an expanded card shows.
const expandedLines = 200

// maxCardOutput bounds the output one card keeps, so cards don't push
// the rest of the conversation out of what is held for scrolling.
const maxCardOutput = 16 << 10

// lines is how many lines of output the card being rendered shows: n, or
// up to expandedLines when it is expanded.
func (m *model) lines(n int) int {
	if m.expanded {
		return expandedLines
	}
	return n
}

// clip is truncateLines, saying how to see what a collapsed card left out.
func (m *model) clip(s string, n int) string {
	out := truncateLines(s, n)
	if out != s && m.cardWidth > 0 && !m.expanded {
		out += " " + m.expandHint()
	}
	return out
}

func (m *model) expandHint() string {
	if m.mouse {
		return "(click to expand)"
	}
	if key := m.keyHint(actToggleThinking, "to expand"); key != "" {
		return "(" + key + ")"
	}
	return ""
}

// renderCard renders a card at width, collapsed or expanded.
func (m *model) renderCard(card *toolCard, width int, render func() string) string {
	expanded, cardWidth := m.expanded, m.cardWidth
	m.expanded, m.cardWidth = card.expanded, width
	defer func() { m.expanded, m.cardWidth = expanded, cardWidth }()
	return render()
}

// cardOutput renders a card of the given source size now, keeping render
// to lay it out again.
func (m *model) cardOutput(size int, render func(*model) string) renderedOutputMsg {
	card := &toolCard{expanded: m.showThinking}
	out := m.renderOutput(size, func(m *model, width int) string {
		return m.renderCard(card, width, func() string { return render(m) })
	}, nil)
	out.card = card
	return out
}

func (m *model) printCard(size int, render func(*model) string) tea.Cmd {
	out := m.cardOutput(size, render)
	return func() tea.Msg { return out }
}

// trimCall is e with only what its card needs, and no more of the output
// than it can show.
func trimCall(e agent.Event) agent.Event {
	e.Images = nil
	if len(e.Output) > maxCardOutput {
		head, tail := e.Output[:maxCardOutput*3/4], e.Output[len(e.Output)-maxCardOutput/4:]
		e.Output = strings.ToValidUTF8(head, "") + "\n⋯\n" + strings.ToValidUTF8(tail, "")
	}
	return e
}

func callSize(e agent.Event) int {
	n := len(e.Output) + len(e.Input) + len(e.Display)
	for _, h := range e.Hunks {
		n += len(h.Text)
	}
	for _, c := range e.Changes {
		for _, h := range c.Hunks {
			n += len(h.Text)
		}
	}
	return n
}

// toggleCard expands or collapses the card shown by o, keeping the view
// where it is.
func (m *model) toggleCard(o *conversationOutput) {
	o.card.expanded = !o.card.expanded
	at := m.view.YOffset()
	m.restyleOutput(o)
	m.view.SetYOffset(at)
}

// toggleExpand expands or collapses every card and the thinking.
func (m *model) toggleExpand() tea.Cmd {
	m.showThinking = !m.showThinking
	// Keep the output at the top of the view there, unless following the end.
	bottom, top := m.view.AtBottom(), -1
	if o := m.outputAt(m.view.YOffset()); o != nil {
		for i := range m.outputs {
			if &m.outputs[i] == o {
				top = i
			}
		}
	}
	for i := range m.outputs {
		if c := m.outputs[i].card; c != nil {
			c.expanded = m.showThinking
		}
	}
	m.clearRenderedConversationOutputs()
	m.rewrapConversation()
	switch {
	case bottom:
		m.view.GotoBottom()
	case top >= 0 && top < len(m.outputs):
		m.view.SetYOffset(m.outputs[top].firstLine)
	}
	if m.showThinking {
		return m.showToast("Details shown" + paren(m.keyHint(actToggleThinking, "to collapse")))
	}
	return m.showToast("Details collapsed" + paren(m.keyHint(actToggleThinking, "to show")))
}

// numberedDiff renders hunks as a diff with line numbers, after a line
// counting what changed.
func (m *model) numberedDiff(path string, hunks []textutil.Hunk, limit int) string {
	added, removed, last := 0, 0, 0
	var rows []string // in textutil.Diff's form, "" between hunks
	var numbers []int
	for i, h := range hunks {
		added, removed = added+h.Added, removed+h.Removed
		if i > 0 {
			rows, numbers = append(rows, "  ⋯"), append(numbers, 0)
		}
		text := strings.Split(h.Text, "\n")
		lead := 0
		for lead < len(text) && strings.HasPrefix(text[lead], "  ") {
			lead++
		}
		old, next := h.OldStart-lead+1, h.NewStart-lead+1
		for _, row := range text {
			n := next
			switch {
			case strings.HasPrefix(row, "- "):
				n, old = old, old+1
			case strings.HasPrefix(row, "+ "):
				next++
			default:
				old, next = old+1, next+1
			}
			rows, numbers = append(rows, row), append(numbers, n)
			last = max(last, n)
		}
	}
	summary := make([]string, 0, 2)
	if added > 0 {
		summary = append(summary, "Added "+textutil.Plural(added, "line"))
	}
	if removed > 0 {
		verb := "removed "
		if added == 0 {
			verb = "Removed "
		}
		summary = append(summary, verb+textutil.Plural(removed, "line"))
	}
	out := []string{m.st.dim.Render(strings.Join(summary, ", "))}

	hidden := max(len(rows)-limit, 0)
	rows = rows[:len(rows)-hidden]
	gutter := len(strconv.Itoa(last))
	// The card's own indent is four columns.
	width := m.width - 4
	if m.cardWidth > 0 {
		width = m.cardWidth - 4
	}
	width = max(min(width, 160), 20)
	code := max(width-gutter-1, 10)
	clipped := make([]string, len(rows))
	for i, r := range rows {
		clipped[i] = ansi.Truncate(strings.ReplaceAll(r, "\t", "    "), code, "…")
	}
	colored := strings.Split(m.highlightLines(path, clipped), "\n")
	for i, row := range colored {
		if numbers[i] == 0 {
			out = append(out, m.st.dim.Render(strings.Repeat(" ", gutter)+" ⋯"))
			continue
		}
		num := fmt.Sprintf("%*d ", gutter, numbers[i])
		pad := strings.Repeat(" ", max(code-ansi.StringWidth(clipped[i]), 0))
		switch diffMarker(rows[i]) {
		case "+ ":
			num, pad = m.st.diffAdd.Inherit(m.st.diffAddBg).Render(num), m.st.diffAddBg.Render(pad)
		case "- ":
			num, pad = m.st.diffDel.Inherit(m.st.diffDelBg).Render(num), m.st.diffDelBg.Render(pad)
		default:
			num, pad = m.st.dim.Render(num), ""
		}
		out = append(out, num+row+pad)
	}
	if hidden > 0 {
		more := "… +" + textutil.Plural(hidden, "line")
		if !m.expanded && m.cardWidth > 0 {
			more += " " + m.expandHint()
		}
		out = append(out, m.st.dim.Render(more))
	}
	return strings.Join(out, "\n")
}

// shownFiles is how many changed files a collapsed command card shows.
const shownFiles = 3

// changeCards show what a command did to files, under its card.
func (m *model) changeCards(changes []textutil.FileChange) string {
	var out []string
	for i, c := range changes {
		if i == shownFiles && !m.expanded {
			out = append(out, m.st.dim.Render("… +"+textutil.Plural(len(changes)-i, "file")+" changed "+m.expandHint()))
			break
		}
		verb := "Update"
		switch {
		case c.Created:
			verb = "Write"
		case c.Deleted:
			verb = "Delete"
		}
		head := m.toolMark(false) + " " + lipgloss.NewStyle().Bold(true).Render(verb) +
			m.st.dim.Render("(") + m.shortPaths(c.Path) + m.st.dim.Render(")")
		out = append(out, head+"\n"+prefixLines(m.numberedDiff(c.Path, c.Hunks, m.lines(12)), "  ⎿ ", "    "))
	}
	return strings.Join(out, "\n")
}

// inputDiff rebuilds an edit's diff from its input, for a saved session,
// which doesn't keep what the card showed.
func inputDiff(name string, input []byte) string {
	var in struct {
		Old   string `json:"old_string"`
		New   string `json:"new_string"`
		Edits []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	_ = json.Unmarshal(input, &in)
	switch name {
	case "edit":
		return textutil.Diff(in.Old, in.New)
	case tools.MultiEditToolName:
		parts := make([]string, len(in.Edits))
		for i, e := range in.Edits {
			parts[i] = textutil.Diff(e.Old, e.New)
		}
		return strings.Join(parts, "\n  ⋯\n")
	}
	return ""
}

// turnFooter closes a turn: how long it took and when it ended.
func (m *model) turnFooter(took time.Duration, at time.Time) string {
	layout := "15:04"
	if y, d := at.Year(), at.YearDay(); y != time.Now().Year() || d != time.Now().YearDay() {
		layout = "Jan 2 15:04"
		if y != time.Now().Year() {
			layout = "Jan 2 2006 15:04"
		}
	}
	return "\n" + m.st.dim.Render("✻ Worked for "+elapsed(took)+" · "+at.Format(layout))
}

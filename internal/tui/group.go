package tui

import (
	"encoding/json"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"larik/internal/agent"
	"larik/internal/textutil"
)

// Consecutive calls, such as a model running a few commands to read files
// and search before it answers, print as one card ("Ran 6 commands")
// instead of one each, so the transcript shows what the model says rather
// than every step it took. The calls collect in m.grouped until something
// else is printed, which prints them first (see handleEvent), so the
// transcript stays in order. A run of one keeps its own card. Failures,
// diffs, background commands and task calls print on their own: those are
// what the user needs to see. Expanding a group shows every call's card.

// groupVerbs are the tools a run groups, with what the card says of them.
// read, grep, glob and the web tools come from older sessions and add-ons.
var groupVerbs = map[string]struct{ verb, noun string }{
	"bash":       {"ran", "command"},
	"read":       {"read", "file"},
	"grep":       {"searched", "pattern"},
	"glob":       {"listed", "glob"},
	"web_search": {"searched the web", "time"},
	"web_fetch":  {"fetched", "page"},
}

// groupable reports whether a finished call joins the run.
func (m *model) groupable(e agent.Event) bool {
	return groupableCall(e) && m.scriptOf(e.Agent, e.ToolID) == nil
}

// groupableCall is a successful top-level call to a tool in groupVerbs
// whose card would show nothing more than a summary.
func groupableCall(e agent.Event) bool {
	_, ok := groupVerbs[e.ToolName]
	return ok && e.Kind == agent.EvToolEnd && e.Agent == "" && (!e.IsError || quietMiss(e)) &&
		e.Display == "" && len(e.Changes) == 0 && diagnosticLines(e.Output) == "" && !backgroundBash(e)
}

// quietMiss is a command that printed nothing and exited 1, as rg, grep,
// diff and test do for "no match" or "false": an answer, not a failure.
func quietMiss(e agent.Event) bool {
	return e.ToolName == "bash" && strings.TrimSpace(e.Output) == "[exit code 1]"
}

// backgroundBash is a command started in the background: its card says
// which task to wait for.
func backgroundBash(e agent.Event) bool {
	var in struct{ Background bool }
	_ = json.Unmarshal(e.Input, &in)
	return e.ToolName == "bash" && in.Background
}

// endsGroup reports whether e prints something, so the run must print
// before it.
func (m *model) endsGroup(e agent.Event) bool {
	switch e.Kind {
	case agent.EvToolStart, agent.EvToolProgress, agent.EvTextDelta, agent.EvThinkingDelta, agent.EvToolCallDelta, agent.EvUsage:
		return false
	case agent.EvToolEnd:
		// A script's calls print with the script.
		return !m.groupable(e) && m.scriptOf(e.Agent, e.ToolID) == nil
	case agent.EvAssistant:
		// A reply that only calls tools prints nothing.
		if e.Message == nil {
			return false
		}
		for _, b := range e.Message.Blocks {
			if strings.TrimSpace(b.Text) != "" {
				return true
			}
		}
		return false
	}
	return true
}

// flushGroup prints the run collected so far, if any.
func (m *model) flushGroup() tea.Cmd {
	calls := m.grouped
	m.grouped = nil
	if len(calls) == 0 {
		return nil
	}
	out := m.groupOutput(calls)
	return func() tea.Msg { return out }
}

// groupOutput is the card of a run; a run of one keeps its own card.
func (m *model) groupOutput(calls []agent.Event) renderedOutputMsg {
	if len(calls) == 1 {
		return m.toolOutput(calls[0])
	}
	size := 0
	for _, c := range calls {
		size += callSize(c)
	}
	return m.cardOutput(size, func(m *model) string { return m.renderGroupCard(calls) })
}

// groupSummary is "Read 6 files · searched 3 patterns", in the order the
// tools first ran. Files read count once however often they were read.
func groupSummary(calls []agent.Event) string {
	counts := map[string]int{}
	seen := map[string]bool{}
	var order []string
	for _, c := range calls {
		if _, ok := counts[c.ToolName]; !ok {
			order = append(order, c.ToolName)
		}
		if c.ToolName == "read" {
			var in struct{ Path string }
			_ = json.Unmarshal(c.Input, &in)
			if seen[in.Path] {
				continue
			}
			seen[in.Path] = true
		}
		counts[c.ToolName]++
	}
	parts := make([]string, len(order))
	for i, name := range order {
		v := groupVerbs[name]
		parts[i] = v.verb + " " + textutil.Plural(counts[name], v.noun)
	}
	s := strings.Join(parts, " · ")
	return strings.ToUpper(s[:1]) + s[1:]
}

// renderGroupCard is a run's card: its summary, and what each call was
// about on one line beneath, or each call's card when expanded.
func (m *model) renderGroupCard(calls []agent.Event) string {
	head := m.toolMark(false) + " " + lipgloss.NewStyle().Bold(true).Render(groupSummary(calls))
	if m.expanded {
		cards := []string{head}
		for _, c := range calls {
			cards = append(cards, prefixLines(m.renderToolCard(c), "  "))
		}
		return strings.Join(cards, "\n")
	}
	head += " " + m.st.dim.Render(m.expandHint())
	titles := make([]string, len(calls))
	for i, c := range calls {
		titles[i] = groupTitle(c, m.shortPaths)
	}
	width := 100
	if m.width > 0 {
		width = max(m.width-8, 20)
	}
	return head + "\n" + prefixLines(m.st.dim.Render(ansi.Truncate(strings.Join(titles, ", "), width, "…")), "  ⎿ ", "    ")
}

// groupTitle names one call of a run: a command's description, or its
// first line when it has none; other tools by their usual title.
func groupTitle(e agent.Event, shorten func(string) string) string {
	if e.ToolName != "bash" {
		return toolTitle(e.ToolName, e.Input, shorten)
	}
	var in map[string]any
	_ = json.Unmarshal(e.Input, &in)
	if d := bashDescription(in); d != "" {
		return d
	}
	cmd := strings.TrimSpace(str(in["command"]))
	first := textutil.FirstLine(cmd)
	if first != cmd {
		first += " …"
	}
	if shorten != nil {
		first = shorten(first)
	}
	return first
}

// groupLine is the live view's note of a run not yet printed.
func (m *model) groupLine() string {
	if len(m.grouped) == 0 {
		return ""
	}
	return m.st.ok.Render("● ") + m.st.dim.Render(groupSummary(m.grouped))
}

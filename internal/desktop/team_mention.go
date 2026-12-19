package desktop

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"

	tasksplugin "larik/internal/desktop/plugins/tasks"
	"larik/internal/desktop/team"
)

// Mentions of teammates in the task line: "@engineer bump the deps", or
// "bump the deps @engineer". Typing @ offers the team's roles; the first
// mention of a role decides who takes the task.

// mentionRe finds a mention: an @ at the start or after a space, a handle,
// and perhaps a mark of punctuation, then a space or the end. "@types/node"
// and "a@b.com" are not mentions.
var mentionRe = regexp.MustCompile(`(?:^|\s)(@([A-Za-z][A-Za-z0-9-]*))[,.:;!?]?(?:\s|$)`)

// findMention is the first mention of a role of cfg in draft, as byte
// offsets of "@handle". A first word that looks like a mention but names
// no role is an error, as a likely typo; one later on is left as text.
func findMention(draft string, cfg team.Config) (handle string, start, end int, err error) {
	for i, m := range mentionRe.FindAllStringSubmatchIndex(draft, -1) {
		word := draft[m[2]:m[3]]
		if r, ok := cfg.Role(word); ok {
			return r.Handle, m[2], m[3], nil
		}
		if i == 0 && strings.TrimSpace(draft[:m[2]]) == "" {
			return "", 0, 0, fmt.Errorf("the team has no role %s; it has %s", word, roleList(cfg))
		}
	}
	return "", -1, -1, nil
}

// mentionAt is the mention being typed at the caret, as rune offsets: an @
// at the start or after a space, then handle characters up to the caret.
func mentionAt(text []rune, caret int) (from int, query string, ok bool) {
	if caret < 0 || caret > len(text) {
		return 0, "", false
	}
	i := caret
	for i > 0 && isHandleRune(text[i-1]) {
		i--
	}
	if i == 0 || text[i-1] != '@' {
		return 0, "", false
	}
	at := i - 1
	if at > 0 && !unicode.IsSpace(text[at-1]) {
		return 0, "", false
	}
	return at, strings.ToLower(string(text[i:caret])), true
}

func isHandleRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-'
}

// mentionMatches are the roles whose handle or name starts with query, or
// failing that contains it.
func mentionMatches(cfg team.Config, query string) []team.Role {
	var prefix, inside []team.Role
	for _, r := range cfg.Roles {
		h, n := r.Handle, strings.ToLower(r.Name)
		switch {
		case strings.HasPrefix(h, query) || strings.HasPrefix(n, query):
			prefix = append(prefix, r)
		case strings.Contains(h, query) || strings.Contains(n, query):
			inside = append(inside, r)
		}
	}
	return append(prefix, inside...)
}

// roleBlurb says what a role does on the team, briefly.
func roleBlurb(r team.Role) string {
	var parts []string
	switch {
	case r.Reviews:
		parts = append(parts, "reviews finished work")
	case r.Branch:
		parts = append(parts, "changes code on a branch")
	default:
		parts = append(parts, "plans and adds tasks")
	}
	return strings.Join(append(parts, agentLabel(r)), " · ")
}

// agentLabel names what plays a role, as "Claude Code, opus" or
// "aider".
func agentLabel(r team.Role) string {
	id := r.AgentID()
	name := id
	if id == team.CustomAgent {
		name, _, _ = strings.Cut(strings.TrimSpace(r.Command), " ")
	} else if a, ok := team.AgentFor(id); ok {
		name = a.Name
	}
	if r.Model != "" {
		name += ", " + r.Model
	}
	return name
}

// mentionState is what the task line's completion shows this frame.
type mentionState struct {
	from, caret int
	matches     []team.Role
}

// mentionInput follows the mention typed at the caret of in, and takes the
// keys that choose among the roles while their list shows. It tells
// whether Enter chose a role, so it doesn't add the task.
func (a *App) mentionInput(in ui.Element, s *tasksplugin.State, cfg team.Config) (m mentionState, chose bool) {
	if !in.Focused() || in.Composing() {
		return m, false
	}
	start, end := in.TextSelection()
	if start != end {
		return m, false
	}
	from, query, ok := mentionAt([]rune(s.Draft), end)
	if !ok || s.MentionHidden {
		return m, false
	}
	m = mentionState{from: from, caret: end, matches: mentionMatches(cfg, query)}
	if len(m.matches) == 0 {
		return m, false
	}
	// A whole handle typed, followed by nothing: Enter adds the task.
	if len(m.matches) == 1 && m.matches[0].Handle == query && in.Submitted() {
		return mentionState{}, false
	}
	s.MentionSel = min(max(s.MentionSel, 0), len(m.matches)-1)
	// Each key is asked every frame the list shows, so the input claims
	// them all: Tab doesn't move the focus, nor the arrows the caret.
	down, up := in.Shortcut(0, ui.KeyDown), in.Shortcut(0, ui.KeyUp)
	esc, tab := in.Shortcut(0, ui.KeyEscape), in.Shortcut(0, ui.KeyTab)
	switch {
	case down:
		s.MentionSel = (s.MentionSel + 1) % len(m.matches)
	case up:
		s.MentionSel = (s.MentionSel + len(m.matches) - 1) % len(m.matches)
	case esc:
		s.MentionHidden = true
		return mentionState{}, false
	case tab || in.Submitted():
		a.chooseMention(in, s, m, m.matches[s.MentionSel])
		return mentionState{}, true
	}
	return m, false
}

// chooseMention puts "@handle " in place of the mention being typed.
func (a *App) chooseMention(in ui.Element, s *tasksplugin.State, m mentionState, r team.Role) {
	in.ReplaceText(m.from, m.caret, "@"+r.Handle+" ")
	s.MentionSel, s.Err = 0, ""
}

// mentionList is the list of roles that match the mention being typed,
// under the task line; a click chooses one.
func (a *App) mentionList(c *ui.Context, k *colors, in ui.Element, s *tasksplugin.State, m mentionState) {
	ui.Column(c.Key("mentions")).FillWidth().Padding(4).Gap(1).Radius(10).Background(k.panel).Border(1, k.panelBorder).
		Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, 0.3)).Role(ui.RoleList).Label("Teammates").KeepFocus().Children(func() {
		for i, r := range m.matches {
			row := ui.ButtonBase(c.Key(r.Handle)).FillWidth().Padding(6, 9).Gap(9).Radius(7).AlignItems(ui.Center).Justify(ui.Start).
				Role(ui.RoleButton).Label("Assign to @" + r.Handle).Cursor(ui.CursorPointer)
			selected := i == s.MentionSel
			if selected {
				row.Background(k.accent.Alpha(0.22))
			} else if row.Hovered() {
				row.Background(k.hover)
			}
			row.Children(func() {
				glyph := "bot"
				if r.Reviews {
					glyph = "check"
				} else if r.Branch {
					glyph = "git-branch"
				}
				ui.Box(c).Size(24, 24).Radius(12).Center().Background(k.accent.Alpha(0.16)).Shrink(0).Children(func() {
					ui.Icon(c, icon(glyph)).Size(13, 13).TextColor(k.accent)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "@"+r.Handle).FontSize(12.5).FontWeight(650).TextColor(k.text)
						ui.Text(c, r.Name).FontSize(12).TextColor(k.textMuted).SingleLine()
					})
					ui.Text(c, roleBlurb(r)).FontSize(11).TextColor(k.textFaint).SingleLine().Ellipsis("…")
				})
				if selected {
					ui.Text(c, "↩").FontSize(11).TextColor(k.textFaint).Shrink(0)
				}
			})
			if row.Clicked() {
				a.chooseMention(in, s, m, r)
				in.Focus()
			}
		}
	})
}

// assignChips are the team's roles under the task line, the one the task
// goes to now marked; a click makes it that one's.
func (a *App) assignChips(c *ui.Context, k *colors, in ui.Element, s *tasksplugin.State, cfg team.Config) {
	current, start, end, _ := findMention(s.Draft, cfg)
	defaulted := current == ""
	if defaulted {
		current = defaultRole(cfg)
	}
	ui.Row(c.Key("assign")).FillWidth().Gap(5).AlignItems(ui.Center).Padding(0, 2).ClipX().KeepFocus().Children(func() {
		ui.Text(c, "Assign to").FontSize(11).TextColor(k.textFaint).Shrink(0).Margin(0, 3, 0, 0)
		for _, r := range cfg.Roles {
			on := r.Handle == current
			chip := ui.ButtonBase(c.Key("chip-"+r.Handle)).Padding(2, 8).Radius(10).Gap(4).AlignItems(ui.Center).
				Role(ui.RoleButton).Label("Assign to @" + r.Handle).Tooltip(r.Name + ": " + roleBlurb(r)).Cursor(ui.CursorPointer).Shrink(0)
			switch {
			case on:
				chip.Background(k.accent.Alpha(0.22)).Border(1, k.accent.Alpha(0.5))
			case chip.Hovered():
				chip.Background(k.hover).Border(1, k.cardBorder)
			default:
				chip.Border(1, k.cardBorder)
			}
			chip.Children(func() {
				color := k.textMuted
				if on {
					color = k.accent
				}
				ui.Text(c, "@"+r.Handle).FontSize(11).FontWeight(600).TextColor(color)
			})
			if chip.Clicked() && !on {
				a.assignTo(in, s, r, start, end)
				in.Focus()
			}
		}
		if defaulted && strings.TrimSpace(s.Draft) != "" {
			ui.Text(c, "by default").FontSize(10.5).TextColor(k.textFaint).Shrink(0)
		}
	})
}

// assignTo makes the task line's mention @handle: in place of the one it
// has, or first.
func (a *App) assignTo(in ui.Element, s *tasksplugin.State, r team.Role, start, end int) {
	if start >= 0 {
		runes := []rune(s.Draft[:start])
		in.ReplaceText(len(runes), len(runes)+len([]rune(s.Draft[start:end])), "@"+r.Handle)
	} else {
		in.ReplaceText(0, 0, "@"+r.Handle+" ")
	}
	s.Err = ""
}

// defaultRole takes a task that names no one: the planner, else the
// first role.
func defaultRole(cfg team.Config) string {
	if r, ok := cfg.Role("planner"); ok {
		return r.Handle
	}
	return cfg.Roles[0].Handle
}

// withoutMention is draft without the mention from start to end: "@engineer,
// fix it" is "fix it", and "fix it @engineer, then test" is "fix it, then
// test".
func withoutMention(draft string, start, end int) string {
	before := strings.TrimRightFunc(draft[:start], unicode.IsSpace)
	after := draft[end:]
	if after != "" && strings.ContainsAny(after[:1], ",.:;!?") {
		if before != "" {
			before += after[:1]
		}
		after = after[1:]
	}
	after = strings.TrimLeftFunc(after, unicode.IsSpace)
	if before == "" || after == "" {
		return before + after
	}
	return before + " " + after
}

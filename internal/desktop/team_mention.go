package desktop

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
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

// mentionState is the mention being typed at the caret: where it starts,
// the caret, what is typed of the handle, and the roles it matches.
type mentionState struct {
	from, caret int
	query       string
	matches     []team.Role
}

// mentionInput follows the mention typed at the caret of in, and takes the
// keys that choose among the roles while their list shows: Tab and Enter
// choose, the arrows move, Escape closes the list. It returns what the
// list shows now, following the revision.
func (a *App) mentionInput(in *ui.TextInputElement, s *tasksplugin.State, cfg func() team.Config) func() mentionState {
	rev := a.revision()
	now := func() mentionState {
		rev.Track()
		if !in.Focused() || in.Composing() || s.MentionHidden {
			return mentionState{}
		}
		start, end := in.TextSelection()
		if start != end {
			return mentionState{}
		}
		from, query, ok := mentionAt([]rune(s.Draft), end)
		if !ok {
			return mentionState{}
		}
		m := mentionState{from: from, caret: end, query: query, matches: mentionMatches(cfg(), query)}
		if len(m.matches) == 0 {
			return mentionState{}
		}
		return m
	}
	ui.Watch(func() bool { return now().matches != nil }, func(on, _ bool) { s.Mention = on })
	in.OnTextKey(func(k ui.TextKey) bool {
		m := now()
		if m.matches == nil || k.Mods != 0 {
			return false
		}
		sel := min(max(s.MentionSel, 0), len(m.matches)-1)
		defer a.bump()
		switch k.Key {
		case ui.KeyDown:
			s.MentionSel = (sel + 1) % len(m.matches)
		case ui.KeyUp:
			s.MentionSel = (sel + len(m.matches) - 1) % len(m.matches)
		case ui.KeyEscape:
			s.MentionHidden = true
		case ui.KeyEnter:
			// A whole handle typed, followed by nothing: Enter adds the task.
			if len(m.matches) == 1 && m.matches[0].Handle == m.query {
				return false
			}
			a.chooseMention(in, s, m, m.matches[sel])
		case ui.KeyTab:
			a.chooseMention(in, s, m, m.matches[sel])
		default:
			return false
		}
		return true
	})
	return now
}

// chooseMention puts "@handle " in place of the mention being typed.
func (a *App) chooseMention(in *ui.TextInputElement, s *tasksplugin.State, m mentionState, r team.Role) {
	in.ReplaceText(m.from, m.caret, "@"+r.Handle+" ")
	s.MentionSel, s.Err = 0, ""
}

// mentionList is the list of roles that match the mention being typed,
// under the task line; a click chooses one.
func (a *App) mentionList(k *colors, in *ui.TextInputElement, s *tasksplugin.State, mention func() mentionState) {
	key := func() string {
		m := mention()
		if m.matches == nil {
			return ""
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d:", min(max(s.MentionSel, 0), len(m.matches)-1))
		for _, r := range m.matches {
			fmt.Fprintf(&b, "%s|%s|%s;", r.Handle, r.Name, roleBlurb(r))
		}
		return b.String()
	}
	ui.DynamicOn(key, func(shown string) {
		m := mention()
		if shown == "" || m.matches == nil {
			return
		}
		sel := min(max(s.MentionSel, 0), len(m.matches)-1)
		ui.Column().Key("mentions").Style(style.Width(style.Fill), style.Padding(4), style.Gap(1), style.Radius(10), style.Background(k.panel), style.BorderWidth(1), style.BorderColor(k.panelBorder), style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: -6, Color: style.RGBA(0, 0, 0, 0.3)})).Role(ui.RoleList).Label("Teammates").KeepFocus().Children(func() {
			for i, r := range m.matches {
				selected := i == sel
				look := style.Hover(style.Background(k.hover))
				if selected {
					look = style.Background(k.accent.Alpha(0.22))
				}
				row := ui.ButtonBase().Key(r.Handle).Style(style.Width(style.Fill), style.Padding(6, 9), style.Gap(9), style.Radius(7), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer), look).Role(ui.RoleButton).Label("Assign to @" + r.Handle)
				row.Children(func() {
					glyph := "bot"
					if r.Reviews {
						glyph = "check"
					} else if r.Branch {
						glyph = "git-branch"
					}
					ui.Box().Style(style.Width(24), style.Height(24), style.Radius(12), style.Align(style.Center), style.Justify(style.Center), style.Background(k.accent.Alpha(0.16)), style.NoShrink(true)).Children(func() {
						ui.Icon(icon(glyph)).Style(style.Width(13), style.Height(13), style.TextColor(k.accent))
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
						ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
							ui.Text("@"+r.Handle).Style(style.FontSize(12.5), style.FontWeight(650), style.TextColor(k.text))
							ui.Text(r.Name).Style(style.FontSize(12), style.TextColor(k.textMuted), style.SingleLine(true))
						})
						ui.Text(roleBlurb(r)).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.Ellipsis("…"))
					})
					if selected {
						ui.Text("↩").Style(style.FontSize(11), style.TextColor(k.textFaint), style.NoShrink(true))
					}
				})
				row.OnClick(func() {
					if m := mention(); m.matches != nil {
						a.chooseMention(in, s, m, r)
					}
					in.Focus()
					a.bump()
				})
			}
		})
	})
}

// assignChips are the team's roles under the task line, the one the task
// goes to now marked; a click makes it that one's.
func (a *App) assignChips(k *colors, in *ui.TextInputElement, s *tasksplugin.State, cfg func() team.Config) {
	rev := a.revision()
	type chips struct {
		current, roles string
		defaulted      bool
	}
	look := pane.Live(rev, func() chips {
		c := cfg()
		current, _, _, _ := findMention(s.Draft, c)
		defaulted := current == ""
		if defaulted {
			current = defaultRole(c)
		}
		var roles strings.Builder
		for _, r := range c.Roles {
			fmt.Fprintf(&roles, "%s|%s|%s;", r.Handle, r.Name, roleBlurb(r))
		}
		return chips{current, roles.String(), defaulted && strings.TrimSpace(s.Draft) != ""}
	})
	ui.DynamicOn(look, func(l chips) {
		ui.Row().Key("assign").Style(style.Width(style.Fill), style.Gap(5), style.Align(style.Center), style.Padding(0, 2), style.Overflow(style.ClipX)).KeepFocus().Children(func() {
			ui.Text("Assign to").Style(style.FontSize(11), style.TextColor(k.textFaint), style.NoShrink(true), style.Margin(0, 3, 0, 0))
			for _, r := range cfg().Roles {
				on := r.Handle == l.current
				var look style.Attr
				switch {
				case on:
					look = style.Of(style.Background(k.accent.Alpha(0.22)), style.BorderWidth(1), style.BorderColor(k.accent.Alpha(0.5)))
				default:
					look = style.Of(style.BorderWidth(1), style.BorderColor(k.cardBorder), style.Hover(style.Background(k.hover)))
				}
				chip := ui.ButtonBase().Key("chip-"+r.Handle).Style(style.Padding(2, 8), style.Radius(10), style.Gap(4), style.Align(style.Center), style.Cursor(style.CursorPointer), style.NoShrink(true), look).Role(ui.RoleButton).Label("Assign to @" + r.Handle).Tooltip(r.Name + ": " + roleBlurb(r))
				chip.Children(func() {
					color := k.textMuted
					if on {
						color = k.accent
					}
					ui.Text("@"+r.Handle).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(color))
				})
				chip.OnClick(func() {
					if on {
						return
					}
					_, start, end, _ := findMention(s.Draft, cfg())
					a.assignTo(in, s, r, start, end)
					in.Focus()
					a.bump()
				})
			}
			if l.defaulted {
				ui.Text("by default").Style(style.FontSize(10.5), style.TextColor(k.textFaint), style.NoShrink(true))
			}
		})
	})
}

// assignTo makes the task line's mention @handle: in place of the one it
// has, or first.
func (a *App) assignTo(in *ui.TextInputElement, s *tasksplugin.State, r team.Role, start, end int) {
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

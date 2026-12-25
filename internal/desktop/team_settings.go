package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	"larik/internal/desktop/team"
)

// openSettingsTo shows Settings at the section titled title.
func (a *App) openSettingsTo(title string) {
	for i, e := range settingsEntries {
		if e.title == title {
			a.settingsSection = i
		}
	}
	a.openSettings()
}

// teamSettings edits the Workspace's AI team: how hard it works, and its
// roles, each a CLI agent with a job.
func (a *App) teamSettings() {
	// The Settings window is made anew as the theme or appearance changes
	// (settingsLook), so the theme is read once.
	t := ui.Untrack(ui.Current().Theme)
	rev := a.revision()
	save := func() {
		a.savePreferences()
		if a.team != nil {
			a.team.Poke()
		}
		a.bump()
	}
	settingsGroup("Workspace team", func() {
		number := func(key, title, desc string, value func(*team.Config) *int, def, lo, hi int) {
			settingsRow(title, desc, func() {
				v := pane.Field(rev, func() float64 {
					if n := *value(editTeam()); n != 0 {
						return float64(n)
					}
					return float64(def)
				}, func(v float64) { *value(editTeam()) = int(v) })
				ui.NumberInput(v, float64(lo), float64(hi), 1).Key(key).Style(style.Width(120)).Label(title).OnChange(save)
			})
		}
		number("team-workers", "Workers", "How many tasks run at once. Tasks in the same repository always run one at a time.", func(c *team.Config) *int { return &c.Workers }, team.DefaultWorkers, 1, team.MaxWorkers)
		settingsDivider()
		number("team-attempts", "Attempts", "How many times a task that fails runs before it stays failed.", func(c *team.Config) *int { return &c.Attempts }, team.DefaultAttempts, 1, 10)
		settingsDivider()
		number("team-rounds", "Review rounds", "How many times review may send a task back before it waits for you.", func(c *team.Config) *int { return &c.Rounds }, team.DefaultRounds, 1, 10)
		settingsDivider()
		number("team-timeout", "Time limit (minutes)", "A task running longer is stopped and counts as failed.", func(c *team.Config) *int { return &c.TimeoutMinutes }, team.DefaultTimeout, 5, 24*60)
		settingsDivider()
		settingsRow("Paused", "Start no new tasks; those running go on.", func() {
			paused := pane.Field(rev, func() bool { return editTeam().Paused }, func(on bool) { editTeam().Paused = on })
			ui.Switch(paused, "").Key("team-paused").Label("Pause the team").OnChange(save)
		})
	})
	a.teamRoles(t, save)
	settingsGroup("A project's own team", func() {
		settingsRow("Project team", "Save a "+team.ProjectFile+" in a project to give tasks in it their own roles or bounds. "+
			`For example: {"workers": 2, "roles": [{"name": "Engineer", "handle": "engineer", "agent": "codex", "model": "gpt-6-sol", "branch": true}]}`, func() {})
	})
}

func newHandle(cfg *team.Config) string {
	for i := 1; ; i++ {
		h := fmt.Sprintf("role%d", i)
		if _, taken := cfg.Role(h); !taken {
			return h
		}
	}
}

// teamRoles is the team's roles, a card each, under a heading with what
// adds one or brings the starting team back. The cards are made anew as
// roles come or go; an edit or a move changes the roles in place, which
// the cards follow.
func (a *App) teamRoles(t *ui.Theme, save func()) {
	rev := a.revision()
	ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End), style.Padding(0, 2)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				ui.Text("Roles").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(t.TextMuted))
				settingsHint("Each role is a CLI agent with the model you pick. Mention it in a task, as @engineer, to give it the task.")
			})
			ui.Button("Reset").Key("team-reset").Tooltip("Go back to the planner, engineer and tech lead").OnClick(func() {
				editTeam().Roles = team.DefaultConfig().Roles
				save()
			})
			ui.Button("Add role").Key("team-add").Disabled(pane.Bool(rev, func() bool { return len(editTeam().Roles) >= team.MaxRoles })).OnClick(func() {
				cfg := editTeam()
				cfg.Roles = append(cfg.Roles, team.Role{Name: "New role", Handle: newHandle(cfg), Agent: "claude"})
				save()
			})
		})
		ui.DynamicOn(pane.Live(rev, func() int { return len(editTeam().Roles) }), func(n int) {
			ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
				for i := range n {
					a.roleCard(t, i, n, save)
				}
			})
		})
		invalid := pane.Live(rev, func() string {
			if err := editTeam().Validate(); err != nil {
				return "The team is not in use until this is fixed: " + err.Error()
			}
			return ""
		})
		ui.Show(func() bool { return invalid() != "" }, func() {
			ui.Text(invalid).Style(style.FontSize(11.5), style.TextColor(t.Danger), style.Padding(0, 2))
		})
	})
}

// roleCard edits the i-th of n roles.
func (a *App) roleCard(t *ui.Theme, i, n int, save func()) {
	rev := a.revision()
	r := func() *team.Role {
		if cfg := editTeam(); i < len(cfg.Roles) {
			return &cfg.Roles[i]
		}
		return &team.Role{}
	}
	k := colorsOf()
	key := func(s string) any { return fmt.Sprintf("role-%s-%d", s, i) }
	// A move or a removal changes the roles after the click that asks.
	change := func(fn func(cfg *team.Config)) {
		a.later(func() {
			if cfg := editTeam(); i < len(cfg.Roles) {
				fn(cfg)
				a.savePreferences()
				if a.team != nil {
					a.team.Poke()
				}
			}
		})
	}
	field := func(get func(*team.Role) *string) *ui.Signal[string] {
		return pane.Field(rev, func() string { return *get(r()) }, func(v string) { *get(r()) = v })
	}
	toggle := func(get func(*team.Role) *bool) *ui.Signal[bool] {
		return pane.Field(rev, func() bool { return *get(r()) }, func(v bool) { *get(r()) = v })
	}
	settingsGroup("", func() {
		// Who: an icon for what it does, its name and its handle.
		ui.Row().Key(key("head")).Style(style.Width(style.Fill), style.Padding(12, 12, 12, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.Background(k.accent.Alpha(0.16)), style.NoShrink(true)).Children(func() {
				ui.DynamicOn(pane.Live(rev, func() string { return roleGlyph(*r()) }), func(glyph string) {
					ui.Icon(icon(glyph)).Style(style.Width(15), style.Height(15), style.TextColor(k.accent))
				})
			})
			ui.TextInput(field(func(r *team.Role) *string { return &r.Name })).Placeholder("Name").OnChange(save).
				Key(key("name")).Style(style.Width(170), style.FontWeight(600)).Label("Role name")
			ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
				ui.Text("@").Style(style.FontSize(13), style.TextColor(t.TextMuted))
				handle := pane.Field(rev, func() string { return r().Handle }, func(v string) {
					r().Handle = strings.ToLower(strings.TrimPrefix(v, "@"))
				})
				ui.TextInput(handle).Placeholder("handle").OnChange(save).Key(key("handle")).Style(style.Width(130)).Label("Role handle, as tasks mention it")
			})
			ui.Spacer()
			toolButton(k, "arrow-up", "Move up", nil, func() bool { return i == 0 }, func() {
				change(func(cfg *team.Config) {
					if i > 0 {
						cfg.Roles[i-1], cfg.Roles[i] = cfg.Roles[i], cfg.Roles[i-1]
					}
				})
			}).Key(key("up"))
			toolButton(k, "arrow-down", "Move down", nil, func() bool { return i == n-1 }, func() {
				change(func(cfg *team.Config) {
					if i+1 < len(cfg.Roles) {
						cfg.Roles[i], cfg.Roles[i+1] = cfg.Roles[i+1], cfg.Roles[i]
					}
				})
			}).Key(key("down"))
			toolButton(k, "trash-2", "Remove the role", nil, func() bool { return n == 1 }, func() {
				change(func(cfg *team.Config) { cfg.Roles = append(cfg.Roles[:i:i], cfg.Roles[i+1:]...) })
			}).Key(key("remove"))
		})
		settingsDivider()
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16, 14, 16), style.Gap(10)).Children(func() {
			a.roleAgent(t, r, key, save)
			formRow("Instructions", func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					ui.TextArea(field(func(r *team.Role) *string { return &r.Prompt })).
						Placeholder("What this role does, as the agent is told it").Key(key("prompt")).
						Style(style.Width(style.Fill), style.Height(pane.Live(rev, func() float32 { return a.rolePromptHeight(i) }))).
						Label("Role instructions").OnChange(save)
					a.rolePromptGrip(key, i)
				})
			})
			formRow("Works", func() {
				ui.Row().Style(style.Grow(1), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					ui.Switch(toggle(func(r *team.Role) *bool { return &r.Branch }), "").Key(key("branch")).Label("Changes code on a branch of its own per task").OnChange(save)
					ui.Text("On a branch per task").Style(style.FontSize(12), style.TextColor(t.Text), style.Margin(0, 14, 0, 0))
					ui.Switch(toggle(func(r *team.Role) *bool { return &r.Reviews }), "").Key(key("reviews")).Label("Reviews finished work").OnChange(save)
					ui.Text("Reviews finished work").Style(style.FontSize(12), style.TextColor(t.Text))
					ui.Spacer()
					ui.Text("At most at once").Style(style.FontSize(12), style.TextColor(t.TextMuted))
					most := pane.Field(rev, func() float64 { return float64(r().Max) }, func(v float64) { r().Max = int(v) })
					ui.NumberInput(most, 0, team.MaxWorkers, 1).Key(key("max")).Style(style.Width(110)).Label("At most at once, 0 for no limit of its own").OnChange(save)
				})
			})
			warn := pane.Live(rev, func() string {
				r := r()
				if r.AgentID() == team.CustomAgent && !strings.Contains(r.Command, "LARIK_TASK_PROMPT") && strings.TrimSpace(r.Command) != "" {
					return "The command doesn't pass $LARIK_TASK_PROMPT, so the agent won't be told its task."
				}
				return ""
			})
			ui.Show(func() bool { return warn() != "" }, func() {
				ui.Text(warn).Style(style.FontSize(11.5), style.TextColor(t.Danger))
			})
			invalid := pane.Live(rev, func() string {
				if err := r().Validate(); err != nil {
					return err.Error()
				}
				return ""
			})
			ui.Show(func() bool { return invalid() != "" }, func() {
				ui.Text(invalid).Style(style.FontSize(11.5), style.TextColor(t.Danger))
			})
		})
	})
}

// roleGlyph is the icon of what a role does.
func roleGlyph(r team.Role) string {
	switch {
	case r.Reviews:
		return "check"
	case r.Branch:
		return "git-branch"
	}
	return "bot"
}

// formLabel is the width of the labels of a role's fields.
const formLabel = 84

// formRow is a field of a role: its label on the left, aligned with the
// others, and what edits it.
// The heights a role's instructions take: at first, and the least and
// most the grip under them drags them to.
const (
	rolePromptDefault float32 = 96
	rolePromptMin     float32 = 48
	rolePromptMax     float32 = 640
)

// rolePromptHeight is how tall the i-th role's instructions show.
func (a *App) rolePromptHeight(i int) float32 {
	if h, ok := a.rolePromptHeights[i]; ok {
		return h
	}
	return rolePromptDefault
}

// rolePromptGrip is the bar under a role's instructions that the pointer
// drags to make them taller or shorter, for reading long ones. A double
// click puts them back at their first height.
func (a *App) rolePromptGrip(key func(string) any, i int) {
	grip := ui.Box().Key(key("grip")).Style(style.Width(style.Fill), style.Height(10), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorResizeNS)).
		Tooltip("Drag to resize; double-click to reset").Children(func() {
		ui.Box().Style(style.Width(32), style.Height(3), style.Radius(1.5), style.Background(style.Palette.TextMuted.Alpha(0.35)))
	})
	var fromY, fromH float32
	grip.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Clicks == 2 {
				delete(a.rolePromptHeights, i)
				a.bump()
				return
			}
			fromY, fromH = ev.Window.Y, a.rolePromptHeight(i)
		case ui.PointerMove:
			if a.rolePromptHeights == nil {
				a.rolePromptHeights = map[int]float32{}
			}
			a.rolePromptHeights[i] = min(max(fromH+ev.Window.Y-fromY, rolePromptMin), rolePromptMax)
			a.bump()
		}
	})
}

func formRow(label string, content func()) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(formLabel), style.NoShrink(true), style.Padding(6, 0, 0, 0))
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(content)
	})
}

// roleAgent picks the agent that plays a role and its model, or its own
// command, and shows the command line it makes.
func (a *App) roleAgent(t *ui.Theme, r func() *team.Role, key func(string) any, save func()) {
	rev := a.revision()
	var names []string
	for _, ag := range team.Agents {
		names = append(names, ag.Name)
	}
	current := func() team.Agent { ag, _ := team.AgentFor(r().AgentID()); return ag }
	formRow("Agent", func() {
		choice := pane.Field(rev, func() string { return current().Name }, func(name string) {
			r := r()
			for _, ag := range team.Agents {
				if ag.Name != name || ag.ID == r.AgentID() {
					continue
				}
				if ag.ID == team.CustomAgent && r.Command == "" {
					// Start the command from what the role ran.
					r.Command, _ = r.Launch()
				}
				if !slices.Contains(ag.Models, r.Model) {
					r.Model = ""
				}
				r.Agent = ag.ID
			}
		})
		ui.Select(choice, names).Key(key("agent")).Style(style.Width(170)).Label("Agent that plays the role").OnChange(save)
		ui.Text("Model").Style(style.FontSize(12), style.TextColor(t.TextMuted), style.NoShrink(true), style.Margin(0, 0, 0, 8))
		hint := pane.Live(rev, func() string {
			if r().AgentID() == team.CustomAgent {
				return "optional, in $LARIK_TASK_MODEL"
			}
			return current().ModelHint
		})
		model := pane.Field(rev, func() string { return r().Model }, func(v string) { r().Model = strings.TrimSpace(v) })
		ui.Autocomplete(model, pane.Live(rev, func() []string { return current().Models })).
			Placeholder(hint).OnChange(save).Key(key("model")).Style(style.Grow(1), style.MinWidth(120)).
			Label("Model, empty for the agent's default")
	})
	ui.DynamicOn(pane.Live(rev, func() bool { return r().AgentID() == team.CustomAgent }), func(custom bool) {
		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			if custom {
				formRow("Command", func() {
					command := pane.Field(rev, func() string { return r().Command }, func(v string) { r().Command = v })
					ui.TextInput(command).
						Placeholder(`aider --model "$LARIK_TASK_MODEL" --message "$LARIK_TASK_PROMPT"`).OnChange(save).
						Key(key("command")).Style(style.Grow(1), style.MinWidth(0), style.Font(termFont.Family), style.FontSize(12)).
						Label("Command")
				})
				return
			}
			formRow("Arguments", func() {
				args := pane.Field(rev, func() string { return r().Args }, func(v string) { r().Args = v })
				ui.TextInput(args).
					Placeholder("optional, as --permission-mode acceptEdits").OnChange(save).
					Key(key("args")).Style(style.Grow(1), style.MinWidth(0), style.Font(termFont.Family), style.FontSize(12)).
					Label("Extra arguments for the agent")
			})
			run := pane.Live(rev, func() string {
				run, _ := r().Launch()
				return strings.ReplaceAll(run, `"$LARIK_TASK_MODEL"`, r().Model)
			})
			formRow("Runs", func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(6, 10), style.Radius(7), style.Background(t.Border.Alpha(0.35))).Children(func() {
					ui.Text(run).Style(style.FontSize(11.5), style.Font(termFont.Family), style.TextColor(t.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Selectable()
				})
			})
		})
	})
}

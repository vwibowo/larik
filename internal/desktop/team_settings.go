package desktop

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
	c := ui.Current()
	t := c.Theme()
	cfg := editTeam()
	save := func() {
		a.savePreferences()
		if a.team != nil {
			a.team.Poke()
		}
	}
	settingsGroup("Workspace team", func() {
		number := func(key, title, desc string, value *int, def, lo, hi int) {
			settingsRow(title, desc, func() {
				v := float64(*value)
				if v == 0 {
					v = float64(def)
				}
				// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if ui.NumberInput(&v, float64(lo), float64(hi), 1).Key(key).Style(style.Width(120)).Label(title).Changed() {
					*value = int(v)
					save()
				}
			})
		}
		number("team-workers", "Workers", "How many tasks run at once. Tasks in the same repository always run one at a time.", &cfg.Workers, team.DefaultWorkers, 1, team.MaxWorkers)
		settingsDivider()
		number("team-attempts", "Attempts", "How many times a task that fails runs before it stays failed.", &cfg.Attempts, team.DefaultAttempts, 1, 10)
		settingsDivider()
		number("team-rounds", "Review rounds", "How many times review may send a task back before it waits for you.", &cfg.Rounds, team.DefaultRounds, 1, 10)
		settingsDivider()
		number("team-timeout", "Time limit (minutes)", "A task running longer is stopped and counts as failed.", &cfg.TimeoutMinutes, team.DefaultTimeout, 5, 24*60)
		settingsDivider()
		settingsRow("Paused", "Start no new tasks; those running go on.", func() {
			// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep cfg.Paused in a *ui.Signal and pass it
			// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Switch(&cfg.Paused).Key("team-paused").Label("Pause the team").Changed() {
				save()
			}
		})
	})
	a.teamRoles(t, cfg, save)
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
// adds one or brings the starting team back.
func (a *App) teamRoles(t *ui.Theme, cfg *team.Config, save func()) {
	c := ui.Current()
	var after func()
	ui.Column().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Align(style.End), style.Padding(0, 2)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
				// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Roles").Style(style.FontSize(12), style.FontWeight(style.Bold), style.TextColor(t.TextMuted))
				settingsHint("Each role is a CLI agent with the model you pick. Mention it in a task, as @engineer, to give it the task.")
			})
			// TODO(mygo 1.0): this handler changes cfg.Roles, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Reset").Key("team-reset").Tooltip("Go back to the planner, engineer and tech lead").OnClick(func() {
				cfg.Roles = team.DefaultConfig().Roles
				save()
			})
			ui.Button("Add role").Key("team-add").Disabled(len(cfg.Roles) >= team.MaxRoles).OnClick(func() {
				cfg.Roles = append(cfg.Roles, team.Role{Name: "New role", Handle: newHandle(cfg), Agent: "claude"})
				save()
			})
		})
		for i := range cfg.Roles {
			if fn := a.roleCard(t, cfg, i, save); fn != nil {
				after = fn
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if err := cfg.Validate(); err != nil {
			// TODO(mygo 1.0): .TextColor(t.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("The team is not in use until this is fixed: "+err.Error()).Style(style.FontSize(11.5), style.TextColor(t.Danger), style.Padding(0, 2))
		}
	})
	if after != nil {
		after()
		save()
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
	}
}

// roleCard edits the i-th role. It returns a move or a removal, to be done
// once the cards are built.
func (a *App) roleCard(t *ui.Theme, cfg *team.Config, i int, save func()) func() {
	r := &cfg.Roles[i]
	k := colorsOf()
	remove, up, down := false, false, false
	key := func(s string) any { return fmt.Sprintf("role-%s-%d", s, i) }
	settingsGroup("", func() {
		// Who: an icon for what it does, its name and its handle.
		ui.Row().Key(key("head")).Style(style.Width(style.Fill), style.Padding(12, 12, 12, 16), style.Gap(10), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(k.accent.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(30), style.Height(30), style.Radius(15), style.Align(style.Center), style.Justify(style.Center), style.Background(k.accent.Alpha(0.16)), style.NoShrink(true)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon(roleGlyph(*r))).Style(style.Width(15), style.Height(15), style.TextColor(k.accent))
			})
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.Name in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&r.Name).Placeholder("Name").Key(key("name")).Style(style.Width(170), style.FontWeight(600)).Label("Role name").Changed() {
				save()
			}
			ui.Row().Style(style.Gap(2), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("@").Style(style.FontSize(13), style.TextColor(t.TextMuted))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.Handle in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.TextInput(&r.Handle).Placeholder("handle").Key(key("handle")).Style(style.Width(130)).Label("Role handle, as tasks mention it").Changed() {
					r.Handle = strings.ToLower(strings.TrimPrefix(r.Handle, "@"))
					save()
				}
			})
			ui.Spacer()
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			up = toolButton(k, "arrow-up", "Move up", nil, i == 0)
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			down = toolButton(k, "arrow-down", "Move down", nil, i == len(cfg.Roles)-1)
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			remove = toolButton(k, "trash-2", "Remove the role", nil, len(cfg.Roles) == 1)
		})
		settingsDivider()
		ui.Column().Style(style.Width(style.Fill), style.Padding(12, 16, 14, 16), style.Gap(10)).Children(func() {
			a.roleAgent(t, r, key, save)
			formRow("Instructions", func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					h := a.rolePromptHeight(i)
					// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep r.Prompt in a *ui.Signal and pass it
					// TODO(mygo 1.0): .Height(h) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.TextArea(&r.Prompt).
						Placeholder("What this role does, as the agent is told it").Key(key("prompt")).Style(style.Width(style.Fill), style.Height(h)).
						Label("Role instructions").Changed() {
						save()
					}
					a.rolePromptGrip(key, i, h)
				})
			})
			formRow("Works", func() {
				ui.Row().Style(style.Grow(1), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep r.Branch in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Switch(&r.Branch).Key(key("branch")).Label("Changes code on a branch of its own per task").Changed() {
						save()
					}
					// TODO(mygo 1.0): .TextColor(t.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("On a branch per task").Style(style.FontSize(12), style.TextColor(t.Text), style.Margin(0, 14, 0, 0))
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep r.Reviews in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Switch(&r.Reviews).Key(key("reviews")).Label("Reviews finished work").Changed() {
						save()
					}
					// TODO(mygo 1.0): .TextColor(t.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Reviews finished work").Style(style.FontSize(12), style.TextColor(t.Text))
					ui.Spacer()
					// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("At most at once").Style(style.FontSize(12), style.TextColor(t.TextMuted))
					v := float64(r.Max)
					// TODO(mygo 1.0): ui.NumberInput takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
					// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.NumberInput(&v, 0, team.MaxWorkers, 1).Key(key("max")).Style(style.Width(110)).Label("At most at once, 0 for no limit of its own").Changed() {
						r.Max = int(v)
						save()
					}
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r.AgentID() == team.CustomAgent && !strings.Contains(r.Command, "LARIK_TASK_PROMPT") && strings.TrimSpace(r.Command) != "" {
				// TODO(mygo 1.0): .TextColor(t.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("The command doesn't pass $LARIK_TASK_PROMPT, so the agent won't be told its task.").Style(style.FontSize(11.5), style.TextColor(t.Danger))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if err := r.Validate(); err != nil {
				// TODO(mygo 1.0): .TextColor(t.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(err.Error()).Style(style.FontSize(11.5), style.TextColor(t.Danger))
			}
		})
	})
	list := cfg.Roles
	switch {
	case remove:
		return func() { cfg.Roles = append(list[:i:i], list[i+1:]...) }
	case up && i > 0:
		return func() { list[i-1], list[i] = list[i], list[i-1] }
	case down && i+1 < len(list):
		return func() { list[i], list[i+1] = list[i+1], list[i] }
	}
	return nil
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
func (a *App) rolePromptGrip(key func(string) any, i int, h float32) {
	c := ui.Current()
	grip := ui.Box().Key(key("grip")).Style(style.Width(style.Fill), style.Height(10), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorResizeNS)).
		Tooltip("Drag to resize; double-click to reset").Children(func() {
		// TODO(mygo 1.0): .Background(style.Palette.TextMuted.Alpha(0.35)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(32), style.Height(3), style.Radius(1.5), style.Background(style.Palette.TextMuted.Alpha(0.35)))
	})
	// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
	if grip.DoubleClicked() {
		delete(a.rolePromptHeights, i)
		// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
		c.Invalidate()
		return
	}
	// TODO(mygo 1.0): Dragged is gone: .OnPointer gets the moves of a press on the element (Kind ui.PointerMove, X and Y in its box) wherever the pointer goes; .Draggable(offset, ui.DraggableOptions{…}) moves it with a *ui.Signal[ui.Point]
	if _, dy, ok := grip.Dragged(); ok && dy != 0 {
		if a.rolePromptHeights == nil {
			a.rolePromptHeights = map[int]float32{}
		}
		a.rolePromptHeights[i] = min(max(h+dy, rolePromptMin), rolePromptMax)
		c.Invalidate()
	}
}

func formRow(label string, content func()) {
	ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
		ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.Width(formLabel), style.NoShrink(true), style.Padding(6, 0, 0, 0))
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center)).Children(content)
	})
}

// roleAgent picks the agent that plays a role and its model, or its own
// command, and shows the command line it makes.
func (a *App) roleAgent(t *ui.Theme, r *team.Role, key func(string) any, save func()) {
	agent := r.AgentID()
	var names []string
	for _, ag := range team.Agents {
		names = append(names, ag.Name)
	}
	current, _ := team.AgentFor(agent)
	choice := current.Name
	formRow("Agent", func() {
		// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Select(&choice, names).Key(key("agent")).Style(style.Width(170)).Label("Agent that plays the role").Changed() {
			for _, ag := range team.Agents {
				if ag.Name != choice || ag.ID == agent {
					continue
				}
				if ag.ID == team.CustomAgent && r.Command == "" {
					// Start the command from what the role ran.
					r.Command, _ = r.Launch()
				}
				if !slices.Contains(ag.Models, r.Model) {
					r.Model = ""
				}
				r.Agent, agent, current = ag.ID, ag.ID, ag
				save()
			}
		}
		// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Model").Style(style.FontSize(12), style.TextColor(t.TextMuted), style.NoShrink(true), style.Margin(0, 0, 0, 8))
		hint := current.ModelHint
		if agent == team.CustomAgent {
			hint = "optional, in $LARIK_TASK_MODEL"
		}
		// TODO(mygo 1.0): ui.Autocomplete takes a signal in 1.0, not a pointer: keep r.Model in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Autocomplete(&r.Model, current.Models).
			Placeholder(hint).Key(key("model")).Style(style.Grow(1), style.MinWidth(120)).
			Label("Model, empty for the agent's default").Changed() {
			r.Model = strings.TrimSpace(r.Model)
			save()
		}
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if agent == team.CustomAgent {
		formRow("Command", func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.Command in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if ui.TextInput(&r.Command).
				Placeholder(`aider --model "$LARIK_TASK_MODEL" --message "$LARIK_TASK_PROMPT"`).Key(key("command")).Style(style.Grow(1), style.MinWidth(0), style.Font(termFont.Family), style.FontSize(12)).
				Label("Command").Changed() {
				save()
			}
		})
		return
	}
	formRow("Arguments", func() {
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.Args in a *ui.Signal and pass it
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.TextInput(&r.Args).
			Placeholder("optional, as --permission-mode acceptEdits").Key(key("args")).Style(style.Grow(1), style.MinWidth(0), style.Font(termFont.Family), style.FontSize(12)).
			Label("Extra arguments for the agent").Changed() {
			save()
		}
	})
	run, _ := r.Launch()
	run = strings.ReplaceAll(run, `"$LARIK_TASK_MODEL"`, r.Model)
	formRow("Runs", func() {
		// TODO(mygo 1.0): .Background(t.Border.Alpha(0.35)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(6, 10), style.Radius(7), style.Background(t.Border.Alpha(0.35))).Children(func() {
			// TODO(mygo 1.0): .TextColor(t.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(run).Style(style.FontSize(11.5), style.Font(termFont.Family), style.TextColor(t.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0)).Selectable()
		})
	})
}

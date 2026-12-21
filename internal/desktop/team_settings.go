package desktop

import (
	"fmt"
	"slices"
	"strings"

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
func (a *App) teamSettings(c *ui.Context) {
	t := c.Theme()
	cfg := editTeam()
	save := func() {
		a.savePreferences()
		if a.team != nil {
			a.team.Poke()
		}
	}
	settingsGroup(c, "Workspace team", func() {
		number := func(key, title, desc string, value *int, def, lo, hi int) {
			settingsRow(c, title, desc, func() {
				v := float64(*value)
				if v == 0 {
					v = float64(def)
				}
				if ui.NumberInput(c.Key(key), &v, float64(lo), float64(hi), 1).Width(120).Label(title).Changed() {
					*value = int(v)
					save()
				}
			})
		}
		number("team-workers", "Workers", "How many tasks run at once. Tasks in the same repository always run one at a time.", &cfg.Workers, team.DefaultWorkers, 1, team.MaxWorkers)
		settingsDivider(c)
		number("team-attempts", "Attempts", "How many times a task that fails runs before it stays failed.", &cfg.Attempts, team.DefaultAttempts, 1, 10)
		settingsDivider(c)
		number("team-rounds", "Review rounds", "How many times review may send a task back before it waits for you.", &cfg.Rounds, team.DefaultRounds, 1, 10)
		settingsDivider(c)
		number("team-timeout", "Time limit (minutes)", "A task running longer is stopped and counts as failed.", &cfg.TimeoutMinutes, team.DefaultTimeout, 5, 24*60)
		settingsDivider(c)
		settingsRow(c, "Paused", "Start no new tasks; those running go on.", func() {
			if ui.Switch(c.Key("team-paused"), &cfg.Paused).Label("Pause the team").Changed() {
				save()
			}
		})
	})
	a.teamRoles(c, t, cfg, save)
	settingsGroup(c, "A project's own team", func() {
		settingsRow(c, "Project team", "Save a "+team.ProjectFile+" in a project to give tasks in it their own roles or bounds. "+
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
func (a *App) teamRoles(c *ui.Context, t *ui.Theme, cfg *team.Config, save func()) {
	var after func()
	ui.Column(c).FillWidth().Gap(9).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Padding(0, 2).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, "Roles").FontSize(12).Bold().TextColor(t.TextMuted)
				settingsHint(c, "Each role is a CLI agent with the model you pick. Mention it in a task, as @engineer, to give it the task.")
			})
			if ui.Button(c.Key("team-reset"), "Reset").Tooltip("Go back to the planner, engineer and tech lead").Clicked() {
				cfg.Roles = team.DefaultConfig().Roles
				save()
			}
			if ui.Button(c.Key("team-add"), "Add role").Disabled(len(cfg.Roles) >= team.MaxRoles).Clicked() {
				cfg.Roles = append(cfg.Roles, team.Role{Name: "New role", Handle: newHandle(cfg), Agent: "claude"})
				save()
			}
		})
		for i := range cfg.Roles {
			if fn := a.roleCard(c, t, cfg, i, save); fn != nil {
				after = fn
			}
		}
		if err := cfg.Validate(); err != nil {
			ui.Text(c, "The team is not in use until this is fixed: "+err.Error()).FontSize(11.5).TextColor(t.Danger).Padding(0, 2)
		}
	})
	if after != nil {
		after()
		save()
		c.Invalidate()
	}
}

// roleCard edits the i-th role. It returns a move or a removal, to be done
// once the cards are built.
func (a *App) roleCard(c *ui.Context, t *ui.Theme, cfg *team.Config, i int, save func()) func() {
	r := &cfg.Roles[i]
	k := colorsOf(c)
	remove, up, down := false, false, false
	key := func(s string) any { return fmt.Sprintf("role-%s-%d", s, i) }
	settingsGroup(c, "", func() {
		// Who: an icon for what it does, its name and its handle.
		ui.Row(c.Key(key("head"))).FillWidth().Padding(12, 12, 12, 16).Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(30, 30).Radius(15).Center().Background(k.accent.Alpha(0.16)).Shrink(0).Children(func() {
				ui.Icon(c, icon(roleGlyph(*r))).Size(15, 15).TextColor(k.accent)
			})
			if ui.TextInput(c.Key(key("name")), &r.Name).Width(170).FontWeight(600).Placeholder("Name").Label("Role name").Changed() {
				save()
			}
			ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "@").FontSize(13).TextColor(t.TextMuted)
				if ui.TextInput(c.Key(key("handle")), &r.Handle).Width(130).Placeholder("handle").Label("Role handle, as tasks mention it").Changed() {
					r.Handle = strings.ToLower(strings.TrimPrefix(r.Handle, "@"))
					save()
				}
			})
			ui.Spacer(c)
			up = toolButton(c.Key(key("up")), k, "arrow-up", "Move up", nil, i == 0)
			down = toolButton(c.Key(key("down")), k, "arrow-down", "Move down", nil, i == len(cfg.Roles)-1)
			remove = toolButton(c.Key(key("remove")), k, "trash-2", "Remove the role", nil, len(cfg.Roles) == 1)
		})
		settingsDivider(c)
		ui.Column(c).FillWidth().Padding(12, 16, 14, 16).Gap(10).Children(func() {
			a.roleAgent(c, t, r, key, save)
			formRow(c, "Instructions", func() {
				ui.Column(c).Grow(1).MinWidth(0).Children(func() {
					h := a.rolePromptHeight(i)
					if ui.TextArea(c.Key(key("prompt")), &r.Prompt).FillWidth().Height(h).
						Placeholder("What this role does, as the agent is told it").Label("Role instructions").Changed() {
						save()
					}
					a.rolePromptGrip(c, key, i, h)
				})
			})
			formRow(c, "Works", func() {
				ui.Row(c).Grow(1).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if ui.Switch(c.Key(key("branch")), &r.Branch).Label("Changes code on a branch of its own per task").Changed() {
						save()
					}
					ui.Text(c, "On a branch per task").FontSize(12).TextColor(t.Text).Margin(0, 14, 0, 0)
					if ui.Switch(c.Key(key("reviews")), &r.Reviews).Label("Reviews finished work").Changed() {
						save()
					}
					ui.Text(c, "Reviews finished work").FontSize(12).TextColor(t.Text)
					ui.Spacer(c)
					ui.Text(c, "At most at once").FontSize(12).TextColor(t.TextMuted)
					v := float64(r.Max)
					if ui.NumberInput(c.Key(key("max")), &v, 0, team.MaxWorkers, 1).Width(110).Label("At most at once, 0 for no limit of its own").Changed() {
						r.Max = int(v)
						save()
					}
				})
			})
			if r.AgentID() == team.CustomAgent && !strings.Contains(r.Command, "LARIK_TASK_PROMPT") && strings.TrimSpace(r.Command) != "" {
				ui.Text(c, "The command doesn't pass $LARIK_TASK_PROMPT, so the agent won't be told its task.").FontSize(11.5).TextColor(t.Danger)
			}
			if err := r.Validate(); err != nil {
				ui.Text(c, err.Error()).FontSize(11.5).TextColor(t.Danger)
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
func (a *App) rolePromptGrip(c *ui.Context, key func(string) any, i int, h float32) {
	t := c.Theme()
	grip := ui.Box(c.Key(key("grip"))).FillWidth().Height(10).Center().Cursor(ui.CursorResizeNS).
		Tooltip("Drag to resize; double-click to reset").Children(func() {
		ui.Box(c).Size(32, 3).Radius(1.5).Background(t.TextMuted.Alpha(0.35))
	})
	if grip.DoubleClicked() {
		delete(a.rolePromptHeights, i)
		c.Invalidate()
		return
	}
	if _, dy, ok := grip.Dragged(); ok && dy != 0 {
		if a.rolePromptHeights == nil {
			a.rolePromptHeights = map[int]float32{}
		}
		a.rolePromptHeights[i] = min(max(h+dy, rolePromptMin), rolePromptMax)
		c.Invalidate()
	}
}

func formRow(c *ui.Context, label string, content func()) {
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(c.Theme().TextMuted).Width(formLabel).Shrink(0).Padding(6, 0, 0, 0)
		ui.Row(c).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(content)
	})
}

// roleAgent picks the agent that plays a role and its model, or its own
// command, and shows the command line it makes.
func (a *App) roleAgent(c *ui.Context, t *ui.Theme, r *team.Role, key func(string) any, save func()) {
	agent := r.AgentID()
	var names []string
	for _, ag := range team.Agents {
		names = append(names, ag.Name)
	}
	current, _ := team.AgentFor(agent)
	choice := current.Name
	formRow(c, "Agent", func() {
		if ui.Select(c.Key(key("agent")), &choice, names).Width(170).Label("Agent that plays the role").Changed() {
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
		ui.Text(c, "Model").FontSize(12).TextColor(t.TextMuted).Shrink(0).Margin(0, 0, 0, 8)
		hint := current.ModelHint
		if agent == team.CustomAgent {
			hint = "optional, in $LARIK_TASK_MODEL"
		}
		if ui.Autocomplete(c.Key(key("model")), &r.Model, current.Models).Grow(1).MinWidth(120).
			Placeholder(hint).Label("Model, empty for the agent's default").Changed() {
			r.Model = strings.TrimSpace(r.Model)
			save()
		}
	})
	if agent == team.CustomAgent {
		formRow(c, "Command", func() {
			if ui.TextInput(c.Key(key("command")), &r.Command).Grow(1).MinWidth(0).Font(termFont.Family).FontSize(12).
				Placeholder(`aider --model "$LARIK_TASK_MODEL" --message "$LARIK_TASK_PROMPT"`).Label("Command").Changed() {
				save()
			}
		})
		return
	}
	formRow(c, "Arguments", func() {
		if ui.TextInput(c.Key(key("args")), &r.Args).Grow(1).MinWidth(0).Font(termFont.Family).FontSize(12).
			Placeholder("optional, as --permission-mode acceptEdits").Label("Extra arguments for the agent").Changed() {
			save()
		}
	})
	run, _ := r.Launch()
	run = strings.ReplaceAll(run, `"$LARIK_TASK_MODEL"`, r.Model)
	formRow(c, "Runs", func() {
		ui.Row(c).Grow(1).MinWidth(0).Padding(6, 10).Radius(7).Background(t.Border.Alpha(0.35)).Children(func() {
			ui.Text(c, run).FontSize(11.5).Font(termFont.Family).TextColor(t.TextMuted).SingleLine().Ellipsis("…").Selectable().MinWidth(0)
		})
	})
}

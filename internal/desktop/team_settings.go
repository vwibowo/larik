package desktop

import (
	"fmt"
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
	settingsGroup(c, "Roles", func() {
		settingsRow(c, "The team", "Each role is a CLI agent: Claude Code, Codex, Gemini, opencode, Larik or any other. Its command runs in the task's folder with the task in $LARIK_TASK_PROMPT. "+
			"Branch roles change code on a branch of their own per task; the reviewing role gets their finished work.", func() {
			ui.Row(c).Gap(6).Children(func() {
				if ui.Button(c.Key("team-add"), "Add role").Clicked() {
					cfg.Roles = append(cfg.Roles, team.Role{Name: "New role", Handle: newHandle(cfg), Command: `claude "$LARIK_TASK_PROMPT"`})
					save()
				}
				if ui.Button(c.Key("team-reset"), "Reset").Tooltip("Go back to the planner, engineer and tech lead").Clicked() {
					cfg.Roles = team.DefaultConfig().Roles
					save()
				}
			})
		})
		var after func()
		for i := range cfg.Roles {
			settingsDivider(c)
			if fn := a.roleRow(c, t, cfg, i, save); fn != nil {
				after = fn
			}
		}
		if after != nil {
			after()
			save()
			c.Invalidate()
		}
		if err := cfg.Validate(); err != nil {
			settingsDivider(c)
			ui.Text(c, "Not in use until fixed: "+err.Error()).FontSize(11.5).TextColor(t.Danger).Padding(10, 16)
		}
	})
	settingsGroup(c, "A project's own team", func() {
		settingsRow(c, "Project team", "Save a "+team.ProjectFile+" in a project to give tasks in it their own roles or bounds. "+
			`For example: {"workers": 2, "roles": [{"name": "Engineer", "handle": "engineer", "command": "codex \"$LARIK_TASK_PROMPT\"", "branch": true}]}`, func() {})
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

// roleRow edits the i-th role. It returns a move or a removal, to be done
// once the list is drawn.
func (a *App) roleRow(c *ui.Context, t *ui.Theme, cfg *team.Config, i int, save func()) func() {
	r := &cfg.Roles[i]
	remove, up, down := false, false, false
	key := func(s string) any { return fmt.Sprintf("role-%s-%d", s, i) }
	ui.Column(c.Key(key("row"))).FillWidth().Padding(12, 16).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if ui.TextInput(c.Key(key("name")), &r.Name).Width(130).Placeholder("Name").Label("Role name").Changed() {
				save()
			}
			if ui.TextInput(c.Key(key("handle")), &r.Handle).Width(110).Placeholder("handle").Label("Role handle").Changed() {
				r.Handle = strings.ToLower(strings.TrimPrefix(r.Handle, "@"))
				save()
			}
			if ui.TextInput(c.Key(key("command")), &r.Command).Grow(1).MinWidth(140).Placeholder(`claude "$LARIK_TASK_PROMPT"`).Label("Command").Changed() {
				save()
			}
			up = ui.Button(c.Key(key("up")), "↑").Disabled(i == 0).Label("Move up").Clicked()
			down = ui.Button(c.Key(key("down")), "↓").Disabled(i == len(cfg.Roles)-1).Label("Move down").Clicked()
			remove = ui.Button(c.Key(key("remove")), "Remove").Label("Remove role").Disabled(len(cfg.Roles) == 1).Clicked()
		})
		if ui.TextArea(c.Key(key("prompt")), &r.Prompt).FillWidth().Height(54).Placeholder("What this role does, as the agent is told it").Label("Role prompt").Changed() {
			save()
		}
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Children(func() {
			if ui.Switch(c.Key(key("branch")), &r.Branch).Label("Changes code on a branch per task").Changed() {
				save()
			}
			ui.Text(c, "Branch").FontSize(11.5).TextColor(t.TextMuted)
			if ui.Switch(c.Key(key("reviews")), &r.Reviews).Label("Reviews finished work").Changed() {
				save()
			}
			ui.Text(c, "Reviews").FontSize(11.5).TextColor(t.TextMuted)
			ui.Spacer(c)
			ui.Text(c, "At most at once").FontSize(11.5).TextColor(t.TextMuted)
			v := float64(r.Max)
			if ui.NumberInput(c.Key(key("max")), &v, 0, team.MaxWorkers, 1).Width(110).Label("At most at once, 0 for no limit of its own").Changed() {
				r.Max = int(v)
				save()
			}
		})
		if !strings.Contains(r.Command, "LARIK_TASK_PROMPT") && strings.TrimSpace(r.Command) != "" {
			ui.Text(c, "The command doesn't pass $LARIK_TASK_PROMPT, so the agent won't be told its task.").FontSize(11.5).TextColor(t.Danger)
		}
		if err := r.Validate(); err != nil {
			ui.Text(c, err.Error()).FontSize(11.5).TextColor(t.Danger)
		}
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

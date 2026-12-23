package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	tasksplugin "larik/internal/desktop/plugins/tasks"
	"larik/internal/desktop/team"
)

func (p *Pane) tasksState() *tasksplugin.State {
	if p == nil {
		return nil
	}
	s, _ := p.instance.(*tasksplugin.State)
	return s
}

// startTasks makes an empty pane the Task Board of a workspace: the one
// it showed before, or for a new pane, or one saved before workspaces,
// the workspace of its folder, made if there is none. A workspace deleted
// meanwhile stays named, and the board says it is gone.
func (a *App) startTasks(p *Pane, saved *tasksplugin.Saved) {
	if p == nil || p.closed || !p.empty {
		return
	}
	dir := p.startDir
	if saved != nil && saved.Dir != "" {
		if st, err := os.Stat(saved.Dir); err == nil && st.IsDir() {
			dir = saved.Dir
		}
	}
	if dir == "" {
		dir = homeDir()
	}
	var w team.Workspace
	if saved != nil && saved.Workspace != 0 {
		w.ID = saved.Workspace
		if found, ok := a.workspace(w.ID); ok {
			w = found
		}
	} else if found, ok := a.workspaceFor(dir); ok {
		w = found
	} else if a.team != nil {
		w, _ = a.team.Board().AddWorkspace("", dir)
	}
	a.startTasksIn(p, w, dir)
}

// startTasksIn makes an empty pane the Task Board of workspace w, adding
// tasks in dir.
func (a *App) startTasksIn(p *Pane, w team.Workspace, dir string) {
	if p == nil || p.closed || !p.empty {
		return
	}
	s := &tasksplugin.State{Workspace: w.ID, Name: w.Name, Dir: dir, Focus: true}
	p.empty, p.instance, p.startDir, p.info.Dir = false, s, dir, dir
	if p.Tab != nil && p.Tab.Name == "" && w.Name != "" {
		p.Tab.Name = w.Name
	}
	a.changed()
}

// parseDraft reads the line that adds a task: an optional @role, then
// what to do. Its first line, cut short, is the title.
func parseDraft(draft string, cfg team.Config) (role, title, instructions string, err error) {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return "", "", "", fmt.Errorf("say what to do")
	}
	handle, start, end, err := findMention(draft, cfg)
	if err != nil {
		return "", "", "", err
	}
	if handle != "" {
		// The mention says who; the rest says what.
		role = handle
		draft = withoutMention(draft, start, end)
		if draft == "" {
			return "", "", "", fmt.Errorf("say what @%s should do", role)
		}
	} else {
		// With no one named, the planner takes it, else the first role.
		role = defaultRole(cfg)
	}
	title, _, _ = strings.Cut(draft, "\n")
	title = strings.TrimSpace(title)
	if len(title) > 80 {
		cut := strings.LastIndex(title[:80], " ")
		if cut < 40 {
			cut = 80
		}
		title = strings.TrimSpace(title[:cut]) + "…"
	}
	return role, title, draft, nil
}

func roleList(cfg team.Config) string {
	var names []string
	for _, r := range cfg.Roles {
		names = append(names, "@"+r.Handle)
	}
	return strings.Join(names, ", ")
}

// stateLabel is how the board names a state.
func stateLabel(s team.State) string {
	switch s {
	case team.NeedsYou:
		return "Needs you"
	case team.Running:
		return "Running"
	case team.Starting:
		return "Starting"
	case team.Open:
		return "Queued"
	case team.Review:
		return "In review"
	case team.Failed:
		return "Failed"
	case team.Done:
		return "Done"
	case team.Canceled:
		return "Canceled"
	}
	return string(s)
}

func (a *App) stateColor(k *colors, s team.State) ui.Color {
	switch s {
	case team.NeedsYou, team.Failed:
		return k.attention
	case team.Running, team.Starting:
		return k.busy
	case team.Review:
		return k.accent
	case team.Done:
		return ui.Hex("#34c759")
	}
	return k.textFaint
}

// The Task Board: a header with the team's state and its controls, a card
// to add a task, and a card for each state the board has tasks in.

const tasksPad = 14

func (a *App) tasksView(c *ui.Context, k *colors, t *Tab, p *Pane) {
	s := p.tasksState()
	if s == nil {
		return
	}
	if a.team == nil {
		ui.Column(c.Key("tasks-unavailable")).Fill().Center().Padding(24).Gap(10).Children(func() {
			ui.Text(c, "Task Board unavailable").FontSize(14).FontWeight(700).TextColor(k.text)
			ui.Text(c, a.teamUnavailable()).FontSize(12).TextColor(k.attention)
		})
		return
	}
	w, ok := a.workspace(s.Workspace)
	if !ok {
		a.workspaceGone(c, k, p)
		return
	}
	s.Name = w.Name
	cfg := teamFor(s.Dir)
	tasks := a.workspaceTasks(w.ID)
	ui.Column(c.Key(fmt.Sprintf("tasks-%d", p.ID))).Fill().MinWidth(0).MinHeight(0).Children(func() {
		a.tasksHeader(c, k, w, cfg, tasks)
		a.tasksComposer(c, k, t, s, cfg)
		if prefs.TaskBoardKanban && len(tasks) > 0 {
			a.tasksKanban(c, k, p, s, cfg, tasks)
			return
		}
		ui.Scroll(c.Key("tasks-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(2, tasksPad, tasksPad, tasksPad).Gap(10).Children(func() {
				if len(tasks) == 0 {
					a.tasksEmpty(c, k, cfg)
					return
				}
				for _, state := range team.States {
					var group []team.Task
					for _, task := range tasks {
						if task.State == state {
							group = append(group, task)
						}
					}
					if len(group) > 0 {
						a.taskSection(c.Key(string(state)), k, p, s, cfg, state, group)
					}
				}
			})
		})
	})
}

// toolButton is a borderless icon button with a tooltip; color tints its
// icon, or leaves it muted.
func toolButton(c *ui.Context, k *colors, glyph, tip string, color *ui.Color, disabled bool) bool {
	b := ui.Box(c).Size(26, 26).Center().Radius(7).Role(ui.RoleButton).Label(tip).Tooltip(tip).Shrink(0)
	if disabled {
		b.Opacity(0.35).Disabled(true)
	} else {
		b.Cursor(ui.CursorPointer)
		if b.Pressed() {
			b.Background(k.pressed)
		} else if b.Hovered() {
			b.Background(k.hover)
		}
	}
	col := k.iconMuted
	if color != nil {
		col = *color
	} else if b.Hovered() && !disabled {
		col = k.text
	}
	b.Children(func() { ui.Icon(c, icon(glyph)).Size(15, 15).TextColor(col) })
	return !disabled && b.Clicked()
}

// pill is a small rounded label in a tint of color.
func pill(c *ui.Context, text string, color ui.Color) {
	ui.Row(c).Padding(1, 7).Radius(9).Background(color.Alpha(0.16)).Shrink(0).Children(func() {
		ui.Text(c, text).FontSize(10.5).FontWeight(600).TextColor(color).SingleLine()
	})
}

// workspaceGone is the board of a workspace the user deleted, as a tab
// brought back by Undo Close shows it.
func (a *App) workspaceGone(c *ui.Context, k *colors, p *Pane) {
	ui.Column(c.Key(fmt.Sprintf("tasks-gone-%d", p.ID))).Fill().Center().Gap(10).Padding(24).Children(func() {
		ui.Icon(c, icon("users")).Size(22, 22).TextColor(k.iconMuted)
		ui.Text(c, "This Workspace was deleted").FontSize(14).FontWeight(700).TextColor(k.text)
		ui.Text(c, "Its tasks are gone. Make a new one from Workspaces in the sidebar.").FontSize(12).TextColor(k.textMuted)
		if ui.Button(c.Key("close"), "Close").Clicked() {
			a.later(c, func() { a.closePane(p, closeExit) })
		}
	})
}

func (a *App) tasksHeader(c *ui.Context, k *colors, w team.Workspace, cfg team.Config, tasks []team.Task) {
	global := a.team.Config()
	counts := map[team.State]int{}
	for _, task := range tasks {
		counts[task.State]++
	}
	ui.Row(c).FillWidth().Padding(12, tasksPad, 10, tasksPad).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(5).Children(func() {
			ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, w.Name).FontSize(14).FontWeight(700).TextColor(k.text).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1).
					Tooltip(w.Name + " — the AI team's Workspace for " + shortDir(w.Dir))
				if global.Paused {
					pill(c, "Paused", k.attention)
				}
			})
			ui.Row(c).Gap(5).AlignItems(ui.Center).MinWidth(0).ClipX().Children(func() {
				shown := false
				for _, st := range []team.State{team.NeedsYou, team.Running, team.Open, team.Review, team.Failed, team.Done} {
					if n := counts[st]; n > 0 {
						pill(c, fmt.Sprintf("%d %s", n, strings.ToLower(stateLabel(st))), a.stateColor(k, st))
						shown = true
					}
				}
				detail := fmt.Sprintf("%d workers total · %s", global.Workers, roleList(cfg))
				if shown {
					detail = "· " + detail
				}
				ui.Text(c, detail).FontSize(11).TextColor(k.textFaint).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
			})
		})
		glyph, tip := "pause", "Pause: start no new tasks; running ones finish"
		if global.Paused {
			glyph, tip = "play", "Resume: start queued tasks again"
		}
		a.boardLayoutSwitch(c, k)
		if toolButton(c.Key("tasks-pause"), k, glyph, tip, nil, false) {
			cfg := editTeam()
			cfg.Paused = !cfg.Paused
			a.savePreferences()
			a.team.Poke()
		}
		if toolButton(c.Key("tasks-clear"), k, "list-checks", "Clear done and canceled tasks", nil, counts[team.Done]+counts[team.Canceled] == 0) {
			var ids []int
			for _, t := range tasks {
				if t.State == team.Done || t.State == team.Canceled {
					ids = append(ids, t.ID)
				}
			}
			a.team.Remove(ids...)
		}
		if toolButton(c.Key("tasks-team"), k, "settings-2", "Edit the team's roles", nil, false) {
			a.openSettingsTo("Task Board")
		}
	})
}

func (a *App) tasksComposer(c *ui.Context, k *colors, t *Tab, s *tasksplugin.State, cfg team.Config) {
	ui.Column(c).FillWidth().Padding(0, tasksPad, 12, tasksPad).Gap(5).Children(func() {
		card := ui.Row(c).FillWidth().Padding(5, 5, 5, 12).Gap(8).AlignItems(ui.Center).Radius(10).
			Background(k.hover).Border(1, k.cardBorder)
		card.Children(func() {
			in := ui.TextInputBase(c.Key("tasks-draft"), &s.Draft).Grow(1).MinWidth(0).FontSize(13).
				Placeholder("Give the team a task: @engineer upgrade the deps · @planner upgrade every repo here").Label("New task")
			if s.Focus && a.tab() == t {
				in.Focus()
				s.Focus = false
			}
			if in.Changed() {
				s.Err, s.MentionHidden, s.MentionSel = "", false, 0
			}
			mention, chose := a.mentionInput(in, s, cfg)
			s.Mention = mention.matches != nil
			dir := ui.ButtonBase(c.Key("tasks-dir")).Padding(3, 7).Radius(7).Gap(5).AlignItems(ui.Center).Role(ui.RoleButton).
				Label("Folder new tasks work in: " + s.Dir).Tooltip("New tasks work in " + s.Dir + "; click to change").Cursor(ui.CursorPointer).Shrink(1).MinWidth(0).MaxWidth(200)
			if dir.Hovered() {
				dir.Background(k.hover)
			}
			dir.Children(func() {
				ui.Icon(c, icon("folder-open")).Size(13, 13).TextColor(k.iconMuted).Shrink(0)
				ui.Text(c, filepath.Base(s.Dir)).FontSize(11.5).TextColor(k.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
			})
			if dir.Clicked() {
				a.chooseFolder("Choose the folder new tasks work in", s.Dir, func(d string) {
					if st, err := os.Stat(d); err == nil && st.IsDir() {
						s.Dir = d
						a.changed()
					}
				})
			}
			accent := k.accent
			send := toolButton(c.Key("tasks-add"), k, "arrow-up", "Add the task (Enter)", &accent, strings.TrimSpace(s.Draft) == "")
			if (in.Submitted() && !chose && !s.Mention) || send {
				a.addDraftTask(s, cfg)
			}
			a.composerInput = in
			a.composerMention = mention
		})
		if a.composerMention.matches != nil {
			a.mentionList(c, k, a.composerInput, s, a.composerMention)
		}
		a.assignChips(c, k, a.composerInput, s, cfg)
		if s.Err != "" {
			ui.Text(c, s.Err).FontSize(11).TextColor(k.attention).Padding(0, 4)
		}
	})
}

func (a *App) tasksEmpty(c *ui.Context, k *colors, cfg team.Config) {
	ui.Column(c).FillWidth().Padding(18, 18).Gap(12).Radius(10).Background(k.hover).Children(func() {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon("users")).Size(16, 16).TextColor(k.accent)
			ui.Text(c, "Give your AI team work").FontSize(14).FontWeight(700).TextColor(k.text)
		})
		steps := []string{
			"Start a task with a role to choose who takes it: " + roleList(cfg) + ". Without one, the planner takes it.",
			"Ask the planner for a big job, such as “@planner upgrade the outdated dependencies of every repo here”. It adds a task per repo.",
			fmt.Sprintf("Up to %d tasks run at once, one at a time per repository, each on its own branch. Finished work goes to review; nothing is pushed.", a.team.Config().Workers),
			"Tasks keep running while the window is closed, as long as Larik Desktop runs in the menu bar.",
		}
		for i, l := range steps {
			ui.Row(c).FillWidth().Gap(9).Children(func() {
				ui.Text(c, fmt.Sprint(i+1)).FontSize(11).FontWeight(700).TextColor(k.accent).Width(12).Shrink(0)
				ui.Text(c, l).FontSize(12).TextColor(k.textMuted).Grow(1).MinWidth(0)
			})
		}
	})
}

// taskSection is the card of the tasks in one state, under a header that
// folds it. Done and canceled ones start folded.
func (a *App) taskSection(c *ui.Context, k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, state team.State, group []team.Task) {
	if s.Folded == nil {
		s.Folded = map[string]bool{string(team.Done): true, string(team.Canceled): true}
	}
	folded := s.Folded[string(state)]
	ui.Column(c).FillWidth().Radius(10).Background(k.hover).Border(1, k.cardBorder).Clip().Children(func() {
		head := ui.ButtonBase(c.Key("head")).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).Justify(ui.Start).Role(ui.RoleButton).
			Label(stateLabel(state) + " section").Cursor(ui.CursorPointer)
		head.Children(func() {
			chevron := "chevron-down"
			if folded {
				chevron = "chevron-right"
			}
			ui.Icon(c, icon(chevron)).Size(13, 13).TextColor(k.iconMuted).Shrink(0)
			ui.Box(c).Size(7, 7).Radius(4).Background(a.stateColor(k, state)).Shrink(0)
			ui.Text(c, stateLabel(state)).FontSize(12).FontWeight(650).TextColor(k.text)
			ui.Text(c, fmt.Sprint(len(group))).FontSize(11.5).TextColor(k.textFaint)
		})
		if head.Clicked() {
			s.Folded[string(state)] = !folded
		}
		if folded {
			return
		}
		for _, task := range group {
			ui.Box(c).FillWidth().Height(1).Background(k.cardBorder)
			a.taskRow(c.Key(task.ID), k, p, s, cfg, task)
		}
	})
}

// taskRow is a task: what, who, where, its note, and icons for what can be
// done with it; its details open below when its title is clicked.
func (a *App) taskRow(c *ui.Context, k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, task team.Task) {
	open := s.Open == task.ID
	ui.Column(c).FillWidth().Padding(9, 10, 9, 12).Gap(6).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Start).Children(func() {
			head := ui.ButtonBase(c.Key("title")).Grow(1).MinWidth(0).Justify(ui.Start).Role(ui.RoleButton).Cursor(ui.CursorPointer).
				Label(fmt.Sprintf("Task %d: %s. Show details", task.ID, task.Title))
			head.Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).Gap(7).AlignItems(ui.Center).MinWidth(0).Children(func() {
						ui.Text(c, fmt.Sprintf("#%d", task.ID)).FontSize(11.5).TextColor(k.textFaint).Shrink(0)
						ui.Text(c, task.Title).FontSize(12.5).FontWeight(600).TextColor(k.text).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						pill(c, "@"+task.Role, k.accent)
					})
					a.taskMeta(c, k, task)
				})
			})
			if head.Clicked() {
				if open {
					s.Open = 0
				} else {
					s.Open = task.ID
				}
			}
			a.taskActions(c, k, p, task)
		})
		a.taskQueueReason(c, k, task)
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
			ui.Text(c, note).FontSize(11.5).TextColor(color).MaxLines(2).Ellipsis("…")
		}
		if open {
			a.taskDetails(c, k, s, cfg, task)
		}
	})
}

// taskQueueReason is derived by the dispatcher, never by running git on the UI
// thread. Preserve the task's own note beneath it (e.g. a previous failed run).
func (a *App) taskQueueReason(c *ui.Context, k *colors, task team.Task) {
	if task.State != team.Open || task.Queue == nil {
		return
	}
	ui.Text(c, task.Queue.Message).FontSize(11.5).TextColor(k.textMuted).
		MaxLines(3).Ellipsis("…").Tooltip(task.Queue.Message)
}

// taskNote is the line under a task, unless it only repeats its state.
func taskNote(t team.Task) string {
	switch t.Note {
	case "the agent exited", "the agent finished its turn":
		return ""
	}
	return t.Note
}

// taskMeta is the line under a task's title: where, on what branch, what
// it reviews, how it went.
func (a *App) taskMeta(c *ui.Context, k *colors, t team.Task) {
	ui.Row(c).Gap(10).AlignItems(ui.Center).MinWidth(0).ClipX().Children(func() {
		item := func(glyph, text string) {
			ui.Row(c).Gap(4).AlignItems(ui.Center).MinWidth(0).Shrink(1).Children(func() {
				ui.Icon(c, icon(glyph)).Size(11, 11).TextColor(k.textFaint).Shrink(0)
				ui.Text(c, text).FontSize(11).TextColor(k.textFaint).SingleLine().Ellipsis("…").MinWidth(0)
			})
		}
		item("folder-open", filepath.Base(t.Dir))
		if t.Branch != "" {
			item("git-branch", t.Branch)
		}
		var extra []string
		if t.ReviewOf != 0 {
			extra = append(extra, fmt.Sprintf("reviews #%d", t.ReviewOf))
		}
		if t.Rounds > 0 {
			extra = append(extra, fmt.Sprintf("round %d", t.Rounds+1))
		}
		if t.Attempts > 0 {
			extra = append(extra, fmt.Sprintf("%d failed", t.Attempts))
		}
		if t.State == team.Running && !t.Started.IsZero() {
			extra = append(extra, runningFor(time.Since(t.Started)))
		}
		if len(extra) > 0 {
			ui.Text(c, strings.Join(extra, " · ")).FontSize(11).TextColor(k.textFaint).SingleLine().Shrink(0)
		}
	})
}

// runningFor says how long a task has run, as "for 1h 5m".
func runningFor(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just started"
	case d < time.Hour:
		return fmt.Sprintf("for %dm", int(d.Minutes()))
	}
	return fmt.Sprintf("for %dh %dm", int(d.Hours()), int(d.Minutes())%60)
}

func (a *App) taskActions(c *ui.Context, k *colors, p *Pane, task team.Task) {
	green, red := ui.Hex("#34c759"), ui.Hex("#ff453a")
	ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
		do := func(action, glyph, tip string, color *ui.Color) {
			if toolButton(c.Key(action), k, glyph, tip, color, false) {
				if _, err := a.team.Do(task.ID, action, ""); err != nil {
					a.err = err.Error()
				}
			}
		}
		switch task.State {
		case team.Open:
			if s := p.tasksState(); s != nil && toolButton(c.Key("edit"), k, "pencil", "Edit: change its title, instructions, role or folder", nil, false) {
				startTaskEdit(s, task)
				if neverStarted(task) {
					a.loadTaskEditRoles(s)
				}
			}
		case team.Review:
			do("approve", "check", "Approve: the work is ready; its branch stays for you to merge", &green)
		case team.NeedsYou, team.Failed, team.Canceled:
			do("retry", "rotate-ccw", "Retry: run it again", nil)
		}
		if a.team.Live(task) && !a.isRemote() {
			if toolButton(c.Key("show"), k, "square-terminal", "Show its agent's terminal beside the board", nil, false) {
				sid, dir := task.SID, task.Dir
				a.later(c, func() { a.openTaskSession(p, sid, dir) })
			}
		}
		if !task.State.Finished() && task.State != team.Review {
			do("cancel", "x", "Cancel: stop it and end its agent", &red)
		}
		if task.State.Finished() || task.State == team.Review {
			if toolButton(c.Key("remove"), k, "trash-2", "Remove it from the board; its branch stays", nil, false) {
				a.team.Remove(task.ID)
			}
		}
	})
}

// taskDetails shows what a task was asked, what it did and what happened
// to it, and lets the user send work in review back.
func (a *App) taskDetails(c *ui.Context, k *colors, s *tasksplugin.State, cfg team.Config, task team.Task) {
	ui.Column(c).FillWidth().Padding(10, 12).Gap(8).Radius(8).Background(k.hover).Children(func() {
		field := func(label, value string, faint bool) {
			if strings.TrimSpace(value) == "" {
				return
			}
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
				ui.Text(c, label).FontSize(11).FontWeight(600).TextColor(k.textFaint).Width(64).Shrink(0)
				color, size := k.textMuted, float32(11.5)
				if faint {
					color, size = k.textFaint, 11
				}
				ui.Text(c, value).FontSize(size).TextColor(color).Selectable().Grow(1).MinWidth(0)
			})
		}
		if task.State == team.Open && task.Queue != nil {
			field("Queued", task.Queue.Message, false)
		}
		if s.EditID == task.ID {
			a.taskEditor(c, k, s, task)
		} else {
			field("Asked", task.Instructions, false)
			field("Folder", task.Dir, false)
		}
		if task.Branch != "" {
			field("Branch", task.Branch+"  ← "+task.Base, false)
		}
		field("Commits", task.Summary, false)
		field("History", strings.Join(task.Log, "\n"), true)
		if task.State == team.Review {
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Padding(4, 0, 0, 0).Children(func() {
				in := ui.TextInput(c.Key("notes"), &s.Notes).Grow(1).MinWidth(0).
					Placeholder("What should change? Sends it back to @" + task.Role).Label("Review notes")
				back := toolButton(c.Key("reopen"), k, "undo-2", "Send it back with these notes", nil, strings.TrimSpace(s.Notes) == "")
				if (in.Submitted() || back) && strings.TrimSpace(s.Notes) != "" {
					if _, err := a.team.Do(task.ID, "reopen", s.Notes); err != nil {
						s.Err = err.Error()
					} else {
						s.Notes = ""
					}
				}
			})
		}
	})
}

// startTaskEdit opens the editor of a queued task, with its current values.
func startTaskEdit(s *tasksplugin.State, task team.Task) {
	s.EditID, s.EditTitle, s.EditText, s.EditRole, s.EditDir, s.EditErr = task.ID, task.Title, task.Instructions, task.Role, task.Dir, ""
	s.Open = task.ID
	s.EditRoles, s.EditRolesErr, s.EditRolesLoading = nil, "", false
	s.EditRolesGeneration++
}

func clearTaskEdit(s *tasksplugin.State) {
	s.EditID, s.EditTitle, s.EditText, s.EditRole, s.EditDir, s.EditErr = 0, "", "", "", "", ""
	s.EditRoles, s.EditRolesErr, s.EditRolesLoading = nil, "", false
	s.EditRolesGeneration++
}

// neverStarted tells a task whose role and folder may still change: it has
// no run, branch or repository behind it, and reviews nothing. The board
// checks the same when it saves.
func neverStarted(t team.Task) bool {
	return t.Started.IsZero() && t.SID == "" && t.Claimed == "" && t.Repo == "" && t.Branch == "" && t.Base == "" &&
		t.Prev == "" && t.Attempts == 0 && t.Rounds == 0 && t.ReviewOf == 0
}

// taskEditor edits a queued task in place of what it was asked: its
// title, instructions and, until it first starts, its role and folder.
func (a *App) taskEditor(c *ui.Context, k *colors, s *tasksplugin.State, task team.Task) {
	label := func(text string) {
		ui.Text(c, text).FontSize(11).FontWeight(600).TextColor(k.textFaint).Width(64).Shrink(0)
	}
	row := func(name string, body func()) {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			label(name)
			body()
		})
	}
	ui.Column(c.Key("task-editor")).FillWidth().Gap(8).Children(func() {
		if task.State != team.Open {
			ui.Text(c, fmt.Sprintf("No longer queued: it is %s now, so it can't be edited.", strings.ToLower(stateLabel(task.State)))).
				FontSize(11.5).TextColor(k.attention)
		}
		row("Title", func() {
			ui.TextInput(c.Key("edit-title"), &s.EditTitle).Grow(1).MinWidth(0).Label("Task title").Placeholder("What to do, in a line")
		})
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
			label("Asked")
			ui.TextArea(c.Key("edit-text"), &s.EditText).Grow(1).MinWidth(0).Height(120).Label("Task instructions").
				Placeholder("What the agent is told to do")
		})
		if neverStarted(task) {
			row("Role", func() {
				ui.Row(c).Grow(1).MinWidth(0).Gap(5).Wrap().Children(func() {
					if s.EditRolesLoading {
						ui.Text(c, "Loading roles…").FontSize(11.5).TextColor(k.textMuted)
					}
					for _, h := range s.EditRoles {
						on := s.EditRole == h
						b := ui.Box(c.Key("edit-role-"+h)).Padding(2, 8).Radius(9).Role(ui.RoleButton).Label("Role @" + h).
							Selected(on).Cursor(ui.CursorPointer)
						col := k.textMuted
						switch {
						case on:
							b.Background(k.accent.Alpha(0.18))
							col = k.accent
						case b.Hovered():
							b.Background(k.hover)
						}
						b.Children(func() { ui.Text(c, "@"+h).FontSize(11.5).FontWeight(600).TextColor(col).SingleLine() })
						if b.Clicked() {
							s.EditRole, s.EditErr = h, ""
						}
					}
				})
			})
			row("Folder", func() {
				in := ui.TextInput(c.Key("edit-dir"), &s.EditDir).Grow(1).MinWidth(0).Label("Task folder").
					Placeholder("A folder; a relative one is inside " + shortDir(s.Dir))
				if in.Changed() {
					s.EditErr = ""
					a.loadTaskEditRoles(s)
				}
			})
			if s.EditRolesErr != "" {
				ui.Text(c, s.EditRolesErr).FontSize(11.5).TextColor(k.attention)
			} else if !s.EditRolesLoading && !slices.Contains(s.EditRoles, s.EditRole) {
				ui.Text(c, "Choose a role from this folder's team; @"+s.EditRole+" is not available here.").FontSize(11.5).TextColor(k.attention)
			}
		} else {
			row("Role", func() { ui.Text(c, "@"+task.Role).FontSize(11.5).TextColor(k.textMuted) })
			row("Folder", func() { ui.Text(c, task.Dir).FontSize(11.5).TextColor(k.textMuted).Selectable().Grow(1).MinWidth(0) })
			ui.Text(c, "Role and folder are locked: the task already has a branch or a run.").FontSize(11).TextColor(k.textFaint)
		}
		if s.EditErr != "" {
			ui.Text(c, s.EditErr).FontSize(11.5).TextColor(k.attention)
		}
		ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("edit-cancel"), "Cancel").Label("Cancel editing").Clicked() {
				clearTaskEdit(s)
			}
			if ui.Button(c.Key("edit-save"), "Save").Label("Save the task").Clicked() {
				a.saveTaskEdit(s, task)
			}
		})
	})
}

// taskEditFolder is shared by background role discovery and Save, so relative
// folders and symlinks select the same project configuration in both paths.
func taskEditFolder(base, draft string) (string, error) {
	dir := strings.TrimSpace(draft)
	if dir == "" {
		return "", fmt.Errorf("a task needs a folder")
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(base, dir)
	}
	return existingDirectory(dir)
}

// loadTaskEditRoles runs only on editor/folder changes. The render loop reads
// cached handles; all directory and project-file I/O happens in the worker.
func (a *App) loadTaskEditRoles(s *tasksplugin.State) {
	s.EditRolesGeneration++
	generation, id, draft, base := s.EditRolesGeneration, s.EditID, s.EditDir, s.Dir
	s.EditRoles, s.EditRolesErr, s.EditRolesLoading = nil, "", true
	go func() {
		dir, err := taskEditFolder(base, draft)
		var roles []string
		if err == nil {
			for _, role := range teamFor(dir).Roles {
				roles = append(roles, role.Handle)
			}
		}
		a.onMain(func() {
			if s.EditID != id || s.EditRolesGeneration != generation {
				return
			}
			s.EditRoles, s.EditRolesLoading = roles, false
			if err != nil {
				s.EditRolesErr = err.Error()
			}
		})
	}()
}

// saveTaskEdit revalidates a changed folder on Save; the board checks the
// current team again rather than trusting the editor's cached role choices.
func (a *App) saveTaskEdit(s *tasksplugin.State, task team.Task) {
	role, dir := task.Role, task.Dir
	if neverStarted(task) {
		role = s.EditRole
		if d := strings.TrimSpace(s.EditDir); d != task.Dir {
			resolved, err := taskEditFolder(s.Dir, d)
			if err != nil {
				s.EditErr = err.Error()
				return
			}
			dir = resolved
		}
	}
	if _, err := a.team.Edit(s.EditID, team.TaskEdit{Title: s.EditTitle, Instructions: s.EditText, Role: role, Dir: dir}); err != nil {
		s.EditErr = err.Error()
		return
	}
	clearTaskEdit(s)
}

func (a *App) addDraftTask(s *tasksplugin.State, cfg team.Config) {
	role, title, instructions, err := parseDraft(s.Draft, cfg)
	if err == nil {
		_, err = a.team.Add(team.NewTask{Title: title, Instructions: instructions, Role: role, Dir: s.Dir, Workspace: s.Workspace})
	}
	if err != nil {
		s.Err = err.Error()
		return
	}
	s.Draft, s.Err = "", ""
}

// The kanban: a column for each step of a task's way, side by side,
// scrolling sideways when the pane is too narrow for them.

type kanbanColumn struct {
	label  string
	states []team.State
	// main is the state the column is about, which colors its dot and
	// goes unnamed on its cards.
	main team.State
}

// kanbanColumns are the board's columns, in the order work moves through
// them. Failed tasks wait for the user with those that need them, and
// canceled ones end with the done.
var kanbanColumns = []kanbanColumn{
	{"Queued", []team.State{team.Open}, team.Open},
	{"Running", []team.State{team.Starting, team.Running}, team.Running},
	{"Needs you", []team.State{team.NeedsYou, team.Failed}, team.NeedsYou},
	{"In review", []team.State{team.Review}, team.Review},
	{"Done", []team.State{team.Done, team.Canceled}, team.Done},
}

const (
	kanbanGap      = 10
	kanbanMinWidth = 230
)

// boardLayoutSwitch chooses between the list and the kanban, for every
// board.
func (a *App) boardLayoutSwitch(c *ui.Context, k *colors) {
	ui.Row(c.Key("tasks-layout")).Gap(2).Padding(2).Radius(8).Background(k.hover).Shrink(0).Role(ui.RoleGroup).Label("Board layout").Children(func() {
		option := func(kanban bool, glyph, tip string) {
			on := prefs.TaskBoardKanban == kanban
			b := ui.Box(c.Key(glyph)).Size(26, 22).Center().Radius(6).Role(ui.RoleButton).Label(tip).Tooltip(tip).
				Selected(on).Cursor(ui.CursorPointer)
			col := k.iconMuted
			switch {
			case on:
				b.Background(k.tabActive)
				col = k.text
			case b.Hovered():
				b.Background(k.hover)
			}
			b.Children(func() { ui.Icon(c, icon(glyph)).Size(14, 14).TextColor(col) })
			if b.Clicked() && !on {
				prefs.TaskBoardKanban = kanban
				a.savePreferences()
			}
		}
		option(false, "list", "Show as a list")
		option(true, "square-kanban", "Show as a kanban")
	})
}

func (a *App) tasksKanban(c *ui.Context, k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, tasks []team.Task) {
	// The columns share the pane's width, down to a width a card reads in.
	// The pane's card insets its content a little from its bounds.
	const inset = 12
	n := float32(len(kanbanColumns))
	width := (p.bounds.W - inset - 2*tasksPad - (n-1)*kanbanGap) / n
	width = max(width, kanbanMinWidth)
	ui.ScrollHorizontal(c.Key("tasks-kanban")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Row(c).FillHeight().Padding(2, tasksPad, tasksPad, tasksPad).Gap(kanbanGap).AlignItems(ui.Stretch).Children(func() {
			for _, col := range kanbanColumns {
				var group []team.Task
				for _, task := range tasks {
					if slices.Contains(col.states, task.State) {
						group = append(group, task)
					}
				}
				a.kanbanColumn(c.Key(col.label), k, p, s, cfg, col, group, width)
			}
		})
	})
}

func (a *App) kanbanColumn(c *ui.Context, k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, col kanbanColumn, group []team.Task, width float32) {
	ui.Column(c).Width(width).Shrink(0).FillHeight().MinHeight(0).Radius(10).Background(k.hover).Border(1, k.cardBorder).Clip().
		Label(col.label + " column").Children(func() {
		ui.Row(c).FillWidth().Padding(9, 12, 7, 12).Gap(7).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(7, 7).Radius(4).Background(a.stateColor(k, col.main)).Shrink(0)
			ui.Text(c, col.label).FontSize(12).FontWeight(650).TextColor(k.text)
			ui.Text(c, fmt.Sprint(len(group))).FontSize(11.5).TextColor(k.textFaint)
		})
		ui.Scroll(c.Key("cards")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(0, 8, 8, 8).Gap(8).Children(func() {
				if len(group) == 0 {
					ui.Text(c, "No tasks").FontSize(11.5).TextColor(k.textFaint).Padding(6, 4)
				}
				for _, task := range group {
					a.kanbanCard(c.Key(task.ID), k, p, s, cfg, col, task)
				}
			})
		})
	})
}

// kanbanCard is a task as a card: who and its actions, what, where, and
// its note; its details open in the card when its title is clicked.
func (a *App) kanbanCard(c *ui.Context, k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, col kanbanColumn, task team.Task) {
	open := s.Open == task.ID
	ui.Column(c).FillWidth().Padding(8, 8, 9, 10).Gap(5).Radius(8).Background(k.tabActive).Border(1, k.cardBorder).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("#%d", task.ID)).FontSize(11).TextColor(k.textFaint).Shrink(0)
			pill(c, "@"+task.Role, k.accent)
			ui.Spacer(c)
			a.taskActions(c, k, p, task)
		})
		head := ui.ButtonBase(c.Key("title")).FillWidth().Justify(ui.Start).Role(ui.RoleButton).Cursor(ui.CursorPointer).
			Label(fmt.Sprintf("Task %d: %s. Show details", task.ID, task.Title))
		head.Children(func() {
			ui.Text(c, task.Title).FontSize(12.5).FontWeight(600).TextColor(k.text).MaxLines(3).Ellipsis("…").Grow(1).MinWidth(0)
		})
		if head.Clicked() {
			if open {
				s.Open = 0
			} else {
				s.Open = task.ID
			}
		}
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
			if task.State != col.main {
				// The column holds more than one state: say which.
				pill(c, stateLabel(task.State), a.stateColor(k, task.State))
			}
			a.taskMeta(c, k, task)
		})
		a.taskQueueReason(c, k, task)
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
			ui.Text(c, note).FontSize(11.5).TextColor(color).MaxLines(3).Ellipsis("…")
		}
		if open {
			a.taskDetails(c, k, s, cfg, task)
		}
	})
}

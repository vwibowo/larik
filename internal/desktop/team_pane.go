package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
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

func (a *App) stateColor(k *colors, s team.State) style.Color {
	switch s {
	case team.NeedsYou, team.Failed:
		return k.attention
	case team.Running, team.Starting:
		return k.busy
	case team.Review:
		return k.accent
	case team.Done:
		return style.Hex("#34c759")
	}
	return k.textFaint
}

// The Task Board: a header with the team's state and its controls, a card
// to add a task, and a card for each state the board has tasks in.

const tasksPad = 14

func (a *App) tasksView(k *colors, t *Tab, p *Pane) {
	s := p.tasksState()
	if s == nil {
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.team == nil {
		ui.Column().Key("tasks-unavailable").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24), style.Gap(10)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Task Board unavailable").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
			// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(a.teamUnavailable()).Style(style.FontSize(12), style.TextColor(k.attention))
		})
		return
	}
	w, ok := a.workspace(s.Workspace)
	if !ok {
		a.workspaceGone(k, p)
		return
	}
	s.Name = w.Name
	cfg := teamFor(s.Dir)
	tasks := a.workspaceTasks(w.ID)
	ui.Column().Key(fmt.Sprintf("tasks-%d", p.ID)).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		a.tasksHeader(k, w, cfg, tasks)
		a.tasksComposer(k, t, s, cfg)
		if prefs.TaskBoardKanban && len(tasks) > 0 {
			a.tasksKanban(k, p, s, cfg, tasks)
			return
		}
		ui.ScrollView().Key("tasks-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(2, tasksPad, tasksPad, tasksPad), style.Gap(10)).Children(func() {
				if len(tasks) == 0 {
					a.tasksEmpty(k, cfg)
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
						// TODO(mygo 1.0): taskSection no longer takes a context: give the key to the element it makes with .Key
						a.taskSection(k, p, s, cfg, state, group)
					}
				}
			})
		})
	})
}

// toolButton is a borderless icon button with a tooltip; color tints its
// icon, or leaves it muted.
func toolButton(k *colors, glyph, tip string, color *style.Color, disabled bool) bool {
	b := ui.Box().Style(style.Width(26), style.Height(26), style.Align(style.Center), style.Justify(style.Center), style.Radius(7), style.NoShrink(true)).Role(ui.RoleButton).Label(tip).Tooltip(tip)
	if disabled {
		// TODO(mygo 1.0): .Opacity is an attribute now: put s.Opacity(…) in the element's Style, given a signal or a function of the state
		b.Style(ui.LiveOpacity(0.35)).Disabled(true)
	} else {
		// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
		b.Cursor(style.CursorPointer)
		// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if b.Pressed() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(k.pressed)
		} else if b.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			b.Background(k.hover)
		}
	}
	col := k.iconMuted
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if color != nil {
		col = *color
	} else if b.Hovered() && !disabled {
		col = k.text
	}
	b.Children(func() {
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon(glyph)).Style(style.Width(15), style.Height(15), style.TextColor(col))
	})
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	return !disabled && b.Clicked()
}

// pill is a small rounded label in a tint of color.
func pill(text string, color style.Color) {
	// TODO(mygo 1.0): .Background(color.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Padding(1, 7), style.Radius(9), style.Background(color.Alpha(0.16)), style.NoShrink(true)).Children(func() {
		ui.Text(text).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(color), style.SingleLine(true))
	})
}

// workspaceGone is the board of a workspace the user deleted, as a tab
// brought back by Undo Close shows it.
func (a *App) workspaceGone(k *colors, p *Pane) {
	ui.Column().Key(fmt.Sprintf("tasks-gone-%d", p.ID)).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24)).Children(func() {
		// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon("users")).Style(style.Width(22), style.Height(22), style.TextColor(k.iconMuted))
		// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("This Workspace was deleted").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
		// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text("Its tasks are gone. Make a new one from Workspaces in the sidebar.").Style(style.FontSize(12), style.TextColor(k.textMuted))
		ui.Button("Close").Key("close").OnClick(func() {
			a.later(func() { a.closePane(p, closeExit) })
		})
	})
}

func (a *App) tasksHeader(k *colors, w team.Workspace, cfg team.Config, tasks []team.Task) {
	global := a.team.Config()
	counts := map[team.State]int{}
	for _, task := range tasks {
		counts[task.State]++
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(12, tasksPad, 10, tasksPad), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
			ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(w.Name).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).
					Tooltip(w.Name + " — the AI team's Workspace for " + shortDir(w.Dir))
				if global.Paused {
					pill("Paused", k.attention)
				}
			})
			ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
				shown := false
				for _, st := range []team.State{team.NeedsYou, team.Running, team.Open, team.Review, team.Failed, team.Done} {
					if n := counts[st]; n > 0 {
						pill(fmt.Sprintf("%d %s", n, strings.ToLower(stateLabel(st))), a.stateColor(k, st))
						shown = true
					}
				}
				detail := fmt.Sprintf("%d workers total · %s", global.Workers, roleList(cfg))
				if shown {
					detail = "· " + detail
				}
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(detail).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
			})
		})
		glyph, tip := "pause", "Pause: start no new tasks; running ones finish"
		if global.Paused {
			glyph, tip = "play", "Resume: start queued tasks again"
		}
		a.boardLayoutSwitch(k)
		// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
		if toolButton(k, glyph, tip, nil, false) {
			cfg := editTeam()
			cfg.Paused = !cfg.Paused
			a.savePreferences()
			a.team.Poke()
		}
		// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
		if toolButton(k, "list-checks", "Clear done and canceled tasks", nil, counts[team.Done]+counts[team.Canceled] == 0) {
			var ids []int
			for _, t := range tasks {
				if t.State == team.Done || t.State == team.Canceled {
					ids = append(ids, t.ID)
				}
			}
			a.team.Remove(ids...)
		}
		// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
		if toolButton(k, "settings-2", "Edit the team's roles", nil, false) {
			a.openSettingsTo("Task Board")
		}
	})
}

func (a *App) tasksComposer(k *colors, t *Tab, s *tasksplugin.State, cfg team.Config) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, tasksPad, 12, tasksPad), style.Gap(5)).Children(func() {
		// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .Border(k.cardBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		card := ui.Row().Style(style.Width(style.Fill), style.Padding(5, 5, 5, 12), style.Gap(8), style.Align(style.Center), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder))
		card.Children(func() {
			// TODO(mygo 1.0): ui.TextInputBase takes a signal in 1.0, not a pointer: keep s.Draft in a *ui.Signal and pass it
			in := ui.TextInputBase(&s.Draft).
				Placeholder("Give the team a task: @engineer upgrade the deps · @planner upgrade every repo here").Key("tasks-draft").Style(style.Grow(1), style.MinWidth(0), style.FontSize(13)).
				Label("New task")
			if s.Focus && a.tab() == t {
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				in.Focus()
				s.Focus = false
			}
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if in.Changed() {
				s.Err, s.MentionHidden, s.MentionSel = "", false, 0
			}
			mention, chose := a.mentionInput(in, s, cfg)
			s.Mention = mention.matches != nil
			dir := ui.ButtonBase().Key("tasks-dir").Style(style.Padding(3, 7), style.Radius(7), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Shrink(1), style.MinWidth(0), style.MaxWidth(200)).Role(ui.RoleButton).
				Label("Folder new tasks work in: " + s.Dir).Tooltip("New tasks work in " + s.Dir + "; click to change")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if dir.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				dir.Background(k.hover)
			}
			dir.Children(func() {
				// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon("folder-open")).Style(style.Width(13), style.Height(13), style.TextColor(k.iconMuted), style.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(filepath.Base(s.Dir)).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			})
			dir.OnClick(func() {
				a.chooseFolder("Choose the folder new tasks work in", s.Dir, func(d string) {
					if st, err := os.Stat(d); err == nil && st.IsDir() {
						s.Dir = d
						a.changed()
					}
				})
			})
			accent := k.accent
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			send := toolButton(k, "arrow-up", "Add the task (Enter)", &accent, strings.TrimSpace(s.Draft) == "")
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if (in.Submitted() && !chose && !s.Mention) || send {
				a.addDraftTask(s, cfg)
			}
			a.composerInput = in
			a.composerMention = mention
		})
		if a.composerMention.matches != nil {
			a.mentionList(k, a.composerInput, s, a.composerMention)
		}
		a.assignChips(k, a.composerInput, s, cfg)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.Err != "" {
			// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.Err).Style(style.FontSize(11), style.TextColor(k.attention), style.Padding(0, 4))
		}
	})
}

func (a *App) tasksEmpty(k *colors, cfg team.Config) {
	// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Padding(18, 18), style.Gap(12), style.Radius(10), style.Background(k.hover)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("users")).Style(style.Width(16), style.Height(16), style.TextColor(k.accent))
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Give your AI team work").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
		})
		steps := []string{
			"Start a task with a role to choose who takes it: " + roleList(cfg) + ". Without one, the planner takes it.",
			"Ask the planner for a big job, such as “@planner upgrade the outdated dependencies of every repo here”. It adds a task per repo.",
			fmt.Sprintf("Up to %d tasks run at once, one at a time per repository, each on its own branch. Finished work goes to review; nothing is pushed.", a.team.Config().Workers),
			"Tasks keep running while the window is closed, as long as Larik Desktop runs in the menu bar.",
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, l := range steps {
			ui.Row().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(11), style.FontWeight(700), style.TextColor(k.accent), style.Width(12), style.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(l).Style(style.FontSize(12), style.TextColor(k.textMuted), style.Grow(1), style.MinWidth(0))
			})
		}
	})
}

// taskSection is the card of the tasks in one state, under a header that
// folds it. Done and canceled ones start folded.
func (a *App) taskSection(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, state team.State, group []team.Task) {
	if s.Folded == nil {
		s.Folded = map[string]bool{string(team.Done): true, string(team.Canceled): true}
	}
	folded := s.Folded[string(state)]
	// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(k.cardBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder), style.Overflow(style.Clip)).Children(func() {
		head := ui.ButtonBase().Key("head").Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
			Label(stateLabel(state) + " section")
		head.Children(func() {
			chevron := "chevron-down"
			if folded {
				chevron = "chevron-right"
			}
			// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon(chevron)).Style(style.Width(13), style.Height(13), style.TextColor(k.iconMuted), style.NoShrink(true))
			// TODO(mygo 1.0): .Background(a.stateColor(k, state)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(a.stateColor(k, state)), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(stateLabel(state)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.text))
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(fmt.Sprint(len(group))).Style(style.FontSize(11.5), style.TextColor(k.textFaint))
		})
		// TODO(mygo 1.0): this handler changes s.Folded[string(state)], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		head.OnClick(func() {
			s.Folded[string(state)] = !folded
		})
		if folded {
			return
		}
		for _, task := range group {
			// TODO(mygo 1.0): .Background(k.cardBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(k.cardBorder))
			// TODO(mygo 1.0): taskRow no longer takes a context: give the key to the element it makes with .Key
			a.taskRow(k, p, s, cfg, task)
		}
	})
}

// taskRow is a task: what, who, where, its note, and icons for what can be
// done with it; its details open below when its title is clicked.
func (a *App) taskRow(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, task team.Task) {
	open := s.Open == task.ID
	ui.Column().Style(style.Width(style.Fill), style.Padding(9, 10, 9, 12), style.Gap(6)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Start)).Children(func() {
			head := ui.ButtonBase().Key("title").Style(style.Grow(1), style.MinWidth(0), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
				Label(fmt.Sprintf("Task %d: %s. Show details", task.ID, task.Title))
			head.Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					ui.Row().Style(style.Gap(7), style.Align(style.Center), style.MinWidth(0)).Children(func() {
						// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Textf("#%d", task.ID).Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.NoShrink(true))
						// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(task.Title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
						pill("@"+task.Role, k.accent)
					})
					a.taskMeta(k, task)
				})
			})
			// TODO(mygo 1.0): this handler changes s.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			head.OnClick(func() {
				if open {
					s.Open = 0
				} else {
					s.Open = task.ID
				}
			})
			a.taskActions(k, p, task)
		})
		a.taskQueueReason(k, task)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
			// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(note).Style(style.FontSize(11.5), style.TextColor(color), style.MaxLines(2), style.Ellipsis("…"))
		}
		if open {
			a.taskDetails(k, s, cfg, task)
		}
	})
}

// taskQueueReason is derived by the dispatcher, never by running git on the UI
// thread. Preserve the task's own note beneath it (e.g. a previous failed run).
func (a *App) taskQueueReason(k *colors, task team.Task) {
	if task.State != team.Open || task.Queue == nil {
		return
	}
	// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(task.Queue.Message).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.MaxLines(3), style.Ellipsis("…")).Tooltip(task.Queue.Message)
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
func (a *App) taskMeta(k *colors, t team.Task) {
	ui.Row().Style(style.Gap(10), style.Align(style.Center), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
		item := func(glyph, text string) {
			ui.Row().Style(style.Gap(4), style.Align(style.Center), style.MinWidth(0), style.Shrink(1)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon(glyph)).Style(style.Width(11), style.Height(11), style.TextColor(k.textFaint), style.NoShrink(true))
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(text).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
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
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(strings.Join(extra, " · ")).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.NoShrink(true))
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

func (a *App) taskActions(k *colors, p *Pane, task team.Task) {
	green, red := style.Hex("#34c759"), style.Hex("#ff453a")
	ui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		do := func(action, glyph, tip string, color *style.Color) {
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			if toolButton(k, glyph, tip, color, false) {
				if _, err := a.team.Do(task.ID, action, ""); err != nil {
					a.err = err.Error()
				}
			}
		}
		switch task.State {
		case team.Open:
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			if s := p.tasksState(); s != nil && toolButton(k, "pencil", "Edit: change its title, instructions, role or folder", nil, false) {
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
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			if toolButton(k, "square-terminal", "Show its agent's terminal beside the board", nil, false) {
				sid, dir := task.SID, task.Dir
				a.later(func() { a.openTaskSession(p, sid, dir) })
			}
		}
		if !task.State.Finished() && task.State != team.Review {
			do("cancel", "x", "Cancel: stop it and end its agent", &red)
		}
		if task.State.Finished() || task.State == team.Review {
			// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
			if toolButton(k, "trash-2", "Remove it from the board; its branch stays", nil, false) {
				a.team.Remove(task.ID)
			}
		}
	})
}

// taskDetails shows what a task was asked, what it did and what happened
// to it, and lets the user send work in review back.
func (a *App) taskDetails(k *colors, s *tasksplugin.State, cfg team.Config, task team.Task) {
	// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(8), style.Background(k.hover)).Children(func() {
		field := func(label, value string, faint bool) {
			if strings.TrimSpace(value) == "" {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
				// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.textFaint), style.Width(64), style.NoShrink(true))
				color, size := k.textMuted, float32(11.5)
				if faint {
					color, size = k.textFaint, 11
				}
				// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(value).Style(style.FontSize(size), style.TextColor(color), style.Grow(1), style.MinWidth(0)).Selectable()
			})
		}
		if task.State == team.Open && task.Queue != nil {
			field("Queued", task.Queue.Message, false)
		}
		if s.EditID == task.ID {
			a.taskEditor(k, s, task)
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
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Padding(4, 0, 0, 0)).Children(func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.Notes in a *ui.Signal and pass it
				in := ui.TextInput(&s.Notes).
					Placeholder("What should change? Sends it back to @"+task.Role).Key("notes").Style(style.Grow(1), style.MinWidth(0)).
					Label("Review notes")
				// TODO(mygo 1.0): toolButton no longer takes a context: give the key to the element it makes with .Key
				back := toolButton(k, "undo-2", "Send it back with these notes", nil, strings.TrimSpace(s.Notes) == "")
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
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
func (a *App) taskEditor(k *colors, s *tasksplugin.State, task team.Task) {
	label := func(text string) {
		// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(text).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.textFaint), style.Width(64), style.NoShrink(true))
	}
	row := func(name string, body func()) {
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
			label(name)
			body()
		})
	}
	ui.Column().Key("task-editor").Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		if task.State != team.Open {
			// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("No longer queued: it is %s now, so it can't be edited.", strings.ToLower(stateLabel(task.State))).
				Style(style.FontSize(11.5), style.TextColor(k.attention))
		}
		row("Title", func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.EditTitle in a *ui.Signal and pass it
			ui.TextInput(&s.EditTitle).Placeholder("What to do, in a line").Key("edit-title").Style(style.Grow(1), style.MinWidth(0)).Label("Task title")
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
			label("Asked")
			// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep s.EditText in a *ui.Signal and pass it
			ui.TextArea(&s.EditText).
				Placeholder("What the agent is told to do").Key("edit-text").Style(style.Grow(1), style.MinWidth(0), style.Height(120)).Label("Task instructions")

		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if neverStarted(task) {
			row("Role", func() {
				ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Wrap(true)).Children(func() {
					if s.EditRolesLoading {
						// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Loading roles…").Style(style.FontSize(11.5), style.TextColor(k.textMuted))
					}
					for _, h := range s.EditRoles {
						on := s.EditRole == h
						b := ui.Box().Key("edit-role-"+h).Style(style.Padding(2, 8), style.Radius(9), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("Role @" + h).
							Selected(on)
						col := k.textMuted
						// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
						switch {
						case on:
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							b.Background(k.accent.Alpha(0.18))
							col = k.accent
						case b.Hovered():
							// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
							b.Background(k.hover)
						}
						b.Children(func() {
							// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text("@"+h).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
						})
						// TODO(mygo 1.0): this handler changes s.EditRole, s.EditErr, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						b.OnClick(func() {
							s.EditRole, s.EditErr = h, ""
						})
					}
				})
			})
			row("Folder", func() {
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.EditDir in a *ui.Signal and pass it
				in := ui.TextInput(&s.EditDir).
					Placeholder("A folder; a relative one is inside "+shortDir(s.Dir)).Key("edit-dir").Style(style.Grow(1), style.MinWidth(0)).Label("Task folder")

				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				if in.Changed() {
					s.EditErr = ""
					a.loadTaskEditRoles(s)
				}
			})
			if s.EditRolesErr != "" {
				// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s.EditRolesErr).Style(style.FontSize(11.5), style.TextColor(k.attention))
			} else if !s.EditRolesLoading && !slices.Contains(s.EditRoles, s.EditRole) {
				// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Choose a role from this folder's team; @"+s.EditRole+" is not available here.").Style(style.FontSize(11.5), style.TextColor(k.attention))
			}
		} else {
			row("Role", func() {
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("@"+task.Role).Style(style.FontSize(11.5), style.TextColor(k.textMuted))
			})
			row("Folder", func() {
				// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(task.Dir).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.Grow(1), style.MinWidth(0)).Selectable()
			})
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Role and folder are locked: the task already has a branch or a run.").Style(style.FontSize(11), style.TextColor(k.textFaint))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if s.EditErr != "" {
			// TODO(mygo 1.0): .TextColor(k.attention) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s.EditErr).Style(style.FontSize(11.5), style.TextColor(k.attention))
		}
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button("Cancel").Key("edit-cancel").Label("Cancel editing").OnClick(func() {
				clearTaskEdit(s)
			})
			ui.Button("Save").Key("edit-save").Label("Save the task").OnClick(func() {
				a.saveTaskEdit(s, task)
			})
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
func (a *App) boardLayoutSwitch(k *colors) {
	// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Key("tasks-layout").Style(style.Gap(2), style.Padding(2), style.Radius(8), style.Background(k.hover), style.NoShrink(true)).Role(ui.RoleGroup).Label("Board layout").Children(func() {
		option := func(kanban bool, glyph, tip string) {
			on := prefs.TaskBoardKanban == kanban
			b := ui.Box().Key(glyph).Style(style.Width(26), style.Height(22), style.Align(style.Center), style.Justify(style.Center), style.Radius(6), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(tip).Tooltip(tip).
				Selected(on)
			col := k.iconMuted
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			switch {
			case on:
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(k.tabActive)
				col = k.text
			case b.Hovered():
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(k.hover)
			}
			b.Children(func() {
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon(glyph)).Style(style.Width(14), style.Height(14), style.TextColor(col))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if b.Clicked() && !on {
				prefs.TaskBoardKanban = kanban
				a.savePreferences()
			}
		}
		option(false, "list", "Show as a list")
		option(true, "square-kanban", "Show as a kanban")
	})
}

func (a *App) tasksKanban(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, tasks []team.Task) {
	// The columns share the pane's width, down to a width a card reads in.
	// The pane's card insets its content a little from its bounds.
	const inset = 12
	n := float32(len(kanbanColumns))
	width := (p.bounds.W - inset - 2*tasksPad - (n-1)*kanbanGap) / n
	width = max(width, kanbanMinWidth)
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Key("tasks-kanban").Children(func() {
		ui.Row().Style(style.Height(style.Fill), style.Padding(2, tasksPad, tasksPad, tasksPad), style.Gap(kanbanGap), style.Align(style.Stretch)).Children(func() {
			for _, col := range kanbanColumns {
				var group []team.Task
				for _, task := range tasks {
					if slices.Contains(col.states, task.State) {
						group = append(group, task)
					}
				}
				// TODO(mygo 1.0): kanbanColumn no longer takes a context: give the key to the element it makes with .Key
				a.kanbanColumn(k, p, s, cfg, col, group, width)
			}
		})
	})
}

func (a *App) kanbanColumn(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, col kanbanColumn, group []team.Task, width float32) {
	// TODO(mygo 1.0): .Background(k.hover) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(k.cardBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(width), style.NoShrink(true), style.Height(style.Fill), style.MinHeight(0), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder), style.Overflow(style.Clip)).
		Label(col.label + " column").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(9, 12, 7, 12), style.Gap(7), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .Background(a.stateColor(k, col.main)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(a.stateColor(k, col.main)), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(col.label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.text))
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(fmt.Sprint(len(group))).Style(style.FontSize(11.5), style.TextColor(k.textFaint))
		})
		ui.ScrollView().Key("cards").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 8, 8, 8), style.Gap(8)).Children(func() {
				if len(group) == 0 {
					// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("No tasks").Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.Padding(6, 4))
				}
				for _, task := range group {
					// TODO(mygo 1.0): kanbanCard no longer takes a context: give the key to the element it makes with .Key
					a.kanbanCard(k, p, s, cfg, col, task)
				}
			})
		})
	})
}

// kanbanCard is a task as a card: who and its actions, what, where, and
// its note; its details open in the card when its title is clicked.
func (a *App) kanbanCard(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, col kanbanColumn, task team.Task) {
	open := s.Open == task.ID
	// TODO(mygo 1.0): .Background(k.tabActive) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(k.cardBorder) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Padding(8, 8, 9, 10), style.Gap(5), style.Radius(8), style.Background(k.tabActive), style.BorderWidth(1), style.BorderColor(k.cardBorder)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): .TextColor(k.textFaint) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Textf("#%d", task.ID).Style(style.FontSize(11), style.TextColor(k.textFaint), style.NoShrink(true))
			pill("@"+task.Role, k.accent)
			ui.Spacer()
			a.taskActions(k, p, task)
		})
		head := ui.ButtonBase().Key("title").Style(style.Width(style.Fill), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
			Label(fmt.Sprintf("Task %d: %s. Show details", task.ID, task.Title))
		head.Children(func() {
			// TODO(mygo 1.0): .TextColor(k.text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(task.Title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.text), style.MaxLines(3), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		})
		// TODO(mygo 1.0): this handler changes s.Open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		head.OnClick(func() {
			if open {
				s.Open = 0
			} else {
				s.Open = task.ID
			}
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			if task.State != col.main {
				// The column holds more than one state: say which.
				pill(stateLabel(task.State), a.stateColor(k, task.State))
			}
			a.taskMeta(k, task)
		})
		a.taskQueueReason(k, task)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
			// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(note).Style(style.FontSize(11.5), style.TextColor(color), style.MaxLines(3), style.Ellipsis("…"))
		}
		if open {
			a.taskDetails(k, s, cfg, task)
		}
	})
}

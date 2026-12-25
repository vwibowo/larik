package desktop

import (
	"fmt"
	"larik/internal/desktop/locales"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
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

// boardShape is what the Task Board is made for: whether the team is
// there, and whether its workspace still is.
type boardShape struct{ available, gone bool }

func (a *App) tasksView(k *colors, t *Tab, p *Pane) {
	s := p.tasksState()
	if s == nil {
		return
	}
	rev := a.revision()
	shape := pane.Live(rev, func() boardShape {
		if a.team == nil {
			return boardShape{}
		}
		_, ok := a.workspace(s.Workspace)
		return boardShape{available: true, gone: !ok}
	})
	ui.DynamicOn(shape, func(b boardShape) {
		switch {
		case !b.available:
			ui.Column().Key("tasks-unavailable").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(24), style.Gap(10)).Children(func() {
				ui.Text("Task Board unavailable").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
				ui.Text(pane.Live(rev, a.teamUnavailable)).Style(style.FontSize(12), style.TextColor(k.attention))
			})
		case b.gone:
			a.workspaceGone(k, p)
		default:
			a.taskBoard(k, t, p, s)
		}
	})
}

// board is what a Task Board reads of the team as the revision changes,
// read once for each revision.
type board struct {
	rev   *pane.Rev
	s     *tasksplugin.State
	at    uint64
	have  bool
	w     team.Workspace
	cfg   team.Config
	tasks []team.Task
}

func (b *board) read(a *App) *board {
	if v := b.rev.Get(); !b.have || v != b.at {
		b.at, b.have = v, true
		b.w, _ = a.workspace(b.s.Workspace)
		b.s.Name = b.w.Name
		b.cfg = teamFor(b.s.Dir)
		b.tasks = a.workspaceTasks(b.w.ID)
	}
	return b
}

// taskKey sums up what a task's row shows.
func (a *App) taskKey(t team.Task) string {
	queue := ""
	if t.Queue != nil {
		queue = t.Queue.Message
	}
	running := ""
	if t.State == team.Running && !t.Started.IsZero() {
		running = runningFor(time.Since(t.Started))
	}
	return fmt.Sprintf("%d|%s|%d|%s|%s|%v;", t.ID, t.State, t.Updated.UnixNano(), queue, running, a.team.Live(t))
}

// boardKey sums up what the board's list or kanban shows: when it
// changes, they are made anew. Text typed in its fields is not in it.
func (a *App) boardKey(b *board) string {
	s := b.s
	var sb strings.Builder
	fmt.Fprintf(&sb, "k=%v|open=%d|edit=%d|remote=%v|roles=%s|", prefs.TaskBoardKanban, s.Open, s.EditID, a.isRemote(), roleList(b.cfg))
	// In a fixed order: a map's would make the key, and the board, anew.
	for _, state := range slices.Sorted(maps.Keys(s.Folded)) {
		fmt.Fprintf(&sb, "%s=%v,", state, s.Folded[state])
	}
	for _, t := range b.tasks {
		sb.WriteString(a.taskKey(t))
	}
	return sb.String()
}

func (a *App) taskBoard(k *colors, t *Tab, p *Pane, s *tasksplugin.State) {
	rev := a.revision()
	b := &board{rev: rev, s: s}
	read := func() *board { return b.read(a) }
	ui.Column().Key(fmt.Sprintf("tasks-%d", p.ID)).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		a.tasksHeader(k, read)
		a.tasksComposer(k, t, s, func() team.Config { return read().cfg })
		ui.DynamicOn(func() string { return a.boardKey(read()) }, func(string) {
			b := read()
			if prefs.TaskBoardKanban && len(b.tasks) > 0 {
				a.tasksKanban(k, p, s, b.cfg, b.tasks)
				return
			}
			ui.ScrollView().Key("tasks-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Padding(2, tasksPad, tasksPad, tasksPad), style.Gap(10)).Children(func() {
					if len(b.tasks) == 0 {
						a.tasksEmpty(k, b.cfg)
						return
					}
					for _, state := range team.States {
						var group []team.Task
						for _, task := range b.tasks {
							if task.State == state {
								group = append(group, task)
							}
						}
						if len(group) > 0 {
							a.taskSection(k, p, s, b.cfg, state, group)
						}
					}
				})
			})
		})
	})
}

// toolButton is a borderless icon button with a tooltip; color tints its
// icon, or leaves it muted. disabled, when given, tells when it is off.
func toolButton(k *colors, glyph, tip string, color *style.Color, disabled func() bool, onClick func()) ui.Element {
	off := func() bool { return disabled != nil && disabled() }
	b := ui.Box().Style(style.Width(26), style.Height(26), style.Align(style.Center), style.Justify(style.Center), style.Radius(7), style.NoShrink(true),
		style.Dynamic(func() style.Attr {
			if off() {
				return style.Opacity(0.35)
			}
			return style.Of(style.Cursor(style.CursorPointer), style.Hover(style.Background(k.hover)), style.Pressed(style.Background(k.pressed)))
		})).Role(ui.RoleButton).Label(tip).Tooltip(tip).Disabled(off)
	hovered := ui.NewSignal(false)
	b.OnHover(hovered.Set)
	b.Children(func() {
		ui.Icon(icon(glyph)).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color {
			switch {
			case color != nil:
				return *color
			case hovered.Get() && !off():
				return k.text
			}
			return k.iconMuted
		}))
	})
	b.OnClick(func() {
		if !off() {
			onClick()
		}
	})
	return b
}

// pill is a small rounded label in a tint of color.
func pill(text string, color style.Color) {
	ui.Row().Style(style.Padding(1, 7), style.Radius(9), style.Background(color.Alpha(0.16)), style.NoShrink(true)).Children(func() {
		ui.Text(text).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(color), style.SingleLine(true))
	})
}

// workspaceGone is the board of a workspace the user deleted, as a tab
// brought back by Undo Close shows it.
func (a *App) workspaceGone(k *colors, p *Pane) {
	ui.Column().Key(fmt.Sprintf("tasks-gone-%d", p.ID)).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(24)).Children(func() {
		ui.Icon(icon("users")).Style(style.Width(22), style.Height(22), style.TextColor(k.iconMuted))
		ui.Text("This Workspace was deleted").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
		ui.Text("Its tasks are gone. Make a new one from Workspaces in the sidebar.").Style(style.FontSize(12), style.TextColor(k.textMuted))
		ui.Button("Close").Key("close").OnClick(func() {
			a.later(func() { a.closePane(p, closeExit) })
		})
	})
}

// headerLook is what the board's header shows.
type headerLook struct {
	name, dir, detail string
	paused            bool
	counts            string
	cleanable         bool
}

func (a *App) tasksHeader(k *colors, read func() *board) {
	rev := a.revision()
	look := func() headerLook {
		b := read()
		global := a.team.Config()
		counts := map[team.State]int{}
		for _, task := range b.tasks {
			counts[task.State]++
		}
		l := headerLook{name: b.w.Name, dir: b.w.Dir, paused: global.Paused, cleanable: counts[team.Done]+counts[team.Canceled] > 0}
		for _, st := range []team.State{team.NeedsYou, team.Running, team.Open, team.Review, team.Failed, team.Done} {
			if n := counts[st]; n > 0 {
				l.counts += fmt.Sprintf("%d %s\x00%s\n", n, strings.ToLower(stateLabel(st)), st)
			}
		}
		l.detail = fmt.Sprintf("%d workers total · %s", global.Workers, roleList(b.cfg))
		return l
	}
	ui.Row().Style(style.Width(style.Fill), style.Padding(12, tasksPad, 10, tasksPad), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.DynamicOn(look, func(l headerLook) {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(5)).Children(func() {
				ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
					ui.Text(l.name).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1)).
						Tooltip(l.name + " — the AI team's Workspace for " + shortDir(l.dir))
					if l.paused {
						pill("Paused", k.attention)
					}
				})
				ui.Row().Style(style.Gap(5), style.Align(style.Center), style.MinWidth(0), style.Overflow(style.ClipX)).Children(func() {
					detail := l.detail
					for _, line := range strings.Split(strings.TrimSuffix(l.counts, "\n"), "\n") {
						text, st, ok := strings.Cut(line, "\x00")
						if !ok {
							continue
						}
						pill(text, a.stateColor(k, team.State(st)))
						detail = "· " + l.detail
					}
					ui.Text(detail).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
				})
			})
		})
		a.boardLayoutSwitch(k)
		ui.DynamicOn(pane.Live(rev, func() bool { return a.team.Config().Paused }), func(paused bool) {
			glyph, tip := "pause", "Pause: start no new tasks; running ones finish"
			if paused {
				glyph, tip = "play", "Resume: start queued tasks again"
			}
			toolButton(k, glyph, tip, nil, nil, func() {
				cfg := editTeam()
				cfg.Paused = !cfg.Paused
				a.savePreferences()
				a.team.Poke()
				a.bump()
			}).Key("tasks-pause")
		})
		toolButton(k, "list-checks", "Clear done and canceled tasks", nil, pane.Bool(rev, func() bool { return !look().cleanable }), func() {
			var ids []int
			for _, t := range read().tasks {
				if t.State == team.Done || t.State == team.Canceled {
					ids = append(ids, t.ID)
				}
			}
			a.team.Remove(ids...)
			a.bump()
		}).Key("tasks-clear")
		toolButton(k, "settings-2", "Edit the team's roles", nil, nil, func() {
			a.openSettingsTo("Task Board")
			a.bump()
		}).Key("tasks-settings")
	})
}

func (a *App) tasksComposer(k *colors, t *Tab, s *tasksplugin.State, cfg func() team.Config) {
	rev := a.revision()
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, tasksPad, 12, tasksPad), style.Gap(5)).Children(func() {
		var in *ui.TextInputElement
		card := ui.Row().Style(style.Width(style.Fill), style.Padding(5, 5, 5, 12), style.Gap(8), style.Align(style.Center), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder))
		card.Children(func() {
			in = ui.TextInputBase(pane.Ptr(rev, &s.Draft))
			in.Placeholder("Give the team a task: @engineer upgrade the deps · @planner upgrade every repo here").
				OnChange(func() {
					s.Err, s.MentionHidden, s.MentionSel = "", false, 0
					a.bump()
				}).
				OnSubmit(func() {
					a.addDraftTask(s, cfg())
					a.bump()
				})
			in.Key("tasks-draft").Style(style.Grow(1), style.MinWidth(0), style.FontSize(13)).Label("New task")
			ui.Watch(pane.Live(rev, func() bool { return s.Focus && a.tab() == t }), func(want, _ bool) {
				if want {
					s.Focus = false
					in.Focus()
				}
			})
			dir := ui.ButtonBase().Key("tasks-dir").Style(style.Padding(3, 7), style.Radius(7), style.Gap(5), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Shrink(1), style.MinWidth(0), style.MaxWidth(200),
				style.Hover(style.Background(k.hover))).Role(ui.RoleButton).
				Label(pane.Live(rev, func() string { return "Folder new tasks work in: " + s.Dir })).
				Tooltip(pane.Live(rev, func() string { return "New tasks work in " + s.Dir + "; click to change" }))
			dir.Children(func() {
				ui.Icon(icon("folder-open")).Style(style.Width(13), style.Height(13), style.TextColor(k.iconMuted), style.NoShrink(true))
				ui.Text(pane.Live(rev, func() string { return filepath.Base(s.Dir) })).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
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
			toolButton(k, "arrow-up", "Add the task (Enter)", &accent, pane.Bool(rev, func() bool { return strings.TrimSpace(s.Draft) == "" }), func() {
				a.addDraftTask(s, cfg())
				a.bump()
			}).Key("tasks-send")
		})
		mention := a.mentionInput(in, s, cfg)
		a.mentionList(k, in, s, mention)
		a.assignChips(k, in, s, cfg)
		errText := pane.Live(rev, func() string { return s.Err })
		ui.Show(func() bool { return errText() != "" }, func() {
			ui.Text(errText).Style(style.FontSize(11), style.TextColor(k.attention), style.Padding(0, 4))
		})
	})
}

func (a *App) tasksEmpty(k *colors, cfg team.Config) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(18, 18), style.Gap(12), style.Radius(10), style.Background(k.hover)).Children(func() {
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Icon(icon("users")).Style(style.Width(16), style.Height(16), style.TextColor(k.accent))
			ui.Text("Give your AI team work").Style(style.FontSize(14), style.FontWeight(700), style.TextColor(k.text))
		})
		steps := []string{
			"Start a task with a role to choose who takes it: " + roleList(cfg) + ". Without one, the planner takes it.",
			"Ask the planner for a big job, such as “@planner upgrade the outdated dependencies of every repo here”. It adds a task per repo.",
			fmt.Sprintf("Up to %d tasks run at once, one at a time per repository, each on its own branch. Finished work goes to review; nothing is pushed.", a.team.Config().Workers),
			"Tasks keep running while the window is closed, as long as Larik Desktop runs in the menu bar.",
		}
		for i, l := range steps {
			ui.Row().Style(style.Width(style.Fill), style.Gap(9)).Children(func() {
				ui.Text(fmt.Sprint(i+1)).Style(style.FontSize(11), style.FontWeight(700), style.TextColor(k.accent), style.Width(12), style.NoShrink(true))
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
	ui.Column().Style(style.Width(style.Fill), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder), style.Overflow(style.Clip)).Children(func() {
		head := ui.ButtonBase().Key("head").Style(style.Width(style.Fill), style.Padding(8, 12), style.Gap(8), style.Align(style.Center), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
			Label(stateLabel(state) + " section")
		head.Children(func() {
			chevron := "chevron-down"
			if folded {
				chevron = "chevron-right"
			}
			ui.Icon(icon(chevron)).Style(style.Width(13), style.Height(13), style.TextColor(k.iconMuted), style.NoShrink(true))
			ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(a.stateColor(k, state)), style.NoShrink(true))
			ui.Text(stateLabel(state)).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.text))
			ui.Text(fmt.Sprint(len(group))).Style(style.FontSize(11.5), style.TextColor(k.textFaint))
		})
		head.OnClick(func() {
			s.Folded[string(state)] = !folded
			a.bump()
		})
		if folded {
			return
		}
		for _, task := range group {
			ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(k.cardBorder))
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
						ui.Text(fmt.Sprintf("#%d", task.ID)).Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.NoShrink(true))
						ui.Text(task.Title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
						pill("@"+task.Role, k.accent)
					})
					a.taskMeta(k, task)
				})
			})
			head.OnClick(func() {
				if open {
					s.Open = 0
				} else {
					s.Open = task.ID
				}
				a.bump()
			})
			a.taskActions(k, p, task)
		})
		a.taskQueueReason(k, task)
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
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
				ui.Icon(icon(glyph)).Style(style.Width(11), style.Height(11), style.TextColor(k.textFaint), style.NoShrink(true))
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
			ui.Text(strings.Join(extra, " · ")).Style(style.FontSize(11), style.TextColor(k.textFaint), style.SingleLine(true), style.NoShrink(true))
		}
	})
}

// runningFor says how long a task has run, as "for 1h 5m".
func runningFor(d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.TaskJustStarted()
	case d < time.Hour:
		return locales.TaskRunningMinutes(int(d.Minutes()))
	}
	return locales.TaskRunningHours(int(d.Hours()), int(d.Minutes())%60)
}

func (a *App) taskActions(k *colors, p *Pane, task team.Task) {
	green, red := style.Hex("#34c759"), style.Hex("#ff453a")
	ui.Row().Style(style.Gap(2), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		button := func(name, glyph, tip string, color *style.Color, fn func()) {
			toolButton(k, glyph, tip, color, nil, func() {
				fn()
				a.bump()
			}).Key(name)
		}
		do := func(action, glyph, tip string, color *style.Color) {
			button(action, glyph, tip, color, func() {
				if _, err := a.team.Do(task.ID, action, ""); err != nil {
					a.err = err.Error()
				}
			})
		}
		switch task.State {
		case team.Open:
			if p.tasksState() != nil {
				button("edit", "pencil", "Edit: change its title, instructions, role or folder", nil, func() {
					if s := p.tasksState(); s != nil {
						startTaskEdit(s, task)
						if neverStarted(task) {
							a.loadTaskEditRoles(s)
						}
					}
				})
			}
		case team.Review:
			do("approve", "check", "Approve: the work is ready; its branch stays for you to merge", &green)
		case team.NeedsYou, team.Failed, team.Canceled:
			do("retry", "rotate-ccw", "Retry: run it again", nil)
		}
		if a.team.Live(task) && !a.isRemote() {
			button("terminal", "square-terminal", "Show its agent's terminal beside the board", nil, func() {
				sid, dir := task.SID, task.Dir
				a.later(func() { a.openTaskSession(p, sid, dir) })
			})
		}
		if !task.State.Finished() && task.State != team.Review {
			do("cancel", "x", "Cancel: stop it and end its agent", &red)
		}
		if task.State.Finished() || task.State == team.Review {
			button("remove", "trash-2", "Remove it from the board; its branch stays", nil, func() { a.team.Remove(task.ID) })
		}
	})
}

// taskDetails shows what a task was asked, what it did and what happened
// to it, and lets the user send work in review back.
func (a *App) taskDetails(k *colors, s *tasksplugin.State, cfg team.Config, task team.Task) {
	rev := a.revision()
	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Gap(8), style.Radius(8), style.Background(k.hover)).Children(func() {
		field := func(label, value string, faint bool) {
			if strings.TrimSpace(value) == "" {
				return
			}
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
				ui.Text(label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.textFaint), style.Width(64), style.NoShrink(true))
				color, size := k.textMuted, float32(11.5)
				if faint {
					color, size = k.textFaint, 11
				}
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
				send := func() {
					if strings.TrimSpace(s.Notes) == "" {
						return
					}
					if _, err := a.team.Do(task.ID, "reopen", s.Notes); err != nil {
						s.Err = err.Error()
					} else {
						s.Notes = ""
					}
					a.bump()
				}
				ui.TextInput(pane.Ptr(rev, &s.Notes)).
					Placeholder("What should change? Sends it back to @"+task.Role).OnSubmit(send).Key("notes").Style(style.Grow(1), style.MinWidth(0)).
					Label("Review notes")
				toolButton(k, "undo-2", "Send it back with these notes", nil, pane.Bool(rev, func() bool { return strings.TrimSpace(s.Notes) == "" }), send).Key("send-back")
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
	rev := a.revision()
	label := func(text string) {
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
			ui.Text(fmt.Sprintf("No longer queued: it is %s now, so it can't be edited.", strings.ToLower(stateLabel(task.State)))).
				Style(style.FontSize(11.5), style.TextColor(k.attention))
		}
		row("Title", func() {
			ui.TextInput(pane.Ptr(rev, &s.EditTitle)).Placeholder("What to do, in a line").Key("edit-title").Style(style.Grow(1), style.MinWidth(0)).Label("Task title")
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Start)).Children(func() {
			label("Asked")
			ui.TextArea(pane.Ptr(rev, &s.EditText)).
				Placeholder("What the agent is told to do").Key("edit-text").Style(style.Grow(1), style.MinWidth(0), style.Height(120)).Label("Task instructions")
		})
		if neverStarted(task) {
			// The roles come from the folder's team, looked up as the
			// folder changes: they are made anew as they come.
			type roleChoice struct {
				roles, role, err string
				loading          bool
			}
			choice := pane.Live(rev, func() roleChoice {
				return roleChoice{strings.Join(s.EditRoles, " "), s.EditRole, s.EditRolesErr, s.EditRolesLoading}
			})
			row("Role", func() {
				ui.DynamicOn(choice, func(roleChoice) {
					ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(5), style.Wrap(true)).Children(func() {
						if s.EditRolesLoading {
							pane.Spinner(12)
							ui.Text(locales.TaskRolesLoading).Style(style.FontSize(11.5), style.TextColor(k.textMuted))
						}
						for _, h := range s.EditRoles {
							on := s.EditRole == h
							look, col := style.Hover(style.Background(k.hover)), k.textMuted
							if on {
								look, col = style.Background(k.accent.Alpha(0.18)), k.accent
							}
							b := ui.Box().Key("edit-role-"+h).Style(style.Padding(2, 8), style.Radius(9), style.Cursor(style.CursorPointer), look).Role(ui.RoleButton).Label("Role @" + h).
								Selected(on)
							b.Children(func() {
								ui.Text("@"+h).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(col), style.SingleLine(true))
							})
							b.OnClick(func() {
								s.EditRole, s.EditErr = h, ""
								a.bump()
							})
						}
					})
				})
			})
			row("Folder", func() {
				ui.TextInput(pane.Ptr(rev, &s.EditDir)).
					Placeholder("A folder; a relative one is inside "+shortDir(s.Dir)).
					OnChange(func() {
						s.EditErr = ""
						a.loadTaskEditRoles(s)
						a.bump()
					}).Key("edit-dir").Style(style.Grow(1), style.MinWidth(0)).Label("Task folder")
			})
			roleNote := pane.Live(rev, func() string {
				switch {
				case s.EditRolesErr != "":
					return s.EditRolesErr
				case !s.EditRolesLoading && !slices.Contains(s.EditRoles, s.EditRole):
					return "Choose a role from this folder's team; @" + s.EditRole + " is not available here."
				}
				return ""
			})
			ui.Show(func() bool { return roleNote() != "" }, func() {
				ui.Text(roleNote).Style(style.FontSize(11.5), style.TextColor(k.attention))
			})
		} else {
			row("Role", func() {
				ui.Text("@"+task.Role).Style(style.FontSize(11.5), style.TextColor(k.textMuted))
			})
			row("Folder", func() {
				ui.Text(task.Dir).Style(style.FontSize(11.5), style.TextColor(k.textMuted), style.Grow(1), style.MinWidth(0)).Selectable()
			})
			ui.Text("Role and folder are locked: the task already has a branch or a run.").Style(style.FontSize(11), style.TextColor(k.textFaint))
		}
		editErr := pane.Live(rev, func() string { return s.EditErr })
		ui.Show(func() bool { return editErr() != "" }, func() {
			ui.Text(editErr).Style(style.FontSize(11.5), style.TextColor(k.attention))
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Justify(style.End)).Children(func() {
			ui.Button("Cancel").Key("edit-cancel").Label("Cancel editing").OnClick(func() {
				clearTaskEdit(s)
				a.bump()
			})
			ui.Button("Save").Key("edit-save").Label("Save the task").OnClick(func() {
				a.saveTaskEdit(s, task)
				a.bump()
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
	rev := a.revision()
	ui.Row().Key("tasks-layout").Style(style.Gap(2), style.Padding(2), style.Radius(8), style.Background(k.hover), style.NoShrink(true)).Role(ui.RoleGroup).Label("Board layout").Children(func() {
		option := func(kanban bool, glyph, tip string) {
			on := pane.Bool(rev, func() bool { return prefs.TaskBoardKanban == kanban })
			b := ui.Box().Key(glyph).Style(style.Width(26), style.Height(22), style.Align(style.Center), style.Justify(style.Center), style.Radius(6), style.Cursor(style.CursorPointer),
				style.Dynamic(func() style.Attr {
					if on() {
						return style.Background(k.tabActive)
					}
					return style.Hover(style.Background(k.hover))
				})).Role(ui.RoleButton).Label(tip).Tooltip(tip).
				Selected(on)
			b.Children(func() {
				ui.Icon(icon(glyph)).Style(style.Width(14), style.Height(14), style.TextColor(func() style.Color {
					if on() {
						return k.text
					}
					return k.iconMuted
				}))
			})
			b.OnClick(func() {
				if !on() {
					prefs.TaskBoardKanban = kanban
					a.savePreferences()
					a.bump()
				}
			})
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
	width := pane.Live(a.revision(), func() float32 {
		return max((p.bounds.W-inset-2*tasksPad-(n-1)*kanbanGap)/n, kanbanMinWidth)
	})
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Key("tasks-kanban").Children(func() {
		ui.Row().Style(style.Height(style.Fill), style.Padding(2, tasksPad, tasksPad, tasksPad), style.Gap(kanbanGap), style.Align(style.Stretch)).Children(func() {
			for _, col := range kanbanColumns {
				var group []team.Task
				for _, task := range tasks {
					if slices.Contains(col.states, task.State) {
						group = append(group, task)
					}
				}
				a.kanbanColumn(k, p, s, cfg, col, group, width)
			}
		})
	})
}

func (a *App) kanbanColumn(k *colors, p *Pane, s *tasksplugin.State, cfg team.Config, col kanbanColumn, group []team.Task, width func() float32) {
	ui.Column().Style(style.Width(width), style.NoShrink(true), style.Height(style.Fill), style.MinHeight(0), style.Radius(10), style.Background(k.hover), style.BorderWidth(1), style.BorderColor(k.cardBorder), style.Overflow(style.Clip)).
		Label(col.label + " column").Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(9, 12, 7, 12), style.Gap(7), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.Background(a.stateColor(k, col.main)), style.NoShrink(true))
			ui.Text(col.label).Style(style.FontSize(12), style.FontWeight(650), style.TextColor(k.text))
			ui.Text(fmt.Sprint(len(group))).Style(style.FontSize(11.5), style.TextColor(k.textFaint))
		})
		ui.ScrollView().Key("cards").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 8, 8, 8), style.Gap(8)).Children(func() {
				if len(group) == 0 {
					ui.Text("No tasks").Style(style.FontSize(11.5), style.TextColor(k.textFaint), style.Padding(6, 4))
				}
				for _, task := range group {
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
	ui.Column().Style(style.Width(style.Fill), style.Padding(8, 8, 9, 10), style.Gap(5), style.Radius(8), style.Background(k.tabActive), style.BorderWidth(1), style.BorderColor(k.cardBorder)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(fmt.Sprintf("#%d", task.ID)).Style(style.FontSize(11), style.TextColor(k.textFaint), style.NoShrink(true))
			pill("@"+task.Role, k.accent)
			ui.Spacer()
			a.taskActions(k, p, task)
		})
		head := ui.ButtonBase().Key("title").Style(style.Width(style.Fill), style.Justify(style.Start), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).
			Label(fmt.Sprintf("Task %d: %s. Show details", task.ID, task.Title))
		head.Children(func() {
			ui.Text(task.Title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.text), style.MaxLines(3), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		})
		head.OnClick(func() {
			if open {
				s.Open = 0
			} else {
				s.Open = task.ID
			}
			a.bump()
		})
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.MinWidth(0)).Children(func() {
			if task.State != col.main {
				// The column holds more than one state: say which.
				pill(stateLabel(task.State), a.stateColor(k, task.State))
			}
			a.taskMeta(k, task)
		})
		a.taskQueueReason(k, task)
		if note := taskNote(task); note != "" {
			color := k.textMuted
			if task.State == team.NeedsYou || task.State == team.Failed || !task.Settled && task.Prev != "" && !task.State.Active() {
				color = k.attention
			}
			ui.Text(note).Style(style.FontSize(11.5), style.TextColor(color), style.MaxLines(3), style.Ellipsis("…"))
		}
		if open {
			a.taskDetails(k, s, cfg, task)
		}
	})
}

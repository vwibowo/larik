package desktop

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/team"
)

// Workspaces: boards of the AI team, one for each project folder the user
// makes one for. They live in the board file, not in the window, so
// closing the tab of one only stops showing it; the sidebar lists them
// all, and one goes only when the user deletes it there.

func (a *App) workspaces() []team.Workspace {
	if a.team == nil {
		return nil
	}
	return a.team.Board().Workspaces()
}

func (a *App) workspace(id int) (team.Workspace, bool) {
	if a.team == nil || id == 0 {
		return team.Workspace{}, false
	}
	return a.team.Board().Workspace(id)
}

// within tells that dir is root or inside it, as written or once links
// are followed.
func within(root, dir string) bool {
	inside := func(root, dir string) bool {
		rel, err := filepath.Rel(root, dir)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if inside(root, dir) {
		return true
	}
	r, err1 := filepath.EvalSymlinks(root)
	d, err2 := filepath.EvalSymlinks(dir)
	return err1 == nil && err2 == nil && inside(r, d)
}

// workspaceFor is the workspace of a folder: of those whose folder holds
// it, the one with the deepest folder, the latest made of equals.
func (a *App) workspaceFor(dir string) (team.Workspace, bool) {
	var best team.Workspace
	found := false
	if dir == "" {
		return best, false
	}
	for _, w := range a.workspaces() {
		if within(w.Dir, dir) && (!found || len(w.Dir) >= len(best.Dir)) {
			best, found = w, true
		}
	}
	return best, found
}

// workspaceTasks is the tasks of workspace id.
func (a *App) workspaceTasks(id int) []team.Task {
	if a.team == nil {
		return nil
	}
	tasks := a.team.Snapshot()
	return slices.DeleteFunc(tasks, func(t team.Task) bool { return t.Workspace != id })
}

// workspaceWork is what the team has to do in workspace id.
func (a *App) workspaceWork(id int) teamWork {
	var w teamWork
	paused := a.team != nil && a.team.Config().Paused
	for _, t := range a.workspaceTasks(id) {
		switch t.State {
		case team.Running, team.Starting:
			w.running++
		case team.NeedsYou:
			w.waiting++
		case team.Open:
			if !paused {
				w.queued++
			}
		}
	}
	return w
}

// workspaceBoards are the Task Board panes that show workspace id.
func (a *App) workspaceBoards(id int) []*Pane {
	var out []*Pane
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if s := p.tasksState(); s != nil && s.Workspace == id && !p.closed {
				out = append(out, p)
			}
		}
	}
	return out
}

// openWorkspace is the Workspace button: the board of the folder in view,
// or, for a folder with none, a new workspace once the user picks its
// folder.
func (a *App) openWorkspace() {
	if a.isRemote() {
		a.err = "The AI team works on " + thisMachine() + "; switch the window to it to open the Workspace."
		return
	}
	if w, ok := a.workspaceFor(a.currentDir()); ok {
		a.openWorkspaceID(w.ID)
		return
	}
	a.newWorkspace()
}

// newWorkspace asks for a project folder and makes a workspace for it.
func (a *App) newWorkspace() {
	if a.isRemote() {
		a.err = "The AI team works on " + thisMachine() + "; switch the window to it to make a Workspace."
		return
	}
	a.chooseFolder("Choose the project folder of the new Workspace", a.currentDir(), func(dir string) {
		if st, err := os.Stat(dir); err != nil || !st.IsDir() {
			return
		}
		a.createWorkspace(dir)
	})
}

func (a *App) createWorkspace(dir string) {
	if a.team == nil {
		a.err = a.teamUnavailable()
		return
	}
	w, err := a.team.Board().AddWorkspace("", dir)
	if err != nil {
		a.err = err.Error()
		return
	}
	a.openWorkspaceID(w.ID)
}

// openWorkspaceID shows the board of workspace id: the tab that shows it,
// or a new one.
func (a *App) openWorkspaceID(id int) {
	if a.isRemote() {
		a.err = "The AI team works on " + thisMachine() + "; switch the window to it to open the Workspace."
		return
	}
	w, ok := a.workspace(id)
	if !ok {
		return
	}
	var p *Pane
	if boards := a.workspaceBoards(id); len(boards) > 0 {
		p = boards[0]
	} else {
		t := a.newTab(w.Dir)
		t.Name = w.Name
		p = t.Focus
		a.startTasksIn(p, w, w.Dir)
	}
	t := p.Tab
	a.selectTab(slices.Index(a.tabs, t))
	t.setFocus(p)
	if s := p.tasksState(); s != nil {
		s.Focus = true
	}
	a.focusReq = p
	a.changed()
}

// renameWorkspace names a workspace anew, and the tabs named after it.
func (a *App) renameWorkspace(id int, name string) {
	old, ok := a.workspace(id)
	if !ok {
		return
	}
	w, err := a.team.Board().RenameWorkspace(id, name)
	if err != nil {
		a.err = err.Error()
		return
	}
	for _, p := range a.workspaceBoards(id) {
		if p.Tab != nil && (p.Tab.Name == old.Name || p.Tab.Name == "Workspace") {
			p.Tab.Name = w.Name
		}
	}
	a.changed()
}

// askDeleteWorkspace asks before deleting a workspace. Tests replace it.
var askDeleteWorkspace = func(a *App, w team.Workspace, tasks int, work teamWork, then func(ok bool)) {
	detail := "Its board goes"
	switch tasks {
	case 0:
		detail += "; it has no tasks."
	case 1:
		detail += ", with its task."
	default:
		detail += fmt.Sprintf(", with its %d tasks.", tasks)
	}
	if work.any() {
		detail += " " + work.String() + ": they stop now."
	}
	detail += " Branches the team made stay in your repositories, and the folder stays as it is."
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning,
			Title: "Delete Workspace", Message: "Delete the Workspace “" + w.Name + "”?", Detail: detail,
			Buttons: []string{"Delete", "Cancel"}, DefaultButton: 1, CancelButton: 1})
		a.onMain(func() { then(err == nil && res.Button == 0) })
	}()
}

// confirmDeleteWorkspace deletes a workspace once the user says so.
func (a *App) confirmDeleteWorkspace(id int) {
	w, ok := a.workspace(id)
	if !ok || a.confirming {
		return
	}
	a.confirming = true
	askDeleteWorkspace(a, w, len(a.workspaceTasks(id)), a.workspaceWork(id), func(ok bool) {
		a.confirming = false
		if ok {
			a.deleteWorkspace(id)
		}
		a.changed()
	})
}

// deleteWorkspace takes a workspace away: its agents end, its tasks leave
// the board, and the panes that showed it close.
func (a *App) deleteWorkspace(id int) {
	if a.team == nil {
		return
	}
	if err := a.team.DeleteWorkspace(id); err != nil {
		a.err = err.Error()
		return
	}
	for _, p := range a.workspaceBoards(id) {
		a.closePane(p, closeExit)
	}
	if a.renamingWorkspace == id {
		a.renamingWorkspace = 0
	}
	a.changed()
}

// workspaceSummary is the line under a workspace in the sidebar: what its
// team does, or its folder when it does nothing.
func (a *App) workspaceSummary(w team.Workspace, tasks []team.Task) string {
	n := map[team.State]int{}
	for _, t := range tasks {
		n[t.State]++
	}
	var parts []string
	add := func(k int, what string) {
		if k > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", k, what))
		}
	}
	add(n[team.NeedsYou], "need you")
	add(n[team.Running]+n[team.Starting], "running")
	add(n[team.Open], "queued")
	add(n[team.Review], "in review")
	add(n[team.Failed], "failed")
	if len(parts) == 0 {
		return shortDir(w.Dir)
	}
	return strings.Join(parts, " · ")
}

// workspacesSection lists the workspaces in the sidebar, and a row to make
// one. The team works on this computer, so it shows there only.
func (a *App) workspacesSection(k *colors, query string, targets map[string]sidebarTarget) {
	if a.team == nil || a.isRemote() {
		return
	}
	all := a.workspaces()
	var shown []team.Workspace
	for _, w := range all {
		if sidebarMatches(w.Name, w.Dir, query) {
			shown = append(shown, w)
		}
	}
	if query != "" && len(shown) == 0 {
		return
	}
	title := "Workspaces"
	if n := a.teamNeedsYou(); n > 0 {
		title = fmt.Sprintf("Workspaces · %d need you", n)
	}
	open := a.sidebarSection("workspaces")
	ui.SidebarSection(title, open, func() {
		for _, w := range shown {
			a.workspaceItem(k, w, targets)
		}
		if query == "" {
			id := "ws:new"
			targets[id] = sidebarTarget{jump: a.newWorkspace}
			// TODO(mygo 1.0): .TextColor(k.textMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			item := ui.SidebarItem(id, nil, "New Workspace…").Style(style.Height(30), style.MinWidth(0), style.PaddingStart(36), style.TextColor(k.textMuted)).Tooltip("Make a Workspace for a project folder: a task board of its own for the AI team")
			item.Children(func() {
				// TODO(mygo 1.0): .TextColor(k.iconMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon("plus")).Style(style.Position(style.Absolute), style.InsetStart(12), style.Top(8), style.Width(14), style.Height(14), style.TextColor(k.iconMuted))
			})
		}
	})
}

func (a *App) workspaceItem(k *colors, w team.Workspace, targets map[string]sidebarTarget) {
	id := fmt.Sprintf("ws:%d", w.ID)
	wid := w.ID
	targets[id] = sidebarTarget{jump: func() { a.openWorkspaceID(wid) }}
	tasks := a.workspaceTasks(w.ID)
	needs := 0
	for _, t := range tasks {
		if t.State == team.NeedsYou {
			needs++
		}
	}
	shown := false
	if t := a.tab(); t != nil && t.Focus != nil {
		if s := t.Focus.tasksState(); s != nil && s.Workspace == w.ID {
			shown = true
		}
	}
	busy := false
	for _, t := range tasks {
		if t.State == team.Running || t.State == team.Starting {
			busy = true
		}
	}
	tip := w.Name + "  " + shortDir(w.Dir)
	title, summary := w.Name, a.workspaceSummary(w, tasks)
	if a.renamingWorkspace == w.ID {
		// The field takes the row's place.
		title, summary = "", ""
	}
	item := twoLineItem(k, id, title, summary, "", tip, 36, func() {
		ui.Box().Style(style.Position(style.Absolute), style.InsetStart(8), style.Top(8), style.Width(tileW+2), style.Height(tileH+4)).Draw(func(p *ui.Painter, r ui.Rect) {
			drawTile(p, k, ui.Rect{X: r.X + 1, Y: r.Y + 2, W: tileW, H: tileH}, boardProgram, true)
		})
		if busy && needs == 0 {
			ui.Box().Style(style.Position(style.Absolute), style.InsetStart(8+tileW-3), style.Top(6), style.Width(8), style.Height(8)).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Border(r, k.busy, 1.6, 4)
			})
		}
		if needs > 0 {
			attentionMark(k, needs, 10)
		}
		if a.renamingWorkspace == w.ID {
			a.workspaceRenameField(w)
		}
	})
	if shown {
		// TODO(mygo 1.0): .FontWeight is an attribute now: put s.FontWeight(…) in the element's Style, given a signal or a function of the state
		item.FontWeight(600)
	}
	item.ContextMenu(func(m *ui.Menu) {
		m.Item("Open").OnClick(func() {
			a.openWorkspaceID(wid)
		})
		// TODO(mygo 1.0): this handler changes a.renamingWorkspace, a.workspaceRenameText, a.workspaceRenameFocus, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		m.Item("Rename…").OnClick(func() {
			a.renamingWorkspace, a.workspaceRenameText, a.workspaceRenameFocus = wid, w.Name, false
		})
		m.Separator()
		m.Item("Delete Workspace…").OnClick(func() {
			a.laterService(func() { a.confirmDeleteWorkspace(wid) })
		})
	})
}

// workspaceRenameField edits a workspace's name over its row, as the tab
// strip renames a tab: Enter or moving away keeps it, Escape goes back.
func (a *App) workspaceRenameField(w team.Workspace) {
	// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep a.workspaceRenameText in a *ui.Signal and pass it
	in := compactField(ui.TextInput(&a.workspaceRenameText).Placeholder(filepath.Base(w.Dir)).Key("ws-rename").
		Style(style.Position(style.Absolute), style.InsetStart(32), style.Right(6), style.Top(8))).AutoFocus().Label("Workspace name")
	done := func(keep bool) {
		if keep {
			a.renameWorkspace(w.ID, a.workspaceRenameText)
		}
		a.renamingWorkspace, a.workspaceRenameFocus = 0, false
	}
	// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	switch {
	case in.Shortcut(0, ui.KeyEscape):
		done(false)
	case in.Submitted():
		done(true)
	case in.Focused():
		a.workspaceRenameFocus = true
	case a.workspaceRenameFocus:
		done(true)
	}
}

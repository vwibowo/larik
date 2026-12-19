package desktop

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rex"
	"larik/internal/desktop/team"
)

// The Workspace's AI team: a task board whose dispatcher runs in the
// Desktop process, window or not, and starts each task's agent in a
// session of this computer's session server. The window shows the board
// in a Task Board pane and a worker's session in a terminal pane on
// demand.

// teamGlobal is the team of Settings, as the dispatcher's goroutine reads
// it: prefs belongs to the main thread.
var teamGlobal atomic.Pointer[team.Config]

// publishTeam makes the team of Settings the dispatcher's, when it is
// valid; an invalid one, half typed, leaves the last good one in force.
func publishTeam() {
	c := team.DefaultConfig()
	if prefs.Team != nil {
		c = *prefs.Team
		c.Roles = slices.Clone(c.Roles)
	}
	if c.Validate() != nil {
		if teamGlobal.Load() == nil {
			d := team.DefaultConfig()
			teamGlobal.Store(&d)
		}
		return
	}
	teamGlobal.Store(&c)
}

func globalTeam() team.Config {
	if c := teamGlobal.Load(); c != nil {
		return *c
	}
	return team.DefaultConfig()
}

// teamFor is the team of a folder: its project's .larik/workspace.json,
// over the team of Settings.
func teamFor(dir string) team.Config {
	base := globalTeam()
	if dir == "" {
		return base
	}
	if path := team.FindProjectFile(dir); path != "" {
		if c, err := team.ReadProjectFile(path, base); err == nil {
			return c
		}
	}
	return base
}

// editTeam is the team Settings edits, made from the default on first use.
func editTeam() *team.Config {
	if prefs.Team == nil {
		c := team.DefaultConfig()
		prefs.Team = &c
	}
	return prefs.Team
}

// teamControl is the command line a worker's agent uses for the board.
func teamControl() string {
	exe, err := os.Executable()
	if err != nil {
		return "larik desktop control --agent team"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return shellQuote(exe) + " desktop control --agent team"
}

// startTeam opens the board and starts its dispatcher, which runs as long
// as Desktop does.
func (a *App) startTeam() {
	board, err := team.OpenBoard(filepath.Join(rex.Dir(), "team", "board.json"))
	if err != nil {
		log.Printf("task board: %v", err)
	}
	a.team = team.NewDispatcher(team.Options{Board: board, Config: teamFor, Control: teamControl(),
		OnChange: func() { a.onMain(a.teamChanged) }})
	go a.team.Run(2*time.Second, nil)
}

// teamRunner starts workers in a session server.
type teamRunner struct{ client *rex.Client }

func (r teamRunner) Start(w team.WorkerSpec) (string, error) {
	env := append(os.Environ(), w.Env...)
	info, err := r.client.Create(rex.CreateOptions{Command: runCommand(w.Run), Dir: w.Dir, Env: env, Cols: 120, Rows: 32})
	return info.ID, err
}

func (r teamRunner) Sessions() ([]team.Session, error) {
	infos, err := r.client.List()
	if err != nil {
		return nil, err
	}
	out := make([]team.Session, 0, len(infos))
	for _, in := range infos {
		s := team.Session{ID: in.ID, Exited: in.Exited, ExitCode: in.ExitCode}
		for _, rec := range in.Status {
			s.Status = append(s.Status, team.Status{ID: rec.ID, App: rec.App, State: string(rec.State),
				Kind: string(rec.Kind), Msg: rec.Msg, Updated: rec.Updated})
		}
		out = append(out, s)
	}
	return out, nil
}

func (r teamRunner) Kill(sid string) error { return r.client.Kill(sid) }

// teamConnected gives the dispatcher this computer's session server.
func (a *App) teamConnected(h *hostConn) {
	if a.team != nil && h.m.ID == localMachine && h.client != nil {
		a.team.SetRunner(teamRunner{h.client})
	}
}

// teamOwns tells a session of the board's, which the window leaves out of
// the tabs it makes for sessions no tab shows.
func (a *App) teamOwns(sid string) bool { return a.team != nil && a.team.Owns(sid) }

// teamWorking tells a session whose task is still at work: closing its
// pane only stops showing it.
func (a *App) teamWorking(sid string) bool {
	if a.team == nil || sid == "" || a.isRemote() {
		return false
	}
	for _, t := range a.team.Board().Snapshot() {
		if t.SID == sid {
			return t.State.Active()
		}
	}
	return false
}

// teamNeedsYou is how many of the board's tasks wait for the user.
func (a *App) teamNeedsYou() int {
	if a.team == nil {
		return 0
	}
	return a.team.Board().Counts()[team.NeedsYou]
}

// teamChanged follows the board on the main thread: it redraws, and keeps
// the computer awake while tasks run.
func (a *App) teamChanged() {
	a.keepAwake(a.team != nil && a.team.Busy())
	if a.win != nil {
		a.syncBadge()
		a.win.Invalidate()
	}
}

// keepAwake holds off idle sleep while on: a night of tasks shouldn't stop
// when the screen locks.
func (a *App) keepAwake(on bool) {
	if on == (a.awake != nil) {
		return
	}
	if !on {
		if a.awake.Process != nil {
			_ = a.awake.Process.Kill()
		}
		a.awake = nil
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		// -w ends it with Desktop, even if Desktop crashes.
		cmd = exec.Command("caffeinate", "-i", "-w", strconv.Itoa(os.Getpid()))
	case "linux":
		if _, err := exec.LookPath("systemd-inhibit"); err != nil {
			return
		}
		cmd = exec.Command("systemd-inhibit", "--what=idle:sleep", "--who=Larik Desktop", "--why=AI team tasks are running", "--mode=block", "sleep", "infinity")
	default:
		return
	}
	if err := cmd.Start(); err != nil {
		log.Printf("keep awake: %v", err)
		return
	}
	a.awake = cmd
	go func() { _ = cmd.Wait() }()
}

// workspaceTab is the tab that shows the Task Board, if one does.
func (a *App) workspaceTab() (*Tab, *Pane) {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if paneKind(p) == "tasks" {
				return t, p
			}
		}
	}
	return nil, nil
}

// openWorkspace shows the Workspace: the tab of the Task Board, or a new
// one with it.
func (a *App) openWorkspace() {
	if a.isRemote() {
		a.err = "The AI team works on " + thisMachine() + "; switch the window to it to open the Workspace."
		return
	}
	t, p := a.workspaceTab()
	if t == nil {
		t = a.newTab(a.currentDir())
		t.Name = "Workspace"
		p = t.Focus
		a.startRegisteredPane(p, "tasks")
	}
	a.selectTab(slices.Index(a.tabs, t))
	t.setFocus(p)
	if s := p.tasksState(); s != nil {
		s.Focus = true
	}
	a.focusReq = p
	a.changed()
}

// openTaskSession shows a task's session in a terminal pane beside the
// board, or focuses the pane that already shows it.
func (a *App) openTaskSession(board *Pane, sid, dir string) {
	if sid == "" || board == nil || board.Tab == nil {
		return
	}
	t := board.Tab
	for _, p := range t.panes() {
		if p.SID == sid && !p.closed {
			t.setFocus(p)
			a.focusReq = p
			a.changed()
			return
		}
	}
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return
	}
	a.active = i
	// Workers stack in a column right of the board.
	var last *Pane
	for _, p := range t.panes() {
		if p.SID != "" && a.teamOwns(p.SID) {
			last = p
		}
	}
	vertical := last != nil
	if last != nil {
		t.setFocus(last)
	} else {
		t.setFocus(board)
	}
	a.split(vertical)
	p := t.Focus
	if p == nil || !p.empty {
		return
	}
	p.empty, p.SID, p.startDir = false, sid, dir
	p.info = rex.SessionInfo{ID: sid, Dir: dir}
	a.attach(p, 120, 32)
	p.statusSeeded = true
	a.focusReq = p
	a.changed()
}

// teamWork is what the AI team has to do.
type teamWork struct{ running, queued, waiting int }

func (w teamWork) any() bool { return w.running+w.queued+w.waiting > 0 }

// String writes "2 tasks are running, 3 are queued and 1 needs you".
func (w teamWork) String() string {
	var parts []string
	add := func(n int, one, many string) {
		if n == 0 {
			return
		}
		verb := many
		if n == 1 {
			verb = one
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, verb))
	}
	add(w.running, "is running", "are running")
	add(w.queued, "is queued", "are queued")
	add(w.waiting, "needs you", "need you")
	if len(parts) == 0 {
		return ""
	}
	first, rest, _ := strings.Cut(parts[0], " ")
	noun := "tasks"
	if first == "1" {
		noun = "task"
	}
	parts[0] = first + " " + noun + " " + rest
	return listNames(parts)
}

func (a *App) teamWork() teamWork {
	if a.team == nil {
		return teamWork{}
	}
	n := a.team.Board().Counts()
	w := teamWork{running: n[team.Running] + n[team.Starting], waiting: n[team.NeedsYou]}
	if !a.team.Config().Paused {
		w.queued = n[team.Open]
	}
	return w
}

// workspaceCloseQuestion asks before closing the Task Board while the team
// has work. The work goes on: only the board closes.
func workspaceCloseQuestion(w teamWork) closeQuestion {
	return closeQuestion{message: "Close the Workspace?", button: "Close",
		detail: w.String() + ". They keep going in the background; the Workspace button beside + opens the board again. " +
			"To stop them, pause the team or cancel tasks on the board."}
}

// askQuit asks before quitting while the AI team has work, and tells what
// the user chose: keep Desktop in the menu bar, quit, or neither. Tests
// replace it.
var askQuit = func(a *App, w teamWork, inTray bool, then func(choice string)) {
	buttons := []string{"Quit", "Cancel"}
	if inTray {
		buttons = []string{"Keep in Menu Bar", "Quit", "Cancel"}
	}
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Type: mygo.MessageWarning,
			Title: "Quit while the AI team works?", Message: "Quit Larik Desktop while the AI team works?",
			Detail:  w.String() + ". Agents already running go on in their sessions, but no task starts, and none is reviewed, until you open Larik Desktop again.",
			Buttons: buttons, DefaultButton: 0, CancelButton: len(buttons) - 1, CheckboxLabel: "Don't ask again"})
		choice := "cancel"
		if err == nil && res.Button < len(buttons)-1 {
			choice = map[string]string{"Keep in Menu Bar": "tray", "Quit": "quit"}[buttons[res.Button]]
			if res.CheckboxChecked {
				choice += "!"
			}
		}
		a.onMain(func() { then(choice) })
	}()
}

// confirmQuit holds a quit back while the AI team has work, to ask first.
// It tells whether the quit may go on now.
func (a *App) confirmQuit(e *mygo.QuitEvent) bool {
	if e == nil || e.SessionEnding || a.quitting || a.quitConfirmed || prefs.TeamNoConfirm || a.confirming {
		return true
	}
	w := a.teamWork()
	if !w.any() {
		return true
	}
	e.PreventDefault()
	a.confirming = true
	askQuit(a, w, trayOn() && a.tray != nil, func(choice string) {
		a.confirming = false
		if strings.HasSuffix(choice, "!") {
			prefs.TeamNoConfirm = true
			a.savePreferences()
			choice = strings.TrimSuffix(choice, "!")
		}
		switch choice {
		case "tray":
			if a.win != nil {
				a.win.Close()
			}
		case "quit":
			a.quitConfirmed = true
			mygo.App.Quit()
		}
	})
	return false
}

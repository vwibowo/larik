package desktop

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// How long `pane N wait` waits: a control connection lasts five minutes, so
// a longer wait is several calls, and an agent that loops on timedOut stays
// in charge of when to stop.
const (
	waitDefault  = 60 * time.Second
	waitMax      = 240 * time.Second
	waitInterval = 200 * time.Millisecond
)

// Things `pane N wait --until` can wait for, in the order they win when
// several hold at once: a program that waits for the user comes first.
var waitConditions = []string{"blocked", "done", "exit"}

const waitDefaultUntil = "blocked,done,exit"

// parseWaitUntil reads the comma-separated conditions of --until.
func parseWaitUntil(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		s = waitDefaultUntil
	}
	want := map[string]bool{}
	for _, name := range strings.Split(s, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" {
			continue
		}
		known := false
		for _, c := range waitConditions {
			known = known || c == name
		}
		if !known {
			return nil, fmt.Errorf("unknown --until condition %q (use %s)", name, strings.Join(waitConditions, ", "))
		}
		want[name] = true
	}
	var out []string
	for _, c := range waitConditions {
		if want[c] {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("--until names no condition")
	}
	return out, nil
}

// waitTimeout is the wait the request asks for, within the limits.
func waitTimeout(seconds int) (time.Duration, error) {
	switch {
	case seconds < 0:
		return 0, errors.New("--timeout must not be negative")
	case seconds == 0:
		return waitDefault, nil
	case time.Duration(seconds)*time.Second > waitMax:
		return 0, fmt.Errorf("--timeout is at most %d seconds; wait again for longer", int(waitMax/time.Second))
	}
	return time.Duration(seconds) * time.Second, nil
}

// sessionPoller reads a session's info from the server: found is false when
// the server no longer has it.
type sessionPoller func() (info rex.SessionInfo, found bool, err error)

// waitMatch says which condition holds for a session, and the record that
// made it hold. newerThan limits done to results reported after it.
func waitMatch(conds []string, in rex.SessionInfo, found bool, newerThan time.Time) (string, *rex.ProgramStatus) {
	for _, cond := range conds {
		switch cond {
		case "blocked":
			if r, ok := urgentStatus(filterStatus(in.Status, ps.Blocked)); ok {
				return cond, &r
			}
		case "done":
			var results []rex.ProgramStatus
			for _, r := range in.Status {
				if (r.State == ps.Done || r.State == ps.Error) && r.Updated.After(newerThan) {
					results = append(results, r)
				}
			}
			if r, ok := urgentStatus(results); ok {
				return cond, &r
			}
		case "exit":
			if !found || in.Exited {
				return cond, nil
			}
		}
	}
	return "", nil
}

func filterStatus(recs []rex.ProgramStatus, state ps.State) []rex.ProgramStatus {
	var out []rex.ProgramStatus
	for _, r := range recs {
		if r.State == state {
			out = append(out, r)
		}
	}
	return out
}

// waitSession polls until one of conds holds or the time is up. With fresh,
// a result that was already there when the wait began does not count.
func waitSession(paneID int, poll sessionPoller, conds []string, fresh bool, timeout, interval time.Duration) (map[string]any, error) {
	start := time.Now()
	var newerThan time.Time
	var last rex.SessionInfo
	for first := true; ; first = false {
		var in rex.SessionInfo
		var found bool
		var err error
		for try := 0; try < 3; try++ {
			if in, found, err = poll(); err == nil {
				break
			}
			time.Sleep(interval)
		}
		if err != nil {
			return nil, err
		}
		if found && !in.StatusTracked && !in.Exited {
			for _, c := range conds {
				if c != "exit" {
					return nil, errors.New("this Desktop's session server predates status reporting; quit Desktop with “Quit and End All Sessions”, then start it again")
				}
			}
		}
		if first && fresh {
			for _, r := range in.Status {
				if (r.State == ps.Done || r.State == ps.Error) && r.Updated.After(newerThan) {
					newerThan = r.Updated
				}
			}
		}
		last = in
		if matched, rec := waitMatch(conds, in, found, newerThan); matched != "" {
			return waitResult(paneID, matched, rec, in, !found, false, time.Since(start)), nil
		}
		if time.Since(start) >= timeout {
			return waitResult(paneID, "", nil, last, !found, true, time.Since(start)), nil
		}
		time.Sleep(interval)
	}
}

// waitResult is what a wait answers: what held, or that time ran out, and
// every record the pane has, so a caller sees the whole picture.
func waitResult(paneID int, matched string, rec *rex.ProgramStatus, in rex.SessionInfo, gone, timedOut bool, waited time.Duration) map[string]any {
	out := map[string]any{
		"pane": paneID, "matched": matched, "timedOut": timedOut,
		"exited": gone || in.Exited, "waitedMs": waited.Milliseconds(),
	}
	if matched == "exit" && !gone {
		out["exitCode"] = in.ExitCode
	}
	if rec == nil {
		rec2, ok := urgentStatus(in.Status)
		if ok {
			rec = &rec2
		}
	}
	if rec != nil {
		out["status"] = controlStatusOf(*rec)
	}
	statuses := make([]*controlledStatus, 0, len(in.Status))
	for _, r := range in.Status {
		statuses = append(statuses, controlStatusOf(r))
	}
	out["statuses"] = statuses
	return out
}

// handleControlWait answers `pane N wait` off the window's thread: it asks
// the window which session the pane has, then polls the session server,
// which always knows what the programs said, even for a pane out of sight.
func (a *App) handleControlWait(request controlRequest, win *mygo.Window) controlResponse {
	conds, err := parseWaitUntil(request.Until)
	if err != nil {
		return controlError(err)
	}
	timeout, err := waitTimeout(request.Timeout)
	if err != nil {
		return controlError(err)
	}
	type target struct {
		id     int
		sid    string
		client *rex.Client
		err    error
	}
	done := make(chan target, 1)
	win.Update(a.bumped(func() {
		p, err := a.controlPane(request.Pane)
		switch {
		case err != nil:
			done <- target{err: err}
		case p.terminalState() == nil || p.SID == "" || a.client == nil:
			done <- target{err: errors.New("pane is not a terminal")}
		default:
			done <- target{id: p.ID, sid: p.SID, client: a.client}
		}
	}))
	var t target
	select {
	case t = <-done:
	case <-time.After(10 * time.Second):
		return controlResponse{Error: "Larik Desktop window is not responding"}
	}
	if t.err != nil {
		return controlError(t.err)
	}
	poll := func() (rex.SessionInfo, bool, error) {
		infos, err := t.client.List()
		if err != nil {
			return rex.SessionInfo{}, false, err
		}
		for _, in := range infos {
			if in.ID == t.sid {
				return in, true, nil
			}
		}
		return rex.SessionInfo{}, false, nil
	}
	data, err := waitSession(t.id, poll, conds, request.New, timeout, waitInterval)
	if err != nil {
		return controlError(err)
	}
	return controlResponse{Data: data}
}

// controlStatusOf is a record as the control CLI shows it.
func controlStatusOf(r rex.ProgramStatus) *controlledStatus {
	return &controlledStatus{State: string(r.State), Kind: string(r.Kind), App: r.App, Title: r.Title, Msg: r.Msg}
}

// controlStatus answers `pane N status` from the window's own view of the
// pane, which follows the server within half a second.
func (a *App) controlStatus(request controlRequest) controlResponse {
	p, err := a.controlPane(request.Pane)
	if err != nil {
		return controlError(err)
	}
	if p.terminalState() == nil {
		return controlResponse{Error: "pane is not a terminal"}
	}
	statuses := make([]*controlledStatus, 0, len(p.statuses))
	for _, r := range p.statuses {
		statuses = append(statuses, controlStatusOf(r))
	}
	out := map[string]any{
		"pane": p.ID, "statuses": statuses, "attention": p.attention || p.blocked(),
		"program": p.info.Program, "shell": p.info.Idle, "exited": p.info.Exited, "dir": p.info.Dir,
	}
	if r, ok := p.agentStatus(); ok {
		out["status"] = controlStatusOf(r)
	}
	return controlResponse{Data: out}
}

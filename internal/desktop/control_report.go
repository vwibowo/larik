package desktop

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

// `pane open terminal --run CMD --report-to PANE` makes Desktop tell the
// agent in PANE when the new pane's program needs it, finishes or fails, by
// typing one line into that pane's input, so the supervisor doesn't have to
// poll with `wait`.
//
// Typing into another program is only safe where Desktop knows what the
// program is doing, so Desktop types only into a pane whose program reports
// its status (OSC 7501, as Larik does), and only while that program is idle
// or has finished a turn: never while it works, and never while it waits on
// a permission prompt, where a letter or a digit would answer it. The line is
// built from fixed words, the pane number and the enumerated state, never
// from text the worker chose, so a worker can't put its own words into the
// supervisor's prompt.

// reportQuiet is how long a supervisor's pane must have had no input before
// a report is typed, so that the line doesn't land in what a person is
// typing. reportHold is how long after typing Desktop waits for the
// supervisor's status to show it began working.
const (
	reportQuiet = 5 * time.Second
	reportHold  = 3 * time.Second
	maxInbox    = 20
)

// inboxItem is one thing a worker pane reported, ready to be typed.
type inboxItem struct {
	pane int
	text string // "pane 13 (claude) exited normally"
}

// paneIsTerminal tells a terminal pane; tests replace it, having no terminal.
var paneIsTerminal = func(p *Pane) bool { return p.terminalState() != nil }

// typeIntoPane types text into a terminal pane; tests replace it.
var typeIntoPane = func(p *Pane, text string) bool {
	t := p.terminal()
	if t == nil {
		return false
	}
	t.Send([]byte(text))
	return true
}

var exitStatusRe = regexp.MustCompile(`^exit status ([0-9]{1,3})$`)

// programToken is a worker's name for its program if it is a single short
// token, like claude or go-test: anything else is the worker's own prose or
// markup and is refused, not cleaned, so that no sentence a worker chose
// can reach the supervisor's prompt.
var programToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,19}$`)

// safeName is the name to type for a program: what the worker called itself
// if that is a token, else the name Desktop knows the foreground program by
// (spaces to dashes), else "program".
func safeName(name, fallback string) string {
	if programToken.MatchString(name) {
		return name
	}
	if fallback = strings.ReplaceAll(strings.TrimSpace(fallback), " ", "-"); programToken.MatchString(fallback) {
		return fallback
	}
	return "program"
}

// reportFragment says what a record means for the supervisor, in fixed
// words. It is empty for a state that is not news.
func reportFragment(p *Pane, rec rex.ProgramStatus) string {
	name := safeName(rec.App, programOf(p.info.Program).Name)
	who := fmt.Sprintf("pane %d (%s)", p.ID, name)
	if rec.ID == "run" {
		switch rec.State {
		case ps.Done:
			return who + " exited normally"
		case ps.Error:
			if m := exitStatusRe.FindStringSubmatch(rec.Msg); m != nil {
				return who + " exited with status " + m[1]
			}
			return who + " failed"
		}
		return ""
	}
	switch rec.State {
	case ps.Blocked:
		switch rec.Kind {
		case ps.Permission, ps.Question, ps.Auth:
			return who + " is waiting for you (" + string(rec.Kind) + ")"
		}
		return who + " is waiting for you"
	case ps.Done:
		return who + " finished"
	case ps.Error:
		return who + " hit an error"
	}
	return ""
}

// reportLine is the one line typed for a supervisor: plain ASCII, no quotes
// or shell characters beyond brackets, and the way to read the pane.
func reportLine(items []inboxItem) string {
	if len(items) == 0 {
		return ""
	}
	var parts []string
	for _, it := range items {
		parts = append(parts, it.text)
	}
	read := "larik desktop control pane <id> read --limit 60"
	if len(items) == 1 {
		read = "larik desktop control pane " + strconv.Itoa(items[0].pane) + " read --limit 60"
	}
	return "[Larik Desktop] " + strings.Join(parts, "; ") + ". Read it with: " + read
}

// reportTarget finds the pane a new worker reports to: a pane ID, or "self",
// the pane of the terminal the command runs in (its LARIK_DESKTOP_SESSION).
func (a *App) reportTarget(request controlRequest) (*Pane, error) {
	var sup *Pane
	if request.ReportTo == "self" {
		if request.Session == "" {
			return nil, errors.New("--report-to self needs a command run in a Larik Desktop terminal (LARIK_DESKTOP_SESSION is not set); pass a pane ID instead")
		}
		for _, t := range a.tabs {
			for _, p := range t.panes() {
				if p.SID == request.Session && !p.closed {
					sup = p
				}
			}
		}
		if sup == nil {
			return nil, errors.New("--report-to self: this terminal is not a pane of this Desktop window; pass a pane ID instead")
		}
	} else {
		id, err := strconv.Atoi(request.ReportTo)
		if err != nil || id <= 0 {
			return nil, errors.New("--report-to needs a pane ID or self")
		}
		if sup, err = a.controlPane(id); err != nil {
			return nil, err
		}
	}
	if !paneIsTerminal(sup) {
		return nil, errors.New("--report-to needs a terminal pane")
	}
	if len(sup.statuses) == 0 {
		return nil, errors.New("the pane to report to doesn't report its status (OSC 7501), so Desktop can't tell when it is safe to type into it; Larik does. Use `pane <id> wait` to supervise from an agent that doesn't")
	}
	return sup, nil
}

// queueReport notes, for the supervisor of a worker pane, what a record says.
func (a *App) queueReport(p *Pane, rec rex.ProgramStatus) {
	sup := p.reportTo
	if sup == nil || sup.closed || sup == p {
		return
	}
	text := reportFragment(p, rec)
	if text == "" {
		return
	}
	if rec.ID == "run" && (rec.State == ps.Done || rec.State == ps.Error) {
		p.reportedResult = true
	}
	sup.inbox = append(sup.inbox, inboxItem{pane: p.ID, text: text})
	if len(sup.inbox) > maxInbox {
		sup.inbox = sup.inbox[len(sup.inbox)-maxInbox:]
	}
}

// reportClosed notes that a worker's session ended, unless its result was
// already reported.
func (a *App) reportClosed(p *Pane) {
	sup := p.reportTo
	if sup == nil || sup.closed || p.reportedResult {
		return
	}
	name := safeName("", programOf(p.info.Program).Name)
	sup.inbox = append(sup.inbox, inboxItem{pane: p.ID, text: fmt.Sprintf("pane %d (%s) ended", p.ID, name)})
}

// safeToType tells that a supervisor can take a line now: a pane whose
// program reports that it is idle or has finished, that nobody is typing
// into.
func (a *App) safeToType(sup *Pane, now time.Time) bool {
	if sup.closed || sup.info.Exited || now.Before(sup.reportHold) {
		return false
	}
	rec, ok := sup.agentStatus()
	if !ok || (rec.State != ps.Idle && rec.State != ps.Done && rec.State != ps.Error) {
		return false
	}
	return sup.info.LastInput.IsZero() || now.Sub(sup.info.LastInput) >= reportQuiet
}

// flushReports types what workers reported into the supervisors that can
// take it.
func (a *App) flushReports() {
	now := time.Now()
	for _, t := range a.tabs {
		for _, sup := range t.panes() {
			if len(sup.inbox) == 0 {
				continue
			}
			if sup.closed {
				sup.inbox = nil
				continue
			}
			if !a.safeToType(sup, now) {
				continue
			}
			if typeIntoPane(sup, reportLine(sup.inbox)+"\r") {
				sup.inbox = nil
				sup.reportHold = now.Add(reportHold)
			}
		}
	}
}

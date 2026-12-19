package desktop

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// busyPrograms names the programs running in the panes other than their
// shells at the prompt, each once, in pane order.
func busyPrograms(panes []*Pane) []string {
	var names []string
	for _, p := range panes {
		if p.closed || p.SID == "" || p.terminalState() == nil || p.info.Exited || p.info.Idle {
			continue
		}
		name := p.info.Program
		if name == "" {
			name = "a program"
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// listNames writes "claude", "claude and npm" or "claude, npm and ssh".
func listNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// closeQuestion is what the dialog asks before closing panes in which
// programs run.
type closeQuestion struct {
	message, detail, button string
}

func closeQuestionFor(what string, names []string) closeQuestion {
	verb := "is"
	if len(names) > 1 {
		verb = "are"
	}
	q := closeQuestion{message: "Close " + what + "?", button: "Close"}
	q.detail = listNames(names) + " " + verb + " still running there and will be stopped."
	if d := undoCloseFor(); d > 0 {
		q.detail = fmt.Sprintf("%s %s still running there. Reopen Closed Pane (%s) brings it back, still running, for %s; then it stops.",
			listNames(names), verb, effectiveKeys(&cmdReopenClosed), undoCloseText(d))
	}
	return q
}

// undoCloseText writes the Undo Close time as Settings names it.
func undoCloseText(d time.Duration) string {
	s := int(d / undoCloseUnit)
	if s >= 60 && s%60 == 0 {
		if s == 60 {
			return "a minute"
		}
		return fmt.Sprintf("%d minutes", s/60)
	}
	return fmt.Sprintf("%d seconds", s)
}

// askClose shows the question, and calls then on the main thread with the
// answer and the "Don't ask again" box; tests replace it.
var askClose = func(a *App, q closeQuestion, then func(close, dontAsk bool)) {
	win := a.win
	if win == nil {
		then(true, false)
		return
	}
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: win, Type: mygo.MessageWarning, Title: q.message,
			Message: q.message, Detail: q.detail, Buttons: []string{q.button, "Cancel"}, DefaultButton: 0, CancelButton: 1,
			CheckboxLabel: "Don't ask again"})
		win.Update(func() {
			if a.win != win {
				return
			}
			then(err == nil && res.Button == 0, err == nil && res.Button == 0 && res.CheckboxChecked)
		})
	}()
}

// confirmClose runs close at once when nothing runs in the panes or the
// user turned the question off, and otherwise after asking. Closing the
// Task Board while the AI team has work asks first of all.
func (a *App) confirmClose(what string, panes []*Pane, close func()) {
	if a.confirming {
		return
	}
	work := a.teamWork()
	if work.any() && !prefs.TeamNoConfirm && slices.ContainsFunc(panes, func(p *Pane) bool { return p.tasksState() != nil }) {
		a.confirming = true
		askClose(a, workspaceCloseQuestion(work), func(ok, dontAsk bool) {
			a.confirming = false
			if dontAsk {
				prefs.TeamNoConfirm = true
				a.savePreferences()
			}
			if ok {
				a.confirmPrograms(what, panes, close)
			}
			a.changed()
		})
		return
	}
	a.confirmPrograms(what, panes, close)
}

// confirmPrograms asks before closing panes in which programs run. A
// worker of the AI team runs on when its pane closes, so it doesn't count.
func (a *App) confirmPrograms(what string, panes []*Pane, close func()) {
	panes = slices.DeleteFunc(slices.Clone(panes), func(p *Pane) bool { return a.teamOwns(p.SID) })
	names := busyPrograms(panes)
	if len(names) == 0 || prefs.CloseNoConfirm || a.confirming {
		if !a.confirming {
			close()
		}
		return
	}
	a.confirming = true
	askClose(a, closeQuestionFor(what, names), func(ok, dontAsk bool) {
		a.confirming = false
		if dontAsk {
			prefs.CloseNoConfirm = true
			a.savePreferences()
		}
		if ok {
			close()
		}
		a.changed()
	})
}

// requestClosePane closes a pane the user closes, asking first when a
// program runs in it.
func (a *App) requestClosePane(p *Pane) {
	if p == nil || p.closed {
		return
	}
	a.confirmClose("this pane", []*Pane{p}, func() {
		if !p.closed {
			a.closePane(p, closeUser)
		}
	})
}

// requestCloseTabs closes tabs the user closes, asking once for all of
// them when programs run in any.
func (a *App) requestCloseTabs(tabs []*Tab) {
	var panes []*Pane
	for _, t := range tabs {
		panes = append(panes, t.panes()...)
	}
	what := "this tab"
	if len(tabs) > 1 {
		what = fmt.Sprintf("%d tabs", len(tabs))
	} else if len(tabs) == 1 && tabs[0].Name != "" {
		what = "“" + tabs[0].Name + "”"
	}
	a.confirmClose(what, panes, func() {
		for _, t := range tabs {
			if slices.Contains(a.tabs, t) {
				a.closeTab(t, closeUser)
			}
		}
	})
}

// quitAndEndDetail says what ending this machine's sessions stops, the AI
// team's work included.
func quitAndEndDetail(w teamWork) string {
	d := "Their programs stop, and running agents are interrupted. Other machines keep their sessions."
	if w.running > 0 || w.waiting > 0 {
		d += " The AI team's running tasks are interrupted too: when Larik Desktop opens again, they count as failed and run again while they have attempts left."
	}
	return d
}

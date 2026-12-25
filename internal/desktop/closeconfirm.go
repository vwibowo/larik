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
	// noDontAsk hides the "Don't ask again" box, for questions about data
	// that would be lost.
	noDontAsk bool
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
			CheckboxLabel: map[bool]string{false: "Don't ask again"}[q.noDontAsk]})
		win.Update(a.bumped(func() {
			if a.win != win {
				return
			}
			then(err == nil && res.Button == 0, err == nil && res.Button == 0 && res.CheckboxChecked)
		}))
	}()
}

// confirmClose runs close at once when nothing runs in the panes or the
// user turned the question off, and otherwise after asking. A Task Board
// closes without a word: its Workspace, and the team's work, stay in the
// sidebar.
func (a *App) confirmClose(what string, panes []*Pane, close func()) {
	if a.confirming {
		return
	}
	a.confirmUnsavedEdits(panes, func() { a.confirmPrograms(what, panes, close) })
}

// unsavedDatabaseEdits counts the staged, uncommitted grid changes in panes.
func unsavedDatabaseEdits(panes []*Pane) int {
	n := 0
	for _, p := range panes {
		if d := p.databaseState(); d != nil && !p.closed {
			n += d.Edits.Count()
		}
	}
	return n
}

// unsavedEditsQuestion describes the database changes and file edits in
// panes that closing them would lose, or reports false when there are none.
func unsavedEditsQuestion(panes []*Pane, button string) (closeQuestion, bool) {
	n, files := unsavedDatabaseEdits(panes), unsavedFileEdits(panes)
	if n == 0 && len(files) == 0 {
		return closeQuestion{}, false
	}
	var parts []string
	switch n {
	case 0:
	case 1:
		parts = append(parts, "1 change in the Database pane was not committed and will be lost.")
	default:
		parts = append(parts, fmt.Sprintf("%d changes in the Database pane were not committed and will be lost.", n))
	}
	if len(files) > 0 {
		parts = append(parts, "Unsaved edits to "+listNames(files)+" will be lost.")
	}
	message := "Discard uncommitted database changes?"
	switch {
	case n > 0 && len(files) > 0:
		message = "Discard unsaved changes?"
	case len(files) > 0:
		message = "Discard unsaved file edits?"
	}
	return closeQuestion{message: message, detail: strings.Join(parts, " "), button: button, noDontAsk: true}, true
}

// confirmUnsavedEdits asks before closing Database panes with staged
// changes or Files panes with unsaved edits, whatever the "Don't ask
// again" setting for programs says, since the changes cannot be brought
// back.
func (a *App) confirmUnsavedEdits(panes []*Pane, then func()) {
	a.askUnsavedEdits(panes, "Discard", then, nil)
}

func (a *App) askUnsavedEdits(panes []*Pane, button string, then, cancel func()) {
	q, ok := unsavedEditsQuestion(panes, button)
	if !ok {
		then()
		return
	}
	a.confirming = true
	askClose(a, q, func(ok, _ bool) {
		a.confirming = false
		if ok {
			then()
		} else if cancel != nil {
			cancel()
		}
		a.changed()
	})
}

// allPanes returns every pane in the window's tabs.
func (a *App) allPanes() []*Pane {
	var out []*Pane
	for _, t := range a.tabs {
		out = append(out, t.panes()...)
	}
	return out
}

// guardUnsavedEdits reports whether quitting or closing the window may
// go ahead. With staged Database edits or unsaved file edits it calls
// prevent, asks, and on "Discard" runs proceed again with the question
// answered.
func (a *App) guardUnsavedEdits(button string, prevent, proceed func()) bool {
	if a.editsDiscardOK || a.confirming {
		return true
	}
	panes := a.allPanes()
	if _, ok := unsavedEditsQuestion(panes, button); !ok {
		return true
	}
	prevent()
	a.askUnsavedEdits(panes, button, func() {
		a.editsDiscardOK = true
		proceed()
	}, func() { a.quitConfirmed = false })
	return false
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

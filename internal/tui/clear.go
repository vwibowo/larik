package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// clearChat starts a new persisted conversation, not merely an empty viewport.
// A failed transition leaves the old transcript and session UI intact.
func (m *model) clearChat(args []string) tea.Cmd {
	if len(args) != 0 {
		m.add(kError, "usage: /clear")
		return nil
	}
	if m.running || m.bang || m.permPick != nil || len(m.perms) > 0 {
		m.add(kInfo, "wait until the task finishes (Ctrl+C interrupts it), then use /clear")
		return nil
	}
	if m.opt.NewSession == nil {
		m.add(kInfo, "starting a new chat is not available in this embedding")
		return nil
	}
	if err := m.opt.NewSession(); err != nil {
		m.add(kError, "could not start a new chat: "+err.Error())
		return nil
	}
	m.clearMessageUI()
	m.statusPane, m.toolsPane, m.pick = nil, nil, nil
	m.perms, m.permPick, m.permDesc = nil, nil, ""
	m.stream.Reset()
	m.blocks, m.fixed = nil, ""
	m.dirty, m.rendered = true, false
	m.taskStarted, m.stageStarted, m.lastActivity = time.Time{}, time.Time{}, time.Time{}
	m.timingContext = nil
	m.act, m.outcome, m.outcomeMsg = "", "", ""
	m.cancel = nil
	m.meta = m.ag.Sess.Meta
	m.ta.Reset()
	m.sug, m.sugVal, m.sugOff = nil, "", ""
	m.hi, m.draft = len(m.hist), "" // input history is local convenience, not model context
	m.opt.ShowHistory = false
	m.vp.SetContent("")
	m.vp.GotoTop()
	m.captureStatus()
	m.add(kInfo, "new chat on "+m.opt.Title+" · /resume returns to earlier sessions")
	return nil
}

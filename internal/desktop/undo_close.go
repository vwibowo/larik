package desktop

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"larik/internal/desktop/locales"

	"slices"
	"time"

	"larik/internal/desktop/rex"
)

// Undo Close: a pane or tab the user closes can come back with ⇧⌘T for a
// while (Settings › Workspace), with its terminal sessions still running,
// as they were. Until then the session server keeps those sessions and
// nothing shows them; once the time is up they end, as closing ended them
// before. Panes without a session, as browsers, cost nothing to keep and
// stay on the list until newer closes push them off.

// closeReason says why a pane or tab closes.
type closeReason int

const (
	// closeExit: its program exited, so there is nothing to bring back.
	closeExit closeReason = iota
	// closeControl: an agent closed it through the control interface,
	// which promises that a terminal's shell ends.
	closeControl
	// closeUser: the user closed it, which Undo Close can take back.
	closeUser
)

func (r closeReason) String() string {
	switch r {
	case closeControl:
		return "control"
	case closeUser:
		return "user"
	}
	return "exit"
}

// maxClosed is how many closed panes and tabs Undo Close keeps.
const maxClosed = 10

// The choices of Settings › Workspace › Undo Close, in seconds.
var undoCloseChoices = []struct {
	label   string
	seconds int
}{{"Off", 0}, {"30 seconds", 30}, {"1 minute", 60}, {"5 minutes", 300}}

const defaultUndoClose = 60

// undoCloseUnit is a second; tests make it shorter.
var undoCloseUnit = time.Second

// closedItem is a pane or a tab that Undo Close can bring back.
type closedItem struct {
	at    time.Time
	tabID int
	// tabIndex is where the tab was among the tabs.
	tabIndex int
	// tab is a whole tab; node a single pane.
	tab  *savedTab
	node *savedNode
	// sessions are those of its terminals, which the server keeps until
	// the item expires, as the server last described them.
	sessions map[string]rex.SessionInfo
	// Where a single pane was: anchor is the node that took the place of
	// the split it was in, which held its sibling; first tells that the
	// pane was that split's first side (left or top).
	anchor   *Node
	first    bool
	vertical bool
	ratio    float32
	// expire ends the kept sessions when the time is up.
	expire *time.Timer
}

// undoCloseFor is how long closed terminals can come back, or 0.
func undoCloseFor() time.Duration {
	if prefs.UndoCloseSeconds <= 0 {
		return 0
	}
	return time.Duration(prefs.UndoCloseSeconds) * undoCloseUnit
}

// keepClosedPane records a pane the user closed, while it is still in its
// tab's tree, and reports whether its session is kept for Undo Close
// rather than ended now.
func (a *App) keepClosedPane(p *Pane) bool {
	t := p.Tab
	if t == nil || p.empty {
		return false
	}
	if p.SID != "" && undoCloseFor() == 0 {
		return false
	}
	item := &closedItem{at: time.Now(), tabID: t.ID, tabIndex: slices.Index(a.tabs, t), node: a.saveLeaf(p)}
	if n := p.Node; n != nil && n.Parent != nil {
		parent := n.Parent
		item.anchor, item.first, item.vertical, item.ratio = parent, parent.A == n, parent.Vertical, parent.Ratio
	}
	if p.SID != "" {
		item.sessions = map[string]rex.SessionInfo{p.SID: p.info}
	}
	a.pushClosed(item)
	return p.SID != ""
}

// keepClosedTab records a tab the user closed and reports whether its
// sessions are kept for Undo Close rather than ended now.
func (a *App) keepClosedTab(t *Tab) bool {
	sessions := map[string]rex.SessionInfo{}
	for _, p := range t.panes() {
		if p.SID != "" {
			sessions[p.SID] = p.info
		}
	}
	if len(sessions) > 0 && undoCloseFor() == 0 {
		return false
	}
	st := a.saveTab(t)
	a.pushClosed(&closedItem{at: time.Now(), tabID: t.ID, tabIndex: slices.Index(a.tabs, t), tab: &st, sessions: sessions})
	return len(sessions) > 0
}

// pushClosed puts an item on top of the list, ending the sessions of the
// one that falls off, and starts its timer.
func (a *App) pushClosed(item *closedItem) {
	a.closed = append(a.closed, item)
	for len(a.closed) > maxClosed {
		a.endClosed(a.closed[0])
	}
	if len(item.sessions) > 0 {
		item.expire = time.AfterFunc(undoCloseFor(), func() {
			a.onMain(func() { a.endClosed(item) })
		})
	}
	a.toastClosed(item)
}

// undoCloseToast names the toast that offers to bring back what was
// closed last: a later close takes its place.
const undoCloseToast = "undo-close"

// toastClosed offers Undo in a toast of the main window, beside ⇧⌘T.
func (a *App) toastClosed(item *closedItem) {
	c := a.ctx
	if c == nil {
		return
	}
	what := locales.UndoClosePane()
	if item.tab != nil {
		what = locales.UndoCloseTab()
	}
	// As long as ToastAction shows a toast with an action: time to reach it.
	c.AddToast(ui.Toast{ID: undoCloseToast, Title: what, Timeout: 8 * time.Second, Action: locales.UndoCloseAction(), OnAction: func() {
		a.reopenItem(item)
		a.changed()
	}})
}

// endClosed ends the kept sessions of an item and forgets it.
func (a *App) endClosed(item *closedItem) {
	i := slices.Index(a.closed, item)
	if i < 0 {
		return
	}
	a.closed = slices.Delete(a.closed, i, i+1)
	if item.expire != nil {
		item.expire.Stop()
	}
	a.killSessions(item.sessions)
}

// endAllClosed ends every kept session, as the window closes: otherwise
// they would run on unseen, and come back as tabs of their own.
func (a *App) endAllClosed() {
	for len(a.closed) > 0 {
		a.endClosed(a.closed[len(a.closed)-1])
	}
}

func (a *App) killSessions(sessions map[string]rex.SessionInfo) {
	if len(sessions) == 0 || a.client == nil {
		return
	}
	c := a.client
	for sid := range sessions {
		go c.Kill(sid)
	}
}

// onMain runs fn on the window's thread, or in the next frame of a view
// without a window, as in tests.
func (a *App) onMain(fn func()) {
	switch {
	case a.win != nil:
		a.win.Update(a.bumped(fn))
	case appRunning:
		// No window draws frames: the tray's watcher runs on regardless.
		mygo.RunOnMain(a.bumped(fn))
	default:
		a.post(fn)
	}
}

// appRunning tells that the application's event loop runs, as it does not
// in tests.
var appRunning bool

// canReopen tells whether Reopen Closed has something to bring back.
func (a *App) canReopen() bool {
	if len(a.closed) > 0 {
		return true
	}
	p := a.focusedBrowser()
	return p != nil && p.browserState() != nil && len(p.browserState().Closed) > 0
}

// reopenClosed brings back what was closed last: a page tab of the focused
// Browser pane first, then the latest closed pane or tab.
func (a *App) reopenClosed() {
	if a.reopenBrowserPage() {
		return
	}
	if len(a.closed) == 0 {
		return
	}
	a.reopenItem(a.closed[len(a.closed)-1])
}

// reopenItem brings back a closed pane or tab, if it is still kept.
func (a *App) reopenItem(item *closedItem) {
	i := slices.Index(a.closed, item)
	if i < 0 {
		return
	}
	a.closed = slices.Delete(a.closed, i, i+1)
	if item.expire != nil {
		item.expire.Stop()
	}
	if c := a.ctx; c != nil {
		c.CloseToast(undoCloseToast)
	}
	if item.tab != nil {
		a.reopenTab(item)
	} else {
		a.reopenPane(item)
	}
}

// reopenLeaf makes the pane of a closed item's leaf, attached to its kept
// session, keeping its ID when no pane took it since.
func (a *App) reopenLeaf(item *closedItem, used map[string]bool) func(*savedNode) *Pane {
	return func(s *savedNode) *Pane {
		p, gone, terminalState := a.loadLeaf(s, item.sessions, used)
		if gone {
			a.startTerminal(p, terminalState.Cols, terminalState.Rows)
			a.applySavedFont(p, terminalState)
		}
		if s.PaneID > 0 && a.paneByID(s.PaneID) == nil {
			p.ID = s.PaneID
		}
		return p
	}
}

func (a *App) reopenTab(item *closedItem) {
	st := item.tab
	t := &Tab{ID: item.tabID, Name: st.Name}
	if a.tabByID(t.ID) != nil {
		t.ID = a.id()
	}
	t.Root = a.loadTree(st.Root, t, nil, a.reopenLeaf(item, map[string]bool{}))
	ps := t.panes()
	for _, p := range ps {
		t.setFocus(p)
	}
	t.setFocus(ps[min(max(st.Focus, 0), len(ps)-1)])
	if st.Zoom && len(ps) > 1 {
		t.Zoom = t.Focus
	}
	at := min(max(item.tabIndex, 0), len(a.tabs))
	a.tabs = slices.Insert(a.tabs, at, t)
	a.selectTab(at)
	a.focusReq = t.Focus
	a.changed()
}

func (a *App) reopenPane(item *closedItem) {
	t := a.tabByID(item.tabID)
	if t == nil {
		// Its tab is gone: the pane comes back in a tab of its own, where
		// the tab was.
		t = &Tab{ID: a.id()}
		t.Root = a.loadTree(item.node, t, nil, a.reopenLeaf(item, map[string]bool{}))
		t.setFocus(t.Root.Pane)
		at := min(max(item.tabIndex, 0), len(a.tabs))
		a.tabs = slices.Insert(a.tabs, at, t)
		a.selectTab(at)
		a.changed()
		return
	}
	anchor, first, vertical, ratio := item.anchor, item.first, item.vertical, item.ratio
	if anchor == nil || !nodeIn(t.Root, anchor) {
		// What it was beside moved on: it comes back beside the focused
		// pane, as a split does.
		anchor, first, vertical, ratio = t.Root, false, false, 0.5
		if t.Focus != nil && t.Focus.Node != nil {
			anchor = t.Focus.Node
		}
	}
	t.Zoom = nil
	// The anchor's content moves down a level, and the anchor becomes the
	// split it was before the pane closed.
	moved := &Node{ID: a.id(), Parent: anchor, Pane: anchor.Pane, A: anchor.A, B: anchor.B, Vertical: anchor.Vertical, Ratio: anchor.Ratio}
	if moved.Pane != nil {
		moved.Pane.Node = moved
	} else {
		moved.A.Parent, moved.B.Parent = moved, moved
	}
	leaf := a.loadTree(item.node, t, anchor, a.reopenLeaf(item, map[string]bool{}))
	anchor.Pane, anchor.Vertical, anchor.Ratio = nil, vertical, min(max(ratio, 0.05), 0.95)
	if first {
		anchor.A, anchor.B = leaf, moved
	} else {
		anchor.A, anchor.B = moved, leaf
	}
	p := leaf.Pane
	i := slices.Index(a.tabs, t)
	a.selectTab(i)
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

// nodeIn tells whether n is in the tree under root.
func nodeIn(root, n *Node) bool {
	if root == nil {
		return false
	}
	return root == n || nodeIn(root.A, n) || nodeIn(root.B, n)
}

func (a *App) tabByID(id int) *Tab {
	for _, t := range a.tabs {
		if t.ID == id {
			return t
		}
	}
	return nil
}

func (a *App) paneByID(id int) *Pane {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			if p.ID == id {
				return p
			}
		}
	}
	return nil
}

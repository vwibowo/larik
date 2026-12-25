package desktop

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
	terminalplugin "larik/internal/desktop/plugins/terminal"
	"larik/internal/desktop/rex"
	"larik/internal/desktop/team"
)

// Tab is a tab of the window: panes in a tree of splits.
type Tab struct {
	ID   int
	Name string // the name the user gave it, "" to follow its panes
	Root *Node
	// Focus is the pane with the focus, and Zoom the pane that fills the
	// tab, when one does.
	Focus *Pane
	Zoom  *Pane
	// recent lists the panes by when they had the focus last, the latest
	// last: closing a pane gives the focus back to the one before.
	recent []*Pane
}

// Node is a pane, or a split of two nodes.
type Node struct {
	ID     int
	Pane   *Pane
	Parent *Node
	// Vertical stacks A above B; otherwise A is left of B. Ratio is A's
	// share of the room.
	Vertical bool
	Ratio    float32
	A, B     *Node
}

// Pane is an empty picker, terminal, browser, files, or database.
type Pane struct {
	ID              int
	SID             string
	Tab             *Tab
	Node            *Node
	unavailableKind string
	unavailableData json.RawMessage
	empty           bool
	instance        pane.Instance

	// info is what the server last said of the session.
	info rex.SessionInfo
	// title is the last title the program set.
	title string
	// lastData is when the session last printed, in Unix nanoseconds.
	lastData atomic.Int64
	// attention marks a pane that rang the bell or whose program finished
	// while it was out of sight; seen clears it.
	attention bool
	// attentionAt is when attention was last raised.
	attentionAt time.Time
	// statuses is what programs in the pane report as OSC 7501, from the
	// session server, or from the pane's own terminal for a server that
	// predates them; localStatus is what that terminal saw.
	statuses     []rex.ProgramStatus
	statusSeeded bool
	localStatus  map[string]rex.ProgramStatus
	// reportTo is the pane whose agent a worker pane reports to (see
	// control_report.go); inbox is what workers reported to this pane and
	// is not yet typed, and reportHold when it may next be typed into.
	reportTo       *Pane
	reportedResult bool
	inbox          []inboxItem
	reportHold     time.Time
	// bounds is where the pane's card was in the last frame.
	bounds ui.Rect
	closed bool
	// restored tells that the session was made anew for a pane of a
	// saved layout whose session was gone.
	restored bool
	startDir string
}

func (p *Pane) terminalState() *terminalplugin.State {
	if p == nil {
		return nil
	}
	s, _ := p.instance.(*terminalplugin.State)
	return s
}

func (p *Pane) terminal() *terminal.Terminal {
	if s := p.terminalState(); s != nil {
		return s.Term
	}
	return nil
}

func (p *Pane) terminalFontSize() float32 {
	if s := p.terminalState(); s != nil {
		return s.FontSize
	}
	return prefs.FontSize
}

// App is the state of Larik Desktop's window.
type App struct {
	// team is the Workspace's task board and its dispatcher; awake keeps
	// the computer from sleeping while its tasks run.
	team                   *team.Dispatcher
	teamError              string
	awake                  *exec.Cmd
	win                    *mygo.Window
	settingsWin            *mygo.Window
	settingsSection        int
	settingsSearch         string
	settingsThemeSearch    string
	settingsShortcutSearch string
	settingsRecording      string
	menuCommands           map[*command][]*mygo.MenuItem
	settingsAgentName      string
	// rolePromptHeights is how tall the user dragged each role's
	// instructions in Settings › Task Board, by the role's place.
	rolePromptHeights map[int]float32
	settingsError     string
	settingsNotice    string
	client            *rex.Client
	hello             rex.Hello
	err               string
	// lost is the machine whose dropped connection put the window back on
	// this computer: the error banner's Reconnect goes back to it.
	lost string

	// hosts are the connections to machines, by machine id; current is
	// the one the window shows, and switching the one it will show once
	// connected.
	hosts     map[string]*hostConn
	current   string
	switching string
	pollStop  chan struct{}
	// pendingJump is the pane an inbox row asked for, shown once the
	// window shows its machine; tray is the menu bar's icon.
	pendingJump *trayItem
	tray        *trayState
	// The picker's form adding a machine.
	addingMachine                        bool
	addName, addTarget, addLarik, addErr string

	tabs            []*Tab
	active          int
	nextID          int
	sidebarOpen     map[int]*bool
	sidebarWidthDue time.Time
	sidebarFocused  bool
	sidebarSearch   string
	// sidebarSections is whether each section of the sidebar is open, by
	// name, and sidebarNeedsOnly leaves the sidebar with what needs the
	// user.
	sidebarSections  map[string]*bool
	sidebarNeedsOnly bool
	// searchFocus asks the sidebar's search for the keyboard focus, and
	// windowWidth is the window's width at the last frame.
	searchFocus bool
	windowWidth float32

	// focusReq asks the view to give keyboard focus to the pane's useful
	// input target when it becomes active.
	focusReq *Pane

	// The command palette, the host's popover and the tab being renamed.
	paletteOpen  bool
	paletteQuery string
	paletteSel   int
	paletteMode  string
	hostOpen     bool
	hostFocus    bool // the popover's current machine takes the focus
	cheatOpen    bool // the keyboard cheat sheet
	confirming   bool // a close confirmation is showing
	// quitConfirmed lets a quit the user confirmed while the AI team had
	// work go through.
	quitConfirmed bool
	// editsDiscardOK records that the user chose to discard staged
	// Database or Files edits for the quit or window close under way.
	editsDiscardOK bool
	cheatQuery     string
	renaming       *Tab
	renameText     string
	renameFocus    bool
	// renamingWorkspace is the workspace whose name the sidebar edits.
	renamingWorkspace    int
	workspaceRenameText  string
	workspaceRenameFocus bool
	saveDue              bool
	lastSave             time.Time
	quitting             bool
	focusedWin           bool
	badge                int // panes counted on the Dock icon
	lastSnapshot         string
	title                string
	// closed are the panes and tabs Undo Close can bring back, the
	// latest last.
	closed []*closedItem
	// events is the log `control events` follows, and closeReasons why
	// panes closed since it last looked.
	events           eventLog
	closeReasons     map[int]closeReason
	browserMenu      []browserMenuEntry
	newTabMenu       *mygo.MenuItem
	closePaneMenu    *mygo.MenuItem
	quitMenu         *mygo.MenuItem // ⌘Q, which may keep Desktop in the menu bar
	appearanceMenus  map[string]*mygo.MenuItem
	dbStore          *databaseStore
	dbSecretsLoading bool
	filesEdit        *filesEdit
	filesPicker      *filesPicker
	filesConflict    *filesConflict
	filesTransfer    *filesTransfer
	filesTrash       *filesTrash
	filesTrashItem   func(string) error

	// phone is the server of paired phones (phone.go).
	phone *phoneServer
	// pairWin is the open pairing window (phone_window.go).
	pairWin *pairWindow

	// posted are changes to make in the next frame, from terminals of a
	// view without a window, as in tests.
	postMu sync.Mutex
	posted []func()
	// postTo is the window that runs what is posted, as a view of the
	// App's made last: the main window's, or a test's.
	postTo *ui.Context
	// ctx is the main window's context while its view lives, rev the
	// revision its bindings follow, and bumpDue tells that a bump is
	// posted.
	ctx     *ui.Context
	rev     *pane.Rev
	bumpDue bool
}

// writeClipboard puts text on the clipboard, through the main window.
func (a *App) writeClipboard(text string) {
	if a.ctx != nil {
		a.ctx.WriteClipboard(text)
	}
}

// bumped is fn followed by a bump, for work posted from a goroutine that
// changes what the window shows.
func (a *App) bumped(fn func()) func() {
	return func() {
		fn()
		a.bump()
	}
}

func (a *App) post(fn func()) {
	a.postMu.Lock()
	a.posted = append(a.posted, fn)
	c := a.postTo
	a.postMu.Unlock()
	if c != nil {
		c.Post(func() {
			a.runPosted()
			a.revision().Bump()
		})
	}
}

// later changes the tree of tabs and panes once the frame building now
// is built, as closing what it is building would pull it from under it.
func (a *App) later(fn func()) {
	a.postNext(func() {
		fn()
		a.revision().Bump()
	})
}

// runPosted makes the changes posted since the last frame.
func (a *App) runPosted() {
	a.postMu.Lock()
	fns := a.posted
	a.posted = nil
	a.postMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

func (a *App) id() int {
	a.nextID++
	return a.nextID
}

func (a *App) tab() *Tab {
	if a.active >= 0 && a.active < len(a.tabs) {
		return a.tabs[a.active]
	}
	return nil
}

// panes returns the panes of a node in order, left to right and top to
// bottom.
func (n *Node) panes() []*Pane {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		return []*Pane{n.Pane}
	}
	return append(n.A.panes(), n.B.panes()...)
}

func (t *Tab) panes() []*Pane { return t.Root.panes() }

// setFocus gives a pane the focus of its tab.
func (t *Tab) setFocus(p *Pane) {
	if p == nil {
		return
	}
	t.Focus = p
	p.attention = false
	t.recent = slices.DeleteFunc(t.recent, func(q *Pane) bool { return q == p })
	t.recent = append(t.recent, p)
}

// newEmptyPane makes a pane without starting a server session.
func (a *App) newEmptyPane(dir string) *Pane {
	return &Pane{ID: a.id(), empty: true, info: rex.SessionInfo{Dir: dir}, startDir: dir}
}

// newPane makes a pane with a new session in dir.
func (a *App) newPane(dir string, cols, rows int) *Pane {
	p := a.newEmptyPane(dir)
	a.startTerminal(p, cols, rows)
	return p
}

// startTerminal turns an empty pane into a terminal without changing its
// identity in its tab's split tree, focus history or zoom state.
func (a *App) startTerminal(p *Pane, cols, rows int) {
	a.startTerminalCommand(p, cols, rows, nil)
}

func (a *App) startTerminalCommand(p *Pane, cols, rows int, command []string) {
	if p == nil || p.closed || !p.empty {
		return
	}
	if cols <= 0 {
		cols, rows = 80, 24
	}
	dir := p.startDir
	// Another machine's programs get its own environment, not this one's.
	env := os.Environ()
	if a.isRemote() {
		env = nil
	}
	info, err := a.client.Create(rex.CreateOptions{Dir: dir, Cols: cols, Rows: rows, Command: command, Env: env})
	if err != nil {
		log.Printf("creating a session: %v", err)
		a.err = err.Error()
		info = rex.SessionInfo{ID: "", Exited: true}
	}
	p.empty, p.SID, p.info = false, info.ID, info
	if p.info.Dir == "" {
		p.info.Dir = dir
	}
	a.attach(p, cols, rows)
	a.focusReq = p
	a.changed()
}

// attach makes the pane's terminal, attached to its session.
func (a *App) attach(p *Pane, cols, rows int) {
	s := p.terminalState()
	if s == nil {
		s = &terminalplugin.State{}
		p.instance = s
	}
	if s.FontSize < 6 || s.FontSize > 40 {
		s.FontSize = prefs.FontSize
	}
	font := termFont
	font.Size = s.FontSize
	light, dark := selectedTerminalThemes()
	copyMode := terminal.CopyOnSelectNone
	if prefs.CopyOnSelect {
		copyMode = terminal.CopyOnSelectClipboard
	}
	scroll := terminal.ScrollMultiplier{Precision: prefs.ScrollSpeed, Discrete: 3 * prefs.ScrollSpeed}
	if p.SID == "" {
		term, err := terminal.New(terminal.Options{Conn: nopConn{}, Transparent: true, Font: font, Theme: light, DarkTheme: dark, CopyOnSelect: copyMode, ScrollMultiplier: scroll})
		if err == nil {
			term.Feed([]byte("\x1b[31mCould not start a session: " + a.err + "\x1b[0m\r\n"))
			p.terminalState().Term = term
		}
		return
	}
	sid := p.SID
	p.terminalState().Stream = a.client.Stream(sid, cols, rows)
	p.terminalState().Stream.OnData = func(int) { p.lastData.Store(time.Now().UnixNano()) }
	// The terminal's callbacks change the state on the main thread, in
	// the window that made the pane, as long as it is open.
	win := a.win
	update := func(fn func()) {
		if win != nil {
			win.Update(a.bumped(fn))
		} else {
			a.post(fn)
		}
	}
	stream := p.terminalState().Stream
	stream.OnStatus = func(payload string) { update(func() { a.localStatusPayload(p, payload) }) }
	stream.OnPrompt = func() { update(func() { a.localStatusEnd(p, false) }) }
	stream.OnReset = func() { update(func() { a.localStatusEnd(p, true) }) }
	var self *terminal.Terminal
	term, err := terminal.New(terminal.Options{
		Conn: stream,
		// Command+Left and Right move to the start and end of the line, as
		// Control+A and E, which shell line editors bind even when they
		// leave the terminal's Home and End unbound (macOS zsh does).
		OnKey: func(mods ui.Modifiers, key ui.Key) bool {
			if runtime.GOOS != "darwin" || mods != ui.Super || (key != ui.KeyLeft && key != ui.KeyRight) || self == nil {
				return false
			}
			b := byte(0x01)
			if key == ui.KeyRight {
				b = 0x05
			}
			self.Send([]byte{b})
			return true
		},
		Font:             font,
		Theme:            light,
		DarkTheme:        dark,
		CopyOnSelect:     copyMode,
		ScrollMultiplier: scroll,
		OpenLink: func(link string) bool {
			web := strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://")
			if !web && a.isRemote() {
				// A path another machine printed is not on this one.
				return true
			}
			if !prefs.TerminalLinksInApp || !prefs.browserOn() || !(strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "http://")) || !browserAllowed(link) {
				return false
			}
			a.laterService(func() {
				t := a.newTab(a.currentDir())
				a.startBrowserSaved(t.Focus, &savedBrowser{URL: link})
			})
			return true
		},
		Transparent: true,
		OnTitle: func(title string) {
			update(func() { p.title = title })
		},
		OnBell: func() {
			update(func() { a.ring(p) })
		},
		OnNotify: func(title, body string) {
			if title == "" {
				title = "Larik Desktop"
			}
			mygo.NewNotification(mygo.NotificationOptions{Title: title, Body: body}).Show()
			update(func() { a.ring(p) })
		},
		OnExit: func(int) {
			update(func() {
				if p.closed || a.quitting || p.SID != sid {
					return
				}
				a.reportClosed(p)
				a.sessionEnded(p)
			})
		},
	})
	if err != nil {
		log.Printf("terminal: %v", err)
		a.err = err.Error()
		return
	}
	self = term
	// Until a view shows it, the terminal has the session's size, so that
	// attaching changes nothing in the session.
	term.Resize(cols, rows)
	p.terminalState().Term = term
}

// nopConn is the Conn of a terminal that only shows what the app feeds it.
type nopConn struct{}

func (nopConn) Read([]byte) (int, error)    { select {} }
func (nopConn) Write(p []byte) (int, error) { return len(p), nil }
func (nopConn) Close() error                { return nil }

func (a *App) ring(p *Pane) {
	if t := a.tab(); t == nil || t.Focus != p || p.Tab != t || !a.focusedWin {
		p.attention = true
		p.attentionAt = time.Now()
	}
}

// newTab opens a tab with the pane picker in dir, after the active tab.
func (a *App) newTab(dir string) *Tab {
	t := &Tab{ID: a.id()}
	p := a.newEmptyPane(dir)
	t.Root = &Node{ID: a.id(), Pane: p}
	p.Tab, p.Node = t, t.Root
	t.setFocus(p)
	at := min(a.active+1, len(a.tabs))
	if prefs.NewTabPlacement == "end" {
		at = len(a.tabs)
	}
	a.tabs = slices.Insert(a.tabs, at, t)
	a.active = at
	a.focusReq = p
	a.changed()
	return t
}

// currentDir returns the directory new panes open in: the focused pane's.
func (a *App) currentDir() string {
	if t := a.tab(); t != nil && t.Focus != nil {
		if d := t.Focus.info.Dir; d != "" {
			return d
		}
	}
	return homeDir()
}

// split splits the focused pane, with a picker right of it or below it.
func (a *App) split(vertical bool) {
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	old := t.Focus
	t.Zoom = nil
	n := old.Node
	p := a.newEmptyPane(a.currentDir())
	p.Tab = t
	left := &Node{ID: a.id(), Pane: old, Parent: n}
	right := &Node{ID: a.id(), Pane: p, Parent: n}
	old.Node, p.Node = left, right
	n.Pane, n.A, n.B, n.Vertical, n.Ratio = nil, left, right, vertical, 0.5
	if prefs.EqualizeOnSplit {
		equalizeNode(t.Root)
	}
	t.setFocus(p)
	a.focusReq = p
	a.changed()
}

// movePane rearranges a pane without closing its plugin or terminal session.
// A center drop swaps two leaves; an edge drop removes the source leaf and
// places it beside the target, keeping both panes' identities intact.
func (a *App) movePane(source, target *Pane, place paneDropPlace) bool {
	if source == nil || target == nil || source == target || source.closed || target.closed ||
		source.Tab == nil || source.Tab != target.Tab || source.Node == nil || target.Node == nil ||
		source.Tab.Zoom != nil || place == paneDropNone {
		return false
	}
	t := source.Tab
	if place == paneDropCenter {
		source.Node.Pane, target.Node.Pane = target, source
		source.Node, target.Node = target.Node, source.Node
	} else {
		// Removing the source can promote the target's sibling into its
		// parent. Find the target again through its updated Node pointer.
		n := source.Node
		parent := n.Parent
		if parent == nil {
			return false
		}
		other := parent.A
		if other == n {
			other = parent.B
		}
		parent.Pane, parent.A, parent.B, parent.Vertical, parent.Ratio = other.Pane, other.A, other.B, other.Vertical, other.Ratio
		if parent.Pane != nil {
			parent.Pane.Node = parent
		} else {
			parent.A.Parent, parent.B.Parent = parent, parent
		}
		dest := target.Node
		old := &Node{ID: a.id(), Pane: target, Parent: dest}
		target.Node = old
		n.Parent = dest
		n.Pane = source
		source.Node = n
		dest.Pane = nil
		dest.Vertical = place == paneDropTop || place == paneDropBottom
		dest.Ratio = 0.5
		if place == paneDropLeft || place == paneDropTop {
			dest.A, dest.B = n, old
		} else {
			dest.A, dest.B = old, n
		}
	}
	// Focus belongs to the pane, not its position in the split tree.
	a.focusReq = t.Focus
	a.changed()
	return true
}

// closePane closes a pane and ends its session, or, when the user closes
// it, keeps it for Undo Close.
func (a *App) closePane(p *Pane, why closeReason) {
	if p.closed {
		return
	}
	// A worker of the AI team runs on when its pane closes.
	worker := a.teamWorking(p.SID)
	kept := why == closeUser && !worker && a.keepClosedPane(p)
	a.noteClose(p, why)
	p.closed = true
	if p.instance != nil {
		p.instance.Close()
	}
	if sid := p.SID; sid != "" && !kept && !worker {
		c := a.client
		go c.Kill(sid)
	}
	t := p.Tab
	if t.Zoom == p {
		t.Zoom = nil
	}
	t.recent = slices.DeleteFunc(t.recent, func(q *Pane) bool { return q == p })
	n := p.Node
	if n.Parent == nil {
		a.removeTab(t, why)
		return
	}
	parent := n.Parent
	other := parent.A
	if other == n {
		other = parent.B
	}
	// The other side takes the parent's place.
	parent.Pane, parent.A, parent.B, parent.Vertical, parent.Ratio = other.Pane, other.A, other.B, other.Vertical, other.Ratio
	if parent.Pane != nil {
		parent.Pane.Node = parent
	} else {
		parent.A.Parent, parent.B.Parent = parent, parent
	}
	if t.Focus == p {
		next := (*Pane)(nil)
		if k := len(t.recent); k > 0 {
			next = t.recent[k-1]
		} else if ps := t.panes(); len(ps) > 0 {
			next = ps[0]
		}
		t.Focus = nil
		t.setFocus(next)
	}
	if a.tab() == t {
		a.focusReq = t.Focus
	}
	a.changed()
}

func (a *App) removeTab(t *Tab, why closeReason) {
	i := slices.Index(a.tabs, t)
	if i < 0 {
		return
	}
	a.tabs = slices.Delete(a.tabs, i, i+1)
	if a.active > i || a.active >= len(a.tabs) {
		a.active = max(a.active-1, 0)
	}
	if a.renaming == t {
		a.renaming = nil
	}
	if len(a.tabs) == 0 {
		a.changed()
		a.save()
		// The sessions of another machine ending on their own, as when it
		// shuts down, put the window back on this computer.
		if why == closeExit && a.isRemote() && leaveRemote(a) {
			a.err = "The sessions on " + a.hosts[a.lost].m.Name + " ended."
			return
		}
		if a.win != nil {
			a.win.Close()
		}
		return
	}
	if nt := a.tab(); nt != nil {
		a.focusReq = nt.Focus
	}
	a.changed()
}

// closeTab closes a tab and ends the sessions of its panes, or, when the
// user closes it, keeps it for Undo Close.
func (a *App) closeTab(t *Tab, why closeReason) {
	kept := why == closeUser && a.keepClosedTab(t)
	for _, p := range t.panes() {
		a.noteClose(p, why)
		p.closed = true
		if p.instance != nil {
			p.instance.Close()
		}
		if p.SID != "" && !kept && !a.teamWorking(p.SID) {
			go a.client.Kill(p.SID)
		}
	}
	a.removeTab(t, why)
}

func (a *App) selectTab(i int) {
	if i < 0 || i >= len(a.tabs) {
		return
	}
	a.active = i
	t := a.tabs[i]
	if t.Focus != nil {
		t.Focus.attention = false
	}
	a.focusReq = t.Focus
	a.changed()
}

// moveFocus gives the focus to the pane next to the focused one, toward
// dx, dy.
func (a *App) moveFocus(dx, dy int) {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Zoom != nil {
		return
	}
	if best := t.neighbor(dx, dy); best != nil {
		t.setFocus(best)
		a.focusReq = best
	}
}

// swapFocused swaps the focused pane with its neighbor on the side of dx,
// dy; the focus goes with it.
func (a *App) swapFocused(dx, dy int) {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Zoom != nil {
		return
	}
	if other := t.neighbor(dx, dy); other != nil {
		a.movePane(t.Focus, other, paneDropCenter)
	}
}

// neighbor is the pane next to the focused one on the side of dx, dy: the
// nearest, then the one most in line with it.
func (t *Tab) neighbor(dx, dy int) *Pane {
	from := t.Focus.bounds
	cx, cy := from.X+from.W/2, from.Y+from.H/2
	var best *Pane
	bestScore := float32(1e9)
	for _, p := range t.panes() {
		if p == t.Focus {
			continue
		}
		r := p.bounds
		var dist, overlap float32
		switch {
		case dx > 0:
			dist = r.X - (from.X + from.W)
			overlap = min(r.Y+r.H, from.Y+from.H) - max(r.Y, from.Y)
		case dx < 0:
			dist = from.X - (r.X + r.W)
			overlap = min(r.Y+r.H, from.Y+from.H) - max(r.Y, from.Y)
		case dy > 0:
			dist = r.Y - (from.Y + from.H)
			overlap = min(r.X+r.W, from.X+from.W) - max(r.X, from.X)
		default:
			dist = from.Y - (r.Y + r.H)
			overlap = min(r.X+r.W, from.X+from.W) - max(r.X, from.X)
		}
		if dist < -4 || overlap <= 0 {
			continue
		}
		// The nearest, then the one most in line with the focused pane's
		// center.
		px, py := r.X+r.W/2, r.Y+r.H/2
		off := px - cx
		if dx != 0 {
			off = py - cy
		}
		score := dist*4 + abs(off)
		if score < bestScore {
			best, bestScore = p, score
		}
	}
	return best
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// resizeFocused moves the nearest divider of the focused pane on the
// axis of dx, dy.
func (a *App) resizeFocused(dx, dy int) {
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	vertical := dy != 0
	for n := t.Focus.Node; n.Parent != nil; n = n.Parent {
		p := n.Parent
		if p.Vertical != vertical {
			continue
		}
		step := float32(0.05)
		if dx < 0 || dy < 0 {
			step = -step
		}
		p.Ratio = min(max(p.Ratio+step, 0.1), 0.9)
		a.changed()
		return
	}
}

// equalize gives every split of the tab equal shares, by the panes on
// either side.
func (a *App) equalize() {
	t := a.tab()
	if t == nil {
		return
	}
	equalizeNode(t.Root)
	a.changed()
}

func equalizeNode(root *Node) {
	var walk func(n *Node) (cols, rows int)
	walk = func(n *Node) (int, int) {
		if n.Pane != nil {
			return 1, 1
		}
		ac, ar := walk(n.A)
		bc, br := walk(n.B)
		if n.Vertical {
			n.Ratio = float32(ar) / float32(ar+br)
			return max(ac, bc), ar + br
		}
		n.Ratio = float32(ac) / float32(ac+bc)
		return ac + bc, max(ar, br)
	}
	walk(root)
}

func (a *App) toggleZoom() {
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	if t.Zoom != nil {
		t.Zoom = nil
	} else if len(t.panes()) > 1 {
		t.Zoom = t.Focus
	}
	a.focusReq = t.Focus
	a.changed()
}

// label returns how a pane names itself: its program, or the title the
// program set, and the directory it works in.
func (p *Pane) label() (name, detail string) {
	name, detail = p.baseLabel()
	// A program that waits for the user says so where the directory goes.
	if w := p.waitingText(); w != "" {
		detail = w
	}
	return name, detail
}

func (p *Pane) baseLabel() (name, detail string) {
	if p.empty {
		return "New Pane", shortDir(p.startDir)
	}
	if p.unavailableKind != "" {
		return "Unavailable Pane", p.unavailableKind
	}
	if p.browserState() != nil {
		if p.browserState().Title != "" {
			return p.browserState().Title, p.browserState().URL
		}
		if p.browserState().URL != "" {
			return "Browser", p.browserState().URL
		}
		return "Browser", ""
	}
	if p.databaseState() != nil {
		return p.databaseLabel()
	}
	if p.filesState() != nil {
		return "Files", shortDir(p.filesState().Root)
	}
	if s := p.tasksState(); s != nil {
		if s.Name != "" {
			return s.Name, "Workspace"
		}
		return "Task Board", shortDir(s.Dir)
	}
	in := p.info
	prog := programOf(in.Program)
	dir := shortDir(in.Dir)
	if in.Program == "" {
		return in.Shell, shortDir(p.startDir)
	}
	if in.Idle || prog.Shell {
		name := in.Program
		if name == "" {
			name = in.Shell
		}
		return name, dir
	}
	if t := strings.TrimSpace(p.title); t != "" && !titleOfShell(t, in) {
		return t, ""
	}
	name = prog.Name
	if name == "ssh" || in.Program == "ssh" {
		if host := sshHost(in.Args); host != "" {
			return "SSH", host
		}
	}
	return name, dir
}

// titleOfShell tells a title a shell set, naming the program or the
// directory, from one a program set of its own.
func titleOfShell(title string, in rex.SessionInfo) bool {
	l := strings.ToLower(title)
	for _, w := range []string{strings.ToLower(in.Program), strings.ToLower(in.Shell)} {
		// Windows's consoles title themselves with the shell's file:
		// "C:\WINDOWS\system32\cmd.exe - ping".
		if w != "" && (strings.HasPrefix(l, w) || strings.Contains(l, `\`+w+".exe")) {
			return true
		}
	}
	if home := homeDir(); strings.Contains(title, "~") || (home != "" && strings.Contains(title, home)) {
		return true
	}
	return strings.Contains(title, "@") && strings.Contains(title, ":")
}

func sshHost(args []string) string {
	for i := 1; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			if len(a) == 2 && strings.Contains("bcDEeFIiJLlmOopQRSWw", a[1:]) {
				i++
			}
			continue
		}
		return a
	}
	return ""
}

// shortDir shows a directory as shells do, from ~, and only its last
// parts when it is deep.
func shortDir(d string) string { return shortDirIn(d, homeDir()) }

// shortDirIn is shortDir on a machine whose home is home.
func shortDirIn(d, home string) string {
	if d == "" {
		return ""
	}
	sep := string(filepath.Separator)
	if home != "" {
		if samePath(d, home) {
			return "~"
		}
		if len(d) > len(home) && samePath(d[:len(home)], home) && d[len(home)] == filepath.Separator {
			d = "~" + d[len(home):]
		}
	}
	parts := strings.Split(d, sep)
	if len(parts) > 5 || len(d) > 48 && len(parts) > 3 {
		return "…" + sep + strings.Join(parts[len(parts)-2:], sep)
	}
	return d
}

// samePath reports whether two paths are the same.
func samePath(a, b string) bool { return a == b }

// tabLabel names a tab: its name, or its focused pane's.
func (t *Tab) label() (name, detail string) {
	if t.Name != "" {
		return t.Name, ""
	}
	if t.Focus == nil {
		return "Shell", ""
	}
	return t.Focus.label()
}

// The saved layout: the tabs, their splits and the sessions of their
// panes, which the server keeps, and the app restores when it starts.
type savedLayout struct {
	SchemaVersion int        `json:"schemaVersion"`
	Active        int        `json:"active"`
	Tabs          []savedTab `json:"tabs"`
}

type savedTab struct {
	ID    int        `json:"id,omitempty"`
	Name  string     `json:"name,omitempty"`
	Root  *savedNode `json:"root"`
	Focus int        `json:"focus"`
	Zoom  bool       `json:"zoom,omitempty"`
}

type savedNode struct {
	PaneID int             `json:"paneId,omitempty"`
	Kind   string          `json:"kind,omitempty"`
	Data   json.RawMessage `json:"data,omitempty"`
	SID    string          `json:"sid,omitempty"`
	Dir    string          `json:"dir,omitempty"`
	// Agent is the agent of knownResumes the terminal ran when saved.
	Agent    string         `json:"agent,omitempty"`
	FontSize float32        `json:"fontSize,omitempty"`
	Browser  *savedBrowser  `json:"browser,omitempty"`
	Files    *savedFiles    `json:"files,omitempty"`
	Database *savedDatabase `json:"database,omitempty"`
	Cols     int            `json:"cols,omitempty"`
	Rows     int            `json:"rows,omitempty"`
	Vertical bool           `json:"vertical,omitempty"`
	Ratio    float32        `json:"ratio,omitempty"`
	A        *savedNode     `json:"a,omitempty"`
	B        *savedNode     `json:"b,omitempty"`
}

func (a *App) snapshot() savedLayout {
	l := savedLayout{SchemaVersion: 2, Active: a.active}
	for _, t := range a.tabs {
		l.Tabs = append(l.Tabs, a.saveTab(t))
	}
	return l
}

// saveTab is a tab as the layout keeps it.
func (a *App) saveTab(t *Tab) savedTab {
	st := savedTab{ID: t.ID, Name: t.Name, Root: a.saveTree(t.Root), Zoom: t.Zoom != nil}
	st.Focus = max(slices.Index(t.panes(), t.Focus), 0)
	return st
}

// saveTree is a node and what is under it, as the layout keeps them.
func (a *App) saveTree(n *Node) *savedNode {
	if p := n.Pane; p != nil {
		return a.saveLeaf(p)
	}
	return &savedNode{Vertical: n.Vertical, Ratio: n.Ratio, A: a.saveTree(n.A), B: a.saveTree(n.B)}
}

// saveLeaf is a pane as the layout keeps it.
func (a *App) saveLeaf(p *Pane) *savedNode {
	s := &savedNode{PaneID: p.ID, SID: p.SID, Dir: p.info.Dir, Agent: paneAgent(p)}
	if p.empty {
		s.Kind = "empty"
	} else if p.unavailableKind != "" {
		s.Kind, s.Data = p.unavailableKind, p.unavailableData
	} else if p.instance != nil {
		s.Kind, s.Data = p.instance.Kind(), p.instance.Save()
	}
	if s.Dir == "" {
		s.Dir = p.startDir
	}
	return s
}

// changed notes that the layout changed, to save it soon.
// changed marks the layout to be saved, and bumps the revision: what
// changed it shows in the window.
func (a *App) changed() {
	a.saveDue = true
	a.bump()
}

// save sends the layout to the server, which keeps it on disk.
func (a *App) save() {
	a.saveDue = false
	if a.client == nil {
		return
	}
	b, err := json.Marshal(a.snapshot())
	if err != nil || string(b) == a.lastSnapshot {
		return
	}
	a.lastSnapshot = string(b)
	a.lastSave = time.Now()
	c := a.client
	go c.SetLayout(b)
}

// restore opens the tabs of the saved layout, attaching to the sessions
// the server still has and starting new ones in place of those it lost.
func (a *App) restore() bool {
	raw, err := a.client.Layout()
	if err != nil || len(raw) == 0 {
		return false
	}
	var l savedLayout
	if json.Unmarshal(raw, &l) != nil || l.SchemaVersion != 2 || len(l.Tabs) == 0 {
		return false
	}
	// Pane and tab IDs are part of the control interface. Reserve every saved
	// ID before allocating nodes so restored panes cannot collide with new ones.
	var highest int
	var scanIDs func(*savedNode)
	scanIDs = func(n *savedNode) {
		if n == nil {
			return
		}
		if n.PaneID > highest && n.PaneID < 1<<30 {
			highest = n.PaneID
		}
		scanIDs(n.A)
		scanIDs(n.B)
	}
	for _, st := range l.Tabs {
		if st.ID > highest && st.ID < 1<<30 {
			highest = st.ID
		}
		scanIDs(st.Root)
	}
	a.nextID = max(a.nextID, highest)
	usedIDs := map[int]bool{}
	restoreID := func(saved int) int {
		if saved > 0 && saved < 1<<30 && !usedIDs[saved] {
			usedIDs[saved] = true
			return saved
		}
		id := a.id()
		usedIDs[id] = true
		return id
	}
	live := map[string]rex.SessionInfo{}
	if infos, err := a.client.List(); err == nil {
		for _, in := range infos {
			if !in.Exited {
				live[in.ID] = in
			}
		}
	}
	used := map[string]bool{}
	var resume *resumer
	leaf := func(s *savedNode) *Pane {
		p, gone, terminalState := a.loadLeaf(s, live, used)
		if gone {
			if resume == nil {
				resume = a.newResumer()
			}
			cols, rows := terminalState.Cols, terminalState.Rows
			switch act := resume.plan(s, p.startDir); act.kind {
			case resumeProgram:
				a.startResume(p, act.argv, act.dir, cols, rows)
			default:
				a.startTerminal(p, cols, rows)
			}
			a.applySavedFont(p, terminalState)
			p.restored = true
		}
		p.ID = restoreID(s.PaneID)
		return p
	}
	for _, st := range l.Tabs {
		if st.Root == nil {
			continue
		}
		t := &Tab{ID: restoreID(st.ID), Name: st.Name}
		t.Root = a.loadTree(st.Root, t, nil, leaf)
		ps := t.panes()
		for _, p := range ps {
			t.setFocus(p)
		}
		t.setFocus(ps[min(max(st.Focus, 0), len(ps)-1)])
		if st.Zoom && len(ps) > 1 {
			t.Zoom = t.Focus
		}
		a.tabs = append(a.tabs, t)
	}
	// Sessions no tab shows, as those of another window that crashed,
	// get a tab of their own rather than running unseen.
	for _, in := range sortedInfos(live) {
		if used[in.ID] || a.teamOwns(in.ID) {
			continue
		}
		t := &Tab{ID: a.id()}
		p := &Pane{ID: a.id(), SID: in.ID, info: in, startDir: in.Dir}
		a.attach(p, in.Cols, in.Rows)
		t.Root = &Node{ID: a.id(), Pane: p}
		p.Tab, p.Node = t, t.Root
		t.setFocus(p)
		a.tabs = append(a.tabs, t)
	}
	if len(a.tabs) == 0 {
		return false
	}
	a.active = min(max(l.Active, 0), len(a.tabs)-1)
	a.focusReq = a.tab().Focus
	return true
}

// loadTree makes the nodes of a saved tree, and its panes with leaf.
func (a *App) loadTree(s *savedNode, t *Tab, parent *Node, leaf func(*savedNode) *Pane) *Node {
	n := &Node{ID: a.id(), Parent: parent}
	if s.A == nil || s.B == nil {
		p := leaf(s)
		p.Tab, p.Node = t, n
		n.Pane = p
		return n
	}
	n.Vertical, n.Ratio = s.Vertical, min(max(s.Ratio, 0.05), 0.95)
	n.A, n.B = a.loadTree(s.A, t, n, leaf), a.loadTree(s.B, t, n, leaf)
	return n
}

// loadLeaf makes the pane of a saved leaf: an empty pane, a pane of a
// plugin, or a terminal attached to its session in live. A terminal whose
// session is gone comes back empty, in its directory or the home folder,
// with gone set, for the caller to start; its saved size and font come
// with it.
func (a *App) loadLeaf(s *savedNode, live map[string]rex.SessionInfo, used map[string]bool) (p *Pane, gone bool, terminalState terminalplugin.Saved) {
	terminalState = terminalplugin.Saved{FontSize: s.FontSize, Cols: s.Cols, Rows: s.Rows}
	if s.Kind == "terminal" && len(s.Data) > 0 {
		_ = json.Unmarshal(s.Data, &terminalState)
	}
	existingDir := func() string {
		if remoteHome != "" {
			// Another machine's: its server falls back to home itself.
			return s.Dir
		}
		if st, err := os.Stat(s.Dir); err == nil && st.IsDir() {
			return s.Dir
		}
		return homeDir()
	}
	if s.Kind == "empty" || s.Kind != "" && s.Kind != "terminal" {
		p = a.newEmptyPane(existingDir())
		if binding, ok := paneBindings[s.Kind]; ok && binding.restore != nil {
			binding.restore(a, p, s)
		} else if s.Kind != "empty" {
			p.empty, p.unavailableKind, p.unavailableData = false, s.Kind, s.Data
		}
		return p, false, terminalState
	}
	if in, ok := live[s.SID]; ok && !used[s.SID] {
		used[s.SID] = true
		p = &Pane{ID: a.id(), SID: s.SID, info: in, startDir: s.Dir, instance: &terminalplugin.State{FontSize: terminalState.FontSize}}
		a.attach(p, in.Cols, in.Rows)
		return p, false, terminalState
	}
	return a.newEmptyPane(existingDir()), true, terminalState
}

// applySavedFont gives a restarted terminal the text size it was saved with.
func (a *App) applySavedFont(p *Pane, terminalState terminalplugin.Saved) {
	if terminalState.FontSize < 6 || terminalState.FontSize > 40 || p.terminalState() == nil {
		return
	}
	p.terminalState().FontSize = terminalState.FontSize
	font := termFont
	font.Size = p.terminalFontSize()
	if p.terminal() != nil {
		p.terminal().SetFont(font)
	}
}

func sortedInfos(m map[string]rex.SessionInfo) []rex.SessionInfo {
	out := make([]rex.SessionInfo, 0, len(m))
	for _, in := range m {
		out = append(out, in)
	}
	slices.SortFunc(out, func(a, b rex.SessionInfo) int { return a.Created.Compare(b.Created) })
	return out
}

// poll asks the server what runs in each session, every half second,
// until the window closes.
// startPoll follows the sessions of client's server until the window
// shows another machine.
func (a *App) startPoll(win *mygo.Window, client *rex.Client) {
	if a.pollStop != nil {
		close(a.pollStop)
	}
	stop := make(chan struct{})
	a.pollStop = stop
	name := a.currentMachine().Name
	go a.poll(win, client, stop, name)
}

func (a *App) poll(win *mygo.Window, client *rex.Client, stop <-chan struct{}, name string) {
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-client.Closed():
			win.Update(a.bumped(func() {
				if !a.quitting && a.client == client {
					if a.isRemote() {
						a.err = "Lost the connection to " + name + "."
					} else {
						a.err = "Lost the connection to the session server."
					}
				}
			}))
			return
		case <-tick.C:
		}
		infos, err := client.List()
		if err != nil {
			continue
		}
		byID := make(map[string]rex.SessionInfo, len(infos))
		for _, in := range infos {
			byID[in.ID] = in
		}
		win.Update(a.bumped(func() {
			if a.win == win && a.client == client {
				a.apply(byID)
			}
		}))
	}
}

// apply takes what the server said of the sessions.
func (a *App) apply(byID map[string]rex.SessionInfo) {
	for ti, t := range a.tabs {
		for _, p := range t.panes() {
			in, ok := byID[p.SID]
			if !ok {
				continue
			}
			was := p.info
			p.info = in
			// A program that reported its own status has said what it
			// did; the guess below is for those that don't.
			reported := len(p.statuses) > 0
			next := in.Status
			if !in.StatusTracked {
				next = p.localStatusList()
			}
			a.setStatuses(p, next)
			// A program that ran a while and finished out of sight
			// asks for attention.
			if !was.Idle && was.Program != "" && in.Idle && was.Program != in.Program {
				seen := ti == a.active && t.Focus == p && a.focusedWin
				if !seen {
					p.attention = true
					p.attentionAt = time.Now()
				}
				if !reported && prefs.AgentNotify != agentNotifyOff && !a.focusedWin && time.Since(was.LastInput) > 8*time.Second {
					prog := programOf(was.Program)
					n := mygo.NewNotification(mygo.NotificationOptions{
						Title: prog.Name + " finished",
						Body:  "in " + shortDir(in.Dir),
					})
					n.Show()
				}
			}
			// The layout keeps which agent runs, to start it again after a
			// restart.
			if was.Dir != in.Dir || was.Program != in.Program || was.Idle != in.Idle {
				a.changed()
			}
		}
	}
	a.flushReports()
	a.syncBadge()
	a.syncEvents()
	if a.saveDue && time.Since(a.lastSave) > time.Second {
		a.save()
	}
}

// laterService queues a menu action without keeping a build context.
func (a *App) laterService(fn func()) {
	a.later(fn)
}

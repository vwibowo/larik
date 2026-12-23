package tui

import (
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"larik/internal/theme"
)

const maxMessageCopyBytes = 1 << 20

type messageSelection struct {
	block             *block
	menu, confirmEdit bool
	action            int
	note              string
}
type messageReview struct {
	vp                viewport.Model
	title, text, note string
	renderedWidth     int
}
type messageAction struct{ id, label, detail string }

// messageDoubleClick is the longest gap between two clicks that open a message's menu.
const messageDoubleClick = 500 * time.Millisecond

// messageTap remembers the last completed click on a message, so a second click on it can open the menu.
type messageTap struct {
	block *block
	at    time.Time
}
type messagePress struct {
	x, y, offset, width, height int
	block                       *block
	action                      string
	dragged                     bool
}

func messageRole(b *block) string {
	switch b.k {
	case kUser:
		return "Your prompt"
	case kAssistant:
		return "Assistant"
	case kToolGroup:
		return "Tool group"
	case kTool:
		return "Tool"
	case kOutput:
		return "Output"
	case kError:
		return "Error"
	default:
		return "Notice"
	}
}
func selectableMessage(b *block) bool { return b.group != nil || strings.TrimSpace(b.text) != "" }

// Hit testing uses the same physical rows as the soft-wrapped viewport, including
// cached tool/prose spacers. Selection never changes the transcript or its cache.
func messageRows(text string, width int) int {
	width = max(1, width)
	rows := 0
	for _, line := range strings.Split(text, "\n") {
		rows += max(1, (ansi.StringWidth(line)+width-1)/width)
	}
	return rows
}
func (m *model) messageSpan(target *block) (top, height int, ok bool) {
	for _, b := range m.blocks {
		h := messageRows(b.out, m.width)
		if b == target {
			return top, h, true
		}
		top += h
	}
	return 0, 0, false
}
func (m *model) messageAt(y int) *block {
	if y < 0 || y >= m.vp.Height() {
		return nil
	}
	row := m.vp.YOffset() + y
	for _, b := range m.blocks {
		h := messageRows(b.out, m.width)
		if row < h {
			if !selectableMessage(b) {
				return nil
			}
			// Whitespace-only boundary rows are deliberately not clickable.
			for _, line := range strings.Split(b.out, "\n") {
				n := messageRows(line, m.width)
				if row < n {
					if strings.TrimSpace(ansi.Strip(ansi.Cut(line, row*m.width, (row+1)*m.width))) != "" {
						return b
					}
					return nil
				}
				row -= n
			}
			return nil
		}
		row -= h
	}
	return nil // in-progress assistant text is not a completed message yet
}
func (m *model) clearMessageUI() {
	m.messages = nil
	m.messageReview = nil
	m.messagePress = nil
	m.escAt = time.Time{} // an action close must not arm the double-Esc rewind gesture
}
func (m *model) selectMessages() {
	if m.pick != nil || m.permPick != nil {
		return
	}
	m.toolsPane = nil
	m.statusPane = nil
	for i := len(m.blocks) - 1; i >= 0; i-- {
		if selectableMessage(m.blocks[i]) {
			m.messages = &messageSelection{block: m.blocks[i]}
			m.revealMessage()
			return
		}
	}
}
func (m *model) revealMessage() {
	if m.messages == nil {
		return
	}
	if top, h, ok := m.messageSpan(m.messages.block); ok {
		if top < m.vp.YOffset() {
			m.vp.SetYOffset(top)
		} else if top+h > m.vp.YOffset()+m.vp.Height() {
			m.vp.SetYOffset(top + min(h, m.vp.Height()) - m.vp.Height())
		}
	}
}
func (m *model) moveMessage(direction int) {
	if m.messages == nil {
		return
	}
	index := -1
	for i, b := range m.blocks {
		if b == m.messages.block {
			index = i
			break
		}
	}
	if index < 0 {
		m.clearMessageUI()
		return
	}
	for i := index + direction; i >= 0 && i < len(m.blocks); i += direction {
		if selectableMessage(m.blocks[i]) {
			m.messages = &messageSelection{block: m.blocks[i]}
			m.revealMessage()
			return
		}
	}
}
func (m *model) messageActions() []messageAction {
	if m.messages == nil {
		return nil
	}
	if m.messages.confirmEdit {
		return []messageAction{{"keep-draft", "Keep current draft", "leave the unsent text unchanged"}, {"replace-draft", "Replace draft", "load this prompt; Enter sends later"}}
	}
	b := m.messages.block
	actions := []messageAction{{"review", "Review", "read-only full text; no model request"}, {"copy", "Copy message", "terminal clipboard (OSC52)"}}
	if b.group != nil {
		label := "Expand group"
		if b.group.expanded {
			label = "Collapse group"
		}
		actions = append(actions, messageAction{"toggle", label, "show or hide completed calls"}, messageAction{"tools", "View tool details", "inspect retained inputs and results"}, messageAction{"commands", "Copy commands", "all retained commands in this group"}, messageAction{"output", "Copy output", "all retained output in this group"})
	} else if b.k == kUser {
		actions = append(actions, messageAction{"edit", "Edit & resend", "load into input; Enter sends later"})
	} else if b.k == kTool && b.extra != "" {
		actions = append(actions, messageAction{"commands", "Copy command", "full retained command"})
	}
	return actions
}
func messageText(b *block) string {
	if b.group != nil {
		return b.group.summary() + "\n\n" + toolGroupDetails(b.group)
	}
	if b.k == kTool && b.extra != "" {
		return b.text + "\n\n" + b.extra
	}
	return b.text
}
func messageCopyText(b *block, action string) string {
	if action == "copy" {
		return toolMultiline(messageText(b))
	}
	if b.group == nil {
		if action == "commands" {
			return toolMultiline(b.extra)
		}
		return toolMultiline(b.text)
	}
	var parts []string
	for _, c := range b.group.calls {
		text := c.command
		if action == "output" {
			text = c.result
		}
		if text != "" {
			parts = append(parts, toolMultiline(text))
		}
	}
	return strings.Join(parts, "\n\n")
}
func (m *model) copyMessageText(text string) tea.Cmd {
	note := "Copy sent via OSC52; Review enables manual text selection."
	if text == "" {
		note = "Nothing retained to copy."
	} else if len(text) > maxMessageCopyBytes {
		note = "Too large for OSC52 copy; use Review and native text selection."
	}
	if m.messages != nil {
		m.messages.note = note
	}
	if m.messageReview != nil {
		m.messageReview.note = note
	}
	if text == "" || len(text) > maxMessageCopyBytes {
		return nil
	}
	// OSC52 writes only on an explicit copy action. There is no reliable success
	// acknowledgement; Review disables mouse capture for a native-selection fallback.
	return tea.SetClipboard(text)
}
func (m *model) activateMessageAction(action string) tea.Cmd {
	if m.messages == nil {
		return nil
	}
	b := m.messages.block
	switch action {
	case "review":
		v := viewport.New()
		title := messageRole(b)
		if b.group != nil {
			title += " snapshot"
		}
		m.messageReview = &messageReview{vp: v, title: title, text: toolMultiline(messageText(b))}
	case "copy", "commands", "output":
		return m.copyMessageText(messageCopyText(b, action))
	case "toggle":
		if b.group != nil {
			b.group.expanded = !b.group.expanded
			m.invalidateGroup(b)
			m.messages.note = "Group updated."
		}
	case "tools":
		for i, g := range m.toolGroups() {
			if g == b {
				m.clearMessageUI()
				m.openTools()
				if m.toolsPane != nil {
					m.toolsPane.selected = i
				}
				break
			}
		}
	case "edit", "replace-draft":
		if b.k != kUser {
			return nil
		}
		if m.running {
			m.messages.note = "Wait until this task ends before editing an earlier prompt."
			return nil
		}
		if action == "edit" && m.ta.Value() != "" && m.ta.Value() != b.text {
			m.messages.confirmEdit = true
			m.messages.action = 0
			return nil
		}
		m.ta.SetValue(b.text)
		m.ta.CursorEnd()
		m.hi = len(m.hist)
		m.clearMessageUI()
		return m.ta.Focus()
	case "keep-draft":
		m.messages.confirmEdit = false
		m.messages.action = 0
		m.messages.note = "Current draft kept."
	}
	return nil
}
func (m *model) messageMenuWindow() (top, rows int) {
	actions := m.messageActions()
	if len(actions) == 0 {
		return 0, 0
	}
	m.messages.action = max(0, min(m.messages.action, len(actions)-1))
	rows = min(len(actions), max(1, m.height-8))
	top = max(0, min(m.messages.action-rows/2, len(actions)-rows))
	return top, rows
}
func (m *model) messageMenuHeight() int { _, rows := m.messageMenuWindow(); return rows + 4 }
func (m *model) messageMenuView() string {
	actions := m.messageActions()
	top, rows := m.messageMenuWindow()
	width := max(1, m.width-4)
	clip := func(s string) string { return ansi.Truncate(s, width, "…") }
	head := "Message actions · " + messageRole(m.messages.block)
	if m.messages.confirmEdit {
		head = "Replace your unsent draft?"
	}
	hint := "↑↓ choose · Enter pick · Esc back"
	if m.width < 60 {
		hint = "↑↓ · Enter · Esc"
	}
	lines := []string{accent.Render(clip(head)), dim.Render(clip(hint))}
	for i := top; i < top+rows; i++ {
		prefix := "  "
		if i == m.messages.action {
			prefix = "▸ "
		}
		row := prefix + actions[i].label
		if m.width >= 72 {
			row += "  " + actions[i].detail
		}
		row = clip(row)
		if i == m.messages.action {
			row = accent.Render(row)
		} else {
			row = dim.Render(row)
		}
		lines = append(lines, row)
	}
	return boxSty.Width(m.width).Render(strings.Join(lines, "\n"))
}
func (m *model) selectedMessagesView() string {
	view := m.vp.View()
	if m.messages == nil {
		return view
	}
	top, h, ok := m.messageSpan(m.messages.block)
	if !ok {
		return view
	}
	lines := strings.Split(view, "\n")
	highlight := theme.Selection()
	for i := range lines {
		row := m.vp.YOffset() + i
		if row >= top && row < top+h && strings.TrimSpace(ansi.Strip(lines[i])) != "" {
			lines[i] = highlight.Render(lines[i])
		}
	}
	return strings.Join(lines, "\n")
}
func (m *model) messageSelectionHint() string {
	s := m.messages
	if s.note != "" {
		return s.note
	}
	if s.menu {
		return "↑↓ actions · Enter · Esc"
	}
	if m.width < 60 {
		return "↑↓ select · Enter · Esc"
	}
	return "↑↓ messages · Enter actions · r review · c copy · Esc type"
}
func (m *model) messageReviewView() tea.View {
	p := m.messageReview
	hint := []string{"Native text selection enabled · c copy (OSC52) · Esc back"}
	if m.width < 64 {
		hint = []string{"c copy (OSC52) · Esc back", "Native text selection enabled"}
	}
	if m.width < 32 {
		hint = []string{"c copy · Esc back", "Native selection enabled"}
	}
	if p.note != "" {
		hint = append([]string{p.note}, hint...)
	}
	p.vp.SetWidth(max(1, m.width))
	p.vp.SetHeight(max(1, m.height-1-len(hint)))
	offset := p.vp.YOffset()
	if p.renderedWidth != m.width {
		p.vp.SetContent(lipgloss.NewStyle().Width(max(1, m.width)).Render(p.text))
		p.renderedWidth = m.width
	}
	p.vp.SetYOffset(offset)
	for i := range hint {
		hint[i] = dim.Render(ansi.Truncate(hint[i], m.width, "…"))
	}
	head := accent.Render(ansi.Truncate("Review · "+p.title+" · read only", m.width, "…"))
	v := tea.NewView(fitScreen(head+"\n"+p.vp.View()+"\n"+strings.Join(hint, "\n"), m.width, m.height))
	v.AltScreen, v.ReportFocus = true, true
	v.MouseMode = tea.MouseModeNone // enables terminal-native selection without fighting app mouse tracking
	return v
}
func (m *model) messageInput(msg tea.Msg) (tea.Cmd, bool) {
	if m.pick != nil {
		m.messagePress = nil
		return nil, false
	}
	if m.messageReview != nil {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			switch msg.String() {
			case "esc", "alt+esc":
				m.messageReview = nil
				return nil, true
			case "ctrl+g", "f6":
				m.clearMessageUI()
				return m.ta.Focus(), true
			case "c":
				return m.copyMessageText(m.messageReview.text), true
			case "ctrl+c":
				if m.running && m.cancel != nil {
					m.cancel()
					m.act = "interrupting…"
				} else {
					m.messageReview = nil
				}
				return nil, true
			}
			var cmd tea.Cmd
			m.messageReview.vp, cmd = m.messageReview.vp.Update(msg)
			return cmd, true
		case tea.MouseMsg, tea.PasteMsg:
			return nil, true
		}
		return nil, false
	}
	if msg, ok := msg.(tea.MouseMsg); ok {
		return m.messageMouse(msg)
	}
	if m.messages == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc", "alt+esc":
			if m.messages.confirmEdit {
				m.messages.confirmEdit = false
				m.messages.action = 0
			} else {
				m.clearMessageUI()
			}
			return m.ta.Focus(), true
		case "ctrl+g", "f6":
			m.clearMessageUI()
			return m.ta.Focus(), true
		case "ctrl+c":
			if m.running && m.cancel != nil {
				m.cancel()
				m.act = "interrupting…"
			} else {
				m.clearMessageUI()
			}
			return nil, true
		case "ctrl+o":
			m.clearMessageUI()
			m.openTools()
			return nil, true
		case "up", "down":
			direction := 1
			if msg.String() == "up" {
				direction = -1
			}
			if m.messages.menu {
				m.messages.action = max(0, min(m.messages.action+direction, len(m.messageActions())-1))
			} else {
				m.moveMessage(direction)
			}
			return nil, true
		case "pgup":
			m.vp.PageUp()
			return nil, true
		case "pgdown":
			m.vp.PageDown()
			return nil, true
		case "enter":
			if !m.messages.menu {
				m.messages.menu = true
				m.messages.action = 0
				m.layout()
				m.revealMessage()
				return nil, true
			}
			actions := m.messageActions()
			m.messages.action = max(0, min(m.messages.action, len(actions)-1))
			if len(actions) > 0 {
				return m.activateMessageAction(actions[m.messages.action].id), true
			}
			return nil, true
		case "r":
			if !m.messages.confirmEdit {
				return m.activateMessageAction("review"), true
			}
		case "c":
			if !m.messages.confirmEdit {
				return m.activateMessageAction("copy"), true
			}
		}
		return nil, true // selection keys never leak into the input draft
	case tea.PasteMsg:
		return nil, true
	}
	return nil, false // text, lifecycle, approvals and resizes keep reaching the model
}
func (m *model) menuActionAt(x, y int) string {
	if m.messages == nil || !m.messages.menu || x < 1 || x >= m.width-1 {
		return ""
	}
	top, rows := m.messageMenuWindow()
	row := y - (m.vp.Height() + 4) // activity row + border + title + help
	if row < 0 || row >= rows {
		return ""
	}
	actions := m.messageActions()
	return actions[top+row].id
}
func (m *model) messageMouse(msg tea.MouseMsg) (tea.Cmd, bool) {
	mouse := msg.Mouse()
	switch msg.(type) {
	case tea.MouseWheelMsg:
		m.messagePress = nil
		if mouse.Y >= m.vp.Height() {
			return nil, true
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return cmd, true
	case tea.MouseMotionMsg:
		if p := m.messagePress; p != nil && (p.x != mouse.X || p.y != mouse.Y) {
			p.dragged = true
		}
		return nil, true
	case tea.MouseClickMsg:
		m.messagePress = nil
		if mouse.Button != tea.MouseLeft || mouse.Mod != 0 {
			return nil, true
		}
		if mouse.X < 0 || mouse.X >= m.width || mouse.Y < 0 || mouse.Y >= m.height {
			return nil, true
		}
		action := m.menuActionAt(mouse.X, mouse.Y)
		b := m.messageAt(mouse.Y)
		if action != "" || b != nil {
			m.messagePress = &messagePress{x: mouse.X, y: mouse.Y, offset: m.vp.YOffset(), width: m.width, height: m.vp.Height(), block: b, action: action}
		} else if mouse.Y >= m.vp.Height() && action == "" && m.messages != nil && !m.messages.menu {
			m.clearMessageUI()
		}
		return nil, true
	case tea.MouseReleaseMsg:
		p := m.messagePress
		m.messagePress = nil
		if p == nil || p.dragged || mouse.Mod != 0 || (mouse.Button != tea.MouseLeft && mouse.Button != tea.MouseNone) || p.x != mouse.X || p.y != mouse.Y || p.offset != m.vp.YOffset() || p.width != m.width || p.height != m.vp.Height() {
			return nil, true
		}
		if p.action != "" {
			if action := m.menuActionAt(mouse.X, mouse.Y); action == p.action {
				for i, a := range m.messageActions() {
					if a.id == action {
						m.messages.action = i
						break
					}
				}
				return m.activateMessageAction(action), true
			}
		} else if b := m.messageAt(mouse.Y); b != nil && b == p.block {
			now := time.Now()
			if m.messageTap.block != b || now.Sub(m.messageTap.at) > messageDoubleClick {
				m.messageTap = messageTap{block: b, at: now}
				return nil, true
			}
			m.messageTap = messageTap{}
			m.messages = &messageSelection{block: b, menu: true}
			m.layout()
			m.revealMessage()
		}
		return nil, true
	}
	return nil, false
}

package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func messageTestModel(t *testing.T) (*model, *block, *block) {
	t.Helper()
	m, _, _ := newTestModel(t)
	m.resize(80, 28)
	m.blocks = nil
	m.md = nil
	user := m.add(kUser, "original prompt")
	assistant := m.add(kAssistant, "## Full response\n\nA response with `code` and 文🙂.")
	m.ta.SetValue("unsent draft")
	m.layout()
	return m, user, assistant
}
func messageClick(m *model, x, y int) tea.Cmd {
	m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
	_, cmd := m.Update(tea.MouseReleaseMsg{X: x, Y: y, Button: tea.MouseLeft})
	return cmd
}
func messageClickBlock(t *testing.T, m *model, b *block) {
	t.Helper()
	top, _, _ := m.messageSpan(b)
	m.vp.SetYOffset(top)
	for y := 0; y < m.vp.Height(); y++ {
		if m.messageAt(y) == b {
			messageClick(m, 3, y)
			messageClick(m, 3, y) // opening the menu takes a double click
			return
		}
	}
	t.Fatal("message not visible for click")
}
func TestMessageClickReviewAndDraftPreservation(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	originalItems := len(m.ag.Sess.Items)
	messageClickBlock(t, m, assistant)
	if m.messages == nil || !m.messages.menu || m.messages.block != assistant {
		t.Fatal("click did not open actions")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Message actions · Assistant") {
		t.Fatal("menu not rendered")
	}
	messageClick(m, 5, m.vp.Height()+4) // Review is the first action
	if m.messageReview == nil || m.messageReview.text != assistant.text {
		t.Fatal("review lost full raw message")
	}
	if m.View().MouseMode != tea.MouseModeNone {
		t.Fatal("Review does not permit native selection")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.messageReview != nil || m.messages == nil {
		t.Fatal("Review did not return to actions")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.messages != nil || m.ta.Value() != "unsent draft" || len(m.ag.Sess.Items) != originalItems {
		t.Fatal("review changed draft or conversation")
	}
}
func TestMessageKeyboardSelectionAndCopy(t *testing.T) {
	m, user, assistant := messageTestModel(t)
	m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.messages == nil || m.messages.block != assistant {
		t.Fatal("Ctrl+G did not select latest message")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if m.messages.block != user {
		t.Fatal("up did not select previous message")
	}
	m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
	m.Update(tea.PasteMsg{Content: "must not be sent"})
	if m.ta.Value() != "unsent draft" {
		t.Fatal("selection input leaked into draft")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	cmd, handled := m.messageInput(tea.KeyPressMsg{Code: 'c', Text: "c"})
	if !handled || cmd == nil || fmt.Sprint(cmd()) != assistant.text {
		t.Fatal("copy did not send original Markdown payload")
	}
	if !strings.Contains(m.messages.note, "OSC52") {
		t.Fatal("clipboard capability limitation not disclosed")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.messages != nil || m.ta.Value() != "unsent draft" {
		t.Fatal("Esc did not restore input")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.messages == nil {
		t.Fatal("F6 did not enter selection mode")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF6})
	if m.messages != nil {
		t.Fatal("F6 did not return to input")
	}
}
func TestMessageMouseDragWheelAndSpacersDoNotActivate(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	top, _, _ := m.messageSpan(assistant)
	y := top - m.vp.YOffset()
	m.Update(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft})
	if m.messages != nil {
		t.Fatal("actions activated on press instead of release")
	}
	m.Update(tea.MouseMotionMsg{X: 8, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft})
	if m.messages != nil {
		t.Fatal("drag activated menu")
	}
	m.Update(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft})
	m.Update(tea.MouseWheelMsg{Y: y, Button: tea.MouseWheelUp})
	m.Update(tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft})
	if m.messages != nil {
		t.Fatal("wheel gesture activated menu")
	}
	messageClick(m, 2, 0) // first prompt's blank separator
	if m.messages != nil {
		t.Fatal("blank boundary activated menu")
	}
	m.Update(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	m.Update(tea.MouseReleaseMsg{X: 4, Y: y, Button: tea.MouseLeft, Mod: tea.ModShift})
	if m.messages != nil {
		t.Fatal("modified native-selection click activated menu")
	}
}
func TestMessageHitTestingSoftWrapAndScroll(t *testing.T) {
	m, _, _ := messageTestModel(t)
	m.blocks = nil
	m.resize(24, 12)
	first := m.add(kInfo, strings.Repeat("界", 60)) // exercises viewport-level soft wrapping
	second := m.add(kAssistant, "target response")
	first.out = strings.Repeat("界", 60)
	first.w = m.width // force viewport-level wrapping, not renderBlock wrapping
	m.layout()
	m.vp.GotoTop()
	if got := m.messageAt(3); got != first {
		t.Fatal("soft-wrapped row hit wrong block")
	}
	top, _, _ := m.messageSpan(second)
	if top != 5 {
		t.Fatalf("wide-rune rows counted incorrectly: %d", top)
	}
	m.vp.SetYOffset(top)
	for y := 0; y < m.vp.Height(); y++ {
		if m.messageAt(y) == second {
			messageClick(m, 2, y)
			messageClick(m, 2, y)
			break
		}
	}
	if m.messages == nil || m.messages.block != second {
		t.Fatal("scrolled click hit wrong message")
	}
	if _, _, ok := m.messageSpan(m.messages.block); !ok {
		t.Fatal("selection disappeared")
	}
	checkScreen(t, m.View().Content, 24, 12)
}
func TestMessageEditResendRequiresExplicitDraftReplacement(t *testing.T) {
	m, user, _ := messageTestModel(t)
	m.messages = &messageSelection{block: user, menu: true}
	items := len(m.ag.Sess.Items)
	m.activateMessageAction("edit")
	if !m.messages.confirmEdit || m.ta.Value() != "unsent draft" {
		t.Fatal("edit overwrote draft without confirmation")
	}
	if m.messageActions()[0].id != "keep-draft" {
		t.Fatal("replacement confirmation has unsafe default")
	}
	m.activateMessageAction("keep-draft")
	if m.ta.Value() != "unsent draft" || m.messages.confirmEdit {
		t.Fatal("keep draft did not preserve input")
	}
	m.activateMessageAction("edit")
	m.activateMessageAction("replace-draft")
	if m.messages != nil || m.ta.Value() != user.text || m.running || len(m.ag.Sess.Items) != items {
		t.Fatal("edit sent a request or did not restore prompt")
	}
}
func TestMessageToolActionsAndCopies(t *testing.T) {
	m, _, _ := messageTestModel(t)
	emitTool(m, "a", "running", "inspect source", "")
	emitTool(m, "a", "completed", "", "output one")
	emitTool(m, "b", "running", "run tests", "")
	emitTool(m, "b", "failed", "", "output two")
	m.layout()
	b := m.toolGroups()[0]
	m.messages = &messageSelection{block: b, menu: true}
	cmd := m.activateMessageAction("commands")
	if cmd == nil || fmt.Sprint(cmd()) != "printf hello\n\nprintf hello" {
		t.Fatal("copy commands mixed in output")
	}
	cmd = m.activateMessageAction("output")
	if cmd == nil || fmt.Sprint(cmd()) != "output one\n\noutput two" {
		t.Fatal("copy output mixed in commands")
	}
	m.activateMessageAction("toggle")
	m.layout()
	if !b.group.expanded || !strings.Contains(m.messageActions()[2].label, "Collapse") {
		t.Fatal("toggle did not expand group")
	}
	m.activateMessageAction("tools")
	if m.toolsPane == nil || m.messages != nil || m.toolsPane.selected != 0 {
		t.Fatal("tool details opened wrong group")
	}
}
func TestMessagePermissionPriorityAndCancellation(t *testing.T) {
	m, user, _ := messageTestModel(t)
	m.messages = &messageSelection{block: user, menu: true}
	m.activateMessageAction("review")
	m.running = true
	cancelled := false
	m.cancel = func() { cancelled = true }
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	if !cancelled {
		t.Fatal("review blocked cancellation")
	}
	m.Update(permissionMsg{desc: "synthetic approval", reply: make(chan bool, 1)})
	if m.messages != nil || m.messageReview != nil || m.permPick == nil {
		t.Fatal("message UI obscured approval")
	}
	m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	if m.messages != nil {
		t.Fatal("selection stole permission focus")
	}
}
func TestMessageReviewResizeCopyLimitAndCache(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	m.messages = &messageSelection{block: assistant, menu: true}
	m.activateMessageAction("review")
	for _, size := range [][2]int{{80, 24}, {40, 20}, {24, 12}} {
		m.resize(size[0], size[1])
		view := m.View()
		checkScreen(t, view.Content, size[0], size[1])
		if !strings.Contains(view.Content, "Esc") {
			t.Fatal("review hid exit control")
		}
		if m.messageReview.text != assistant.text {
			t.Fatal("resize changed snapshot")
		}
	}
	if cmd := m.copyMessageText(strings.Repeat("x", maxMessageCopyBytes+1)); cmd != nil || !strings.Contains(m.messageReview.note, "Too large") {
		t.Fatal("oversized copy was silently truncated or emitted")
	}
}
func TestMessageSessionResetClearsReferences(t *testing.T) {
	m, user, _ := messageTestModel(t)
	m.messages = &messageSelection{block: user, menu: true}
	m.activateMessageAction("review")
	m.clearMessageUI()
	if m.messages != nil || m.messageReview != nil || m.messagePress != nil {
		t.Fatal("message references retained after reset")
	}
}

func TestMessageActionsNarrowLayoutsAndLiveEditGuard(t *testing.T) {
	m, user, assistant := messageTestModel(t)
	for _, b := range []*block{user, assistant} {
		m.messages = &messageSelection{block: b, menu: true}
		for _, size := range [][2]int{{80, 24}, {40, 20}, {24, 12}} {
			m.resize(size[0], size[1])
			view := m.View()
			checkScreen(t, view.Content, size[0], size[1])
			if !strings.Contains(view.Content, "Esc") {
				t.Fatal("narrow menu hid exit")
			}
		}
	}
	m.messages = &messageSelection{block: user, menu: true}
	m.running = true
	if cmd := m.activateMessageAction("edit"); cmd != nil || m.ta.Value() != "unsent draft" || m.messages.confirmEdit {
		t.Fatal("live edit guard altered input")
	}
	if !strings.Contains(m.messages.note, "Wait") {
		t.Fatal("live edit guard not explained")
	}
}

func TestMessagePressInvalidatedByResize(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	top, _, _ := m.messageSpan(assistant)
	m.Update(tea.MouseClickMsg{X: 3, Y: top, Button: tea.MouseLeft})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 20})
	m.Update(tea.MouseReleaseMsg{X: 3, Y: top, Button: tea.MouseLeft})
	if m.messages != nil {
		t.Fatal("resize turned stale coordinates into a click")
	}
}

func TestMessageEscapeDoesNotArmRewind(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	m.escAt = time.Now()
	m.messages = &messageSelection{block: assistant, menu: true}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.messages != nil || !m.escAt.IsZero() {
		t.Fatal("closing message actions retained a rewind gesture")
	}
}

func TestMessageSelectionPausesLiveAutoFollow(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	m.selectMessages()
	if m.messages.block != assistant {
		t.Fatal("wrong initial selection")
	}
	before := m.vp.YOffset()
	m.Update(deltaMsg(strings.Repeat("incoming live output\n", 100)))
	if m.vp.YOffset() != before || m.messages.block != assistant {
		t.Fatal("live text pulled selection to the bottom")
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Full response") {
		t.Fatal("selected message was pushed off screen")
	}
}

func TestMessageSingleClickDoesNotOpenMenu(t *testing.T) {
	m, _, assistant := messageTestModel(t)
	top, _, _ := m.messageSpan(assistant)
	y := top - m.vp.YOffset()
	messageClick(m, 4, y)
	if m.messages != nil {
		t.Fatal("single click opened the menu")
	}
	m.messageTap.at = m.messageTap.at.Add(-time.Second) // too slow to pair
	messageClick(m, 4, y)
	if m.messages != nil {
		t.Fatal("slow second click opened the menu")
	}
	messageClick(m, 4, y)
	if m.messages == nil || !m.messages.menu || m.messages.block != assistant {
		t.Fatal("double click did not open the menu")
	}
}

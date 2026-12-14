package tui

import (
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// maxConversationBytes bounds the printed conversation kept for scrolling;
// the oldest output is dropped past it. The session file keeps everything.
const maxConversationBytes = 2 << 20
const maxConversationRenderCacheBytes = 2 << 20
const maxRenderedWidthsPerOutput = 2

type conversationRenderer func(*model, int) string

type conversationOutput struct {
	text       string
	sourceSize int
	size       int
	render     conversationRenderer
	rendered   []renderedConversationOutput
	// prompt is set when the output shows one of your prompts, so a click
	// on it can open the prompt menu.
	prompt *promptRef
	// image is set when the output shows a picture, so a click can open it.
	image *inlineImage
	// card is set when the output is a tool card, so a click expands it.
	card *toolCard
	// firstLine and lines place the output in convLines.
	firstLine, lines int
}

type renderedConversationOutput struct {
	width int
	text  string
	used  uint64
}

// appendOutput adds already-rendered output to the conversation. Output is
// wrapped once here, so rendering a frame only touches the visible lines.
func (m *model) appendOutput(s string) {
	m.appendConversationOutput(conversationOutput{text: s, sourceSize: len(s), size: len(s)})
}

// appendRendered retains enough source to lay structured output such as
// markdown out again when the conversation column changes width.
func (m *model) appendRendered(msg renderedOutputMsg) {
	text := msg.text
	if msg.width != m.currentConversationWidth() {
		text = msg.render(m, m.currentConversationWidth())
	}
	m.appendConversationOutput(conversationOutput{text: text, sourceSize: msg.size, render: msg.render,
		prompt: msg.prompt, image: msg.image, card: msg.card})
}

func (m *model) appendConversationOutput(out conversationOutput) {
	if width := m.currentConversationWidth(); m.convWidth != width {
		m.rewrapConversationWidth(width)
	}
	out.measure()
	m.outputs = append(m.outputs, out)
	m.outputBytes += out.size
	if m.outputBytes > maxConversationBytes {
		drop := 0
		for m.outputBytes > maxConversationBytes*3/4 && drop < len(m.outputs)-1 {
			m.outputBytes -= m.outputs[drop].size
			m.forgetRenderedConversationOutput(&m.outputs[drop])
			drop++
		}
		m.outputs = append([]conversationOutput(nil), m.outputs[drop:]...)
		m.rewrapConversation()
		return
	}
	m.outputs[len(m.outputs)-1].place(&m.convLines, m.convWidth)
	m.setConversation()
}

// place wraps the output onto the end of lines and records where it sits.
func (o *conversationOutput) place(lines *[]string, width int) {
	wrapped := wrapOutput(o.text, width)
	o.firstLine, o.lines = len(*lines), len(wrapped)
	*lines = append(*lines, wrapped...)
}

// outputAt returns the output shown on conversation line n, or nil.
func (m *model) outputAt(n int) *conversationOutput {
	for i := len(m.outputs) - 1; i >= 0; i-- {
		o := &m.outputs[i]
		if n >= o.firstLine && n < o.firstLine+o.lines {
			return o
		}
		if n >= o.firstLine+o.lines {
			return nil
		}
	}
	return nil
}

// restyleOutput renders one output again in place, for a change that
// keeps its size, such as highlighting a prompt; anything else re-wraps
// the whole conversation.
func (m *model) restyleOutput(o *conversationOutput) {
	if o == nil || o.render == nil {
		return
	}
	m.outputBytes -= o.size
	m.forgetRenderedConversationOutput(o)
	o.renderAt(m, m.convWidth)
	m.outputBytes += o.size
	wrapped := wrapOutput(o.text, m.convWidth)
	if len(wrapped) != o.lines || o.firstLine+o.lines > len(m.convLines) {
		m.rewrapConversation()
		return
	}
	copy(m.convLines[o.firstLine:], wrapped)
	m.setConversation()
}

func (o *conversationOutput) renderAt(m *model, width int) string {
	if o.render != nil {
		if cached, ok := m.cachedConversationOutput(o, width); ok {
			o.text = cached
		} else {
			o.text = o.render(m, width)
			m.cacheConversationOutput(o, width, o.text)
		}
	}
	o.measure()
	return o.text
}

// measure counts a card by what it was made from, so expanding one never
// pushes older output out of the conversation.
func (o *conversationOutput) measure() {
	if o.card != nil {
		o.size = o.sourceSize
		return
	}
	o.size = max(o.sourceSize, len(o.text))
}

// rewrapConversation re-wraps all output for the current layout.
func (m *model) rewrapConversation() {
	m.rewrapConversationWidth(m.currentConversationWidth())
}

// resizeSettle is how long a window must keep its size before the
// conversation is re-wrapped to it.
const resizeSettle = 100 * time.Millisecond

// resizeSettledMsg ends the resize that set resizeGen to gen.
type resizeSettledMsg struct{ gen int }

func (m *model) rewrapConversationWidth(width int) {
	m.convWidth = width
	m.outputBytes = 0
	for i := range m.outputs {
		m.outputs[i].renderAt(m, width)
		m.outputBytes += m.outputs[i].size
	}
	if m.outputBytes > maxConversationBytes {
		drop := 0
		for m.outputBytes > maxConversationBytes*3/4 && drop < len(m.outputs)-1 {
			m.outputBytes -= m.outputs[drop].size
			m.forgetRenderedConversationOutput(&m.outputs[drop])
			drop++
		}
		m.outputs = append([]conversationOutput(nil), m.outputs[drop:]...)
	}
	m.convLines = m.convLines[:0]
	for i := range m.outputs {
		m.outputs[i].place(&m.convLines, width)
	}
	m.setConversation()
}

func (m *model) resetConversation() {
	m.outputs, m.outputBytes, m.convLines = nil, 0, nil
	m.inline.reset()
	m.grouped = nil // calls from the conversation that was cleared
	m.timeline = timeline{}
	m.renderedConversationBytes = 0
	m.renderedConversationClock = 0
	m.promptMenu = nil  // its prompt is no longer on screen
	m.clearSuggestion() // it followed from what was on screen
	m.setConversation()
	m.view.GotoTop() // a scrolled-up viewport would sit past the empty content
}

func (m *model) cachedConversationOutput(o *conversationOutput, width int) (string, bool) {
	for i := range o.rendered {
		if o.rendered[i].width == width {
			m.renderedConversationClock++
			o.rendered[i].used = m.renderedConversationClock
			return o.rendered[i].text, true
		}
	}
	return "", false
}

func (m *model) cacheConversationOutput(o *conversationOutput, width int, text string) {
	if len(text) == 0 || len(text) > maxConversationRenderCacheBytes {
		return
	}
	for i := range o.rendered {
		if o.rendered[i].width == width {
			m.removeRenderedConversationOutput(o, i)
			break
		}
	}
	for len(o.rendered) >= maxRenderedWidthsPerOutput {
		oldest := 0
		for i := 1; i < len(o.rendered); i++ {
			if o.rendered[i].used < o.rendered[oldest].used {
				oldest = i
			}
		}
		m.removeRenderedConversationOutput(o, oldest)
	}
	if !m.evictRenderedConversationOutputs(m.renderedConversationBytes + len(text) - maxConversationRenderCacheBytes) {
		return
	}
	m.renderedConversationClock++
	o.rendered = append(o.rendered, renderedConversationOutput{width: width, text: text, used: m.renderedConversationClock})
	m.renderedConversationBytes += len(text)
}

func (m *model) removeRenderedConversationOutput(o *conversationOutput, index int) {
	m.renderedConversationBytes -= len(o.rendered[index].text)
	o.rendered = append(o.rendered[:index], o.rendered[index+1:]...)
}

func (m *model) forgetRenderedConversationOutput(o *conversationOutput) {
	for _, cached := range o.rendered {
		m.renderedConversationBytes -= len(cached.text)
	}
	o.rendered = nil
}

// evictRenderedConversationOutputs frees at least need bytes of cached
// renders, least recently used first, in one pass over the conversation.
// It reports whether that much could be freed.
func (m *model) evictRenderedConversationOutputs(need int) bool {
	if need <= 0 {
		return true
	}
	type entry struct {
		output *conversationOutput
		used   uint64
	}
	var entries []entry
	for i := range m.outputs {
		for _, r := range m.outputs[i].rendered {
			entries = append(entries, entry{&m.outputs[i], r.used})
		}
	}
	sort.Slice(entries, func(a, b int) bool { return entries[a].used < entries[b].used })
	for _, e := range entries {
		if need <= 0 {
			break
		}
		for k, r := range e.output.rendered {
			if r.used == e.used {
				need -= len(r.text)
				m.removeRenderedConversationOutput(e.output, k)
				break
			}
		}
	}
	return need <= 0
}

func (m *model) clearRenderedConversationOutputs() {
	for i := range m.outputs {
		m.outputs[i].rendered = nil
	}
	m.renderedConversationBytes = 0
}

func (m *model) setConversation() {
	atBottom := m.view.AtBottom()
	// Clip capacity so later appends never write into the viewport's slice.
	m.view.SetContentLines(m.convLines[:len(m.convLines):len(m.convLines)])
	if atBottom {
		m.view.GotoBottom()
	}
}

func wrapOutput(s string, width int) []string {
	return strings.Split(ansi.Wrap(s, max(width, 1), ""), "\n")
}

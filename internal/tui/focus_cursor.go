package tui

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

// Text fields draw their own cursor, as styled text the terminal can't tell
// from any other, so a terminal or Larik Desktop pane can't stop it
// blinking when it loses the focus. The fields hold it still themselves
// while the terminal reports it is unfocused. They keep keyboard focus.

// setFieldBlink makes a field's cursor blink or hold still. It returns the
// command that restarts blinking, if the field now blinks and has focus.
func setFieldBlink(f *textinput.Model, blink bool) tea.Cmd {
	st := f.Styles()
	if st.Cursor.Blink == blink {
		return nil
	}
	st.Cursor.Blink = blink
	f.SetStyles(st)
	if blink && f.Focused() {
		return f.Focus()
	}
	return nil
}

// syncFieldBlink applies blink to every field and batches the commands.
func syncFieldBlink(fields []*textinput.Model, blink bool) tea.Cmd {
	var cmds []tea.Cmd
	for _, f := range fields {
		if c := setFieldBlink(f, blink); c != nil {
			cmds = append(cmds, c)
		}
	}
	return tea.Batch(cmds...)
}

// wizardFields lists the connect wizard's fields.
func wizardFields(w *wizard) []*textinput.Model {
	if w == nil {
		return nil
	}
	out := make([]*textinput.Model, 0, len(w.fields))
	for i := range w.fields {
		out = append(out, &w.fields[i])
	}
	return out
}

// textFields lists the single-line fields open in the TUI: /config and its
// editors, the /routing budget and the connect wizard.
func (m *model) textFields() []*textinput.Model {
	out := wizardFields(m.wizard)
	if w := m.routing; w != nil {
		for i := range w.fields {
			out = append(out, &w.fields[i])
		}
	}
	if s := m.settings; s != nil {
		fields := []*textinput.Model{s.input}
		if s.rules != nil {
			fields = append(fields, s.rules.input)
		}
		if s.display != nil {
			fields = append(fields, s.display.input)
		}
		if s.keybindings != nil {
			fields = append(fields, s.keybindings.input)
		}
		if s.endpoint != nil {
			fields = append(fields, s.endpoint.input)
		}
		if s.lsp != nil {
			fields = append(fields, s.lsp.input)
		}
		if s.models != nil {
			fields = append(fields, s.models.input)
		}
		if s.hooks != nil {
			fields = append(fields, s.hooks.input)
		}
		if s.mcp != nil {
			fields = append(fields, s.mcp.input)
		}
		for _, f := range fields {
			if f != nil {
				out = append(out, f)
			}
		}
	}
	return out
}

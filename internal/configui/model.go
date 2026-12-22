// Package configui provides the same configuration editor for /config and the
// config-only CLI. It never sends field input to the agent or chat history.
package configui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"larik-rook/internal/catalog"
	"larik-rook/internal/config"
	"larik-rook/internal/theme"
)

type Options struct {
	Home, Workdir string
	Standalone    bool
	Runtime       *config.Config
	RuntimeSource string
	OnSave        func(config.Document) // called on the UI goroutine, after a successful save
	// Login is optional. Notify must not contain tokens. Network work is cancellable.
	Login          func(context.Context, func(string)) error
	Logout         func(context.Context) error
	OnClose        func()
	LaunchDocument config.Document
	Sources        map[string]string
}
type row struct {
	id, label, detail string
	action            func()
}
type screen struct {
	title, help string
	rows        []row
	selection   int
	filter      string
	search      bool
}
type edit struct {
	field     config.Field
	input     textinput.Model
	area      textarea.Model
	rawText   bool
	rawLimit  int
	textDone  func(string)
	multiline bool
	done      func(any)
	cancel    func()
}
type saveMsg struct {
	snapshot config.Snapshot
	err      error
}
type actionMsg struct {
	err  error
	text string
}
type progressMsg string

var accent = theme.Accent()
var muted = theme.Muted()
var warning = theme.Warning()

// Model's entire draft is independent of the effective runtime configuration.
type Model struct {
	opt             Options
	baseline        config.Snapshot
	draft           config.Document
	loadErr         error
	page            screen
	stack           []screen
	editor          *edit
	width, height   int
	notice, problem string
	closed, busy    bool
	cancel          context.CancelFunc
	launchDocument  config.Document
	repair          bool
	closeNotified   bool
	pending         bool
	command         tea.Cmd
	loginMessages   chan tea.Msg
	detailView      *viewport.Model
	detailText      string
}

func New(opt Options) *Model {
	if opt.Home == "" {
		opt.Home = config.Home()
	}
	if opt.Workdir == "" {
		opt.Workdir, _ = os.Getwd()
	}
	s, e := config.Read(opt.Home)
	m := &Model{opt: opt, baseline: s, draft: s.Document.Clone(), launchDocument: s.Document.Clone(), loadErr: e, width: 80, height: 24}
	if opt.LaunchDocument != nil {
		m.launchDocument = opt.LaunchDocument.Clone()
		m.pending = config.NeedsRestart(m.launchDocument, s.Document)
	}
	if e != nil {
		m.problem = "Cannot load config.json. The original file has not been changed."
		m.recovery()
	} else {
		m.home()
	}
	return m
}
func (m *Model) Closed() bool  { return m.closed }
func (m *Model) Init() tea.Cmd { return textinput.Blink }
func (m *Model) Dirty() bool {
	return m.repair || len(config.Changed(m.baseline.Document, m.draft)) > 0
}
func (m *Model) Close() tea.Cmd {
	m.closed = true
	if !m.closeNotified {
		m.closeNotified = true
		if m.opt.OnClose != nil {
			m.opt.OnClose()
		}
	}
	if m.opt.Standalone {
		return tea.Quit
	}
	return nil
}
func (m *Model) push(s screen) { m.stack = append(m.stack, m.page); m.page = s; m.problem = "" }
func (m *Model) back() {
	if len(m.stack) > 0 {
		m.page = m.stack[len(m.stack)-1]
		m.stack = m.stack[:len(m.stack)-1]
		m.problem = ""
		if m.page.title == "Configuration" && m.loadErr == nil && !m.repair { // its summaries show the draft: redraw them
			sel, filter := m.page.selection, m.page.filter
			m.home()
			m.page.selection, m.page.filter = sel, filter
		}
	} else {
		m.requestClose()
	}
}
func (m *Model) requestClose() {
	if !m.Dirty() {
		m.closed = true
		return
	}
	m.push(screen{title: "Unsaved changes", help: "Your changes have not been written.", rows: []row{
		{label: "Keep editing", action: func() { m.back() }},
		{label: "Review & save", action: func() { m.review() }},
		{label: "Discard changes and close", action: func() { m.draft = m.baseline.Document.Clone(); m.repair = false; m.closed = true }},
	}})
}

// commonSections are the settings people change: they lead the home screen with their current values; everything
// else is one step further, under "More settings".
var commonSections = []string{"Provider & model", "Sandbox & environment", "Limits & commands"}

func (m *Model) home() {
	m.stack = nil
	m.page = screen{title: "Configuration", search: true, help: "Saved defaults, not this session. Enter opens · type to search all settings. Quick changes: /sandbox, /env, /approvals."}
	for _, sec := range commonSections {
		sec := sec
		m.page.rows = append(m.page.rows, row{id: sec, label: sec, detail: m.sectionSummary(sec), action: func() { m.section(sec) }})
	}
	m.page.rows = append(m.page.rows,
		row{label: "MCP servers", detail: "add, edit, rename, remove", action: m.mcpList},
		row{label: "Sign-in & API keys", detail: "credentials stay out of config.json", action: m.credentials},
		row{label: "Instructions, skills & trust", detail: "personal and project sources", action: m.content},
		row{label: "Review & save", detail: m.saveSummary(), action: m.review},
		row{label: "More settings…", detail: "connection, context, compaction, agents, storage, reset", action: m.more},
		row{label: "Close configuration", action: m.requestClose})
}

// saveSummary says whether there is anything to save.
func (m *Model) saveSummary() string {
	if n := len(config.Changed(m.baseline.Document, m.draft)); n > 0 {
		return fmt.Sprintf("%d unsaved change(s)", n)
	}
	return "nothing to save"
}

// sectionSummary is a section's current values on one line, so the home screen answers "what is it set to" without
// opening anything.
func (m *Model) sectionSummary(sec string) string {
	// Short words, not the full option labels: "network all", not "network All network access".
	raw := func(path, none string) string {
		f, ok := config.Find(path)
		if !ok {
			return "?"
		}
		v := m.draft.Value(f)
		switch x := v.(type) {
		case nil:
			return none
		case string:
			if x == "" {
				return none
			}
			return x
		case bool:
			if x {
				return "on"
			}
			return "off"
		}
		return fmt.Sprint(v)
	}
	switch sec {
	case "Provider & model":
		return raw("provider", "default") + " / " + raw("model", "default") + " · " + raw("mode", "build")
	case "Sandbox & environment":
		sandbox := "off"
		if config.Canonical("sandbox.mode", raw("sandbox.mode", "off")) == "project" {
			sandbox = "on"
		}
		return "sandbox " + sandbox + " · network " + raw("sandbox.network", "all") + " · env " + raw("bash_env.mode", "inherit")
	case "Limits & commands":
		cost := "no cost limit"
		if c := raw("max_cost_usd", ""); c != "" {
			cost = "cost limit $" + c
		}
		return "command timeout " + raw("bash_timeout_s", "default") + "s · " + cost
	}
	return fmt.Sprintf("%d settings", len(config.SectionFields(sec)))
}

// more is the rest: the sections people rarely open, and the housekeeping rows.
func (m *Model) more() {
	s := screen{title: "More settings", help: "Rarely needed. Enter opens · Esc goes back."}
	for _, sec := range config.Sections() {
		sec := sec
		common := false
		for _, c := range commonSections {
			common = common || c == sec
		}
		if !common {
			s.rows = append(s.rows, row{id: sec, label: sec, detail: m.sectionSummary(sec), action: func() { m.section(sec) }})
		}
	}
	s.rows = append(s.rows,
		row{label: "Storage locations", detail: "config, credentials, skills, sessions", action: m.storage},
		row{label: "Reload saved settings", detail: "discard draft only after confirmation", action: func() {
			m.confirm("Reload from disk?", "This discards your unsaved settings draft.", func() {
				snap, e := config.Read(m.opt.Home)
				if e != nil {
					m.problem = "Could not reload configuration; the draft is kept."
					return
				}
				m.baseline = snap
				m.repair = false
				m.loadErr = nil
				m.draft = snap.Document.Clone()
				m.home()
			})
		}},
		row{label: "Reset all configuration defaults", detail: "does not sign out, revoke trust, or delete files/sessions", action: func() {
			m.confirm("Reset all saved overrides?", "Credentials, trust, instructions, skills, and sessions stay unchanged. Review & save is still required.", func() { m.draft = config.Document{}; m.home() })
		}},
		row{label: "Done / back", action: m.back})
	m.push(s)
}
func (m *Model) recovery() {
	// Repair is explicit; the bad bytes remain the save baseline so external edits
	// still conflict. Never substitute defaults and save without a review.
	m.page = screen{title: "Configuration needs repair", help: filepath.Join(m.opt.Home, "config.json") + "\nUnknown keys, invalid JSON, or wrong types prevent loading. No file has been overwritten.", rows: []row{
		{label: "Retry loading", action: func() {
			s, e := config.Read(m.opt.Home)
			if e != nil {
				m.problem = "Still invalid. Repair the file or explicitly start a defaults draft."
				return
			}
			m.baseline = s
			m.draft = s.Document.Clone()
			m.loadErr = nil
			m.home()
		}},
		{label: "Start a defaults draft (replace only after review)", action: func() {
			m.confirm("Prepare a replacement?", "The invalid original stays on disk until you review and explicitly save the replacement.", func() {
				m.draft = config.Document{}
				m.repair = true
				m.loadErr = nil
				m.home()
			})
		}},
		{label: "Close", action: func() { m.closed = true }},
	}}
}
func (m *Model) section(sec string) {
	s := screen{title: sec, search: true, help: "Choose a step to edit. Changes remain in the draft until Review & save."}
	if sec == "Compaction" {
		s.help = "Wizard: early compaction → threshold → reply reserve → recent context. Off still allows overflow compaction. Delegated agents do not use this."
	}
	if sec == "Sandbox & environment" {
		s.help = "Quick changes without this screen: /sandbox, /env, /approvals. Changes take effect after restart; current protection does not change."
	}
	if sec == "Provider & model" {
		s.help = "Wizard: provider → model → authentication → startup mode. Use Advanced connection for endpoint/protocol overrides. Saving does not switch this conversation."
	}
	s.rows = append(s.rows, row{label: "Guided setup wizard…", action: func() { m.wizard(sec) }})
	for _, f := range config.SectionFields(sec) {
		f := f
		s.rows = append(s.rows, m.fieldRow(f))
	}
	s.rows = append(s.rows, row{label: "Reset this section to defaults", action: func() {
		m.confirm("Reset "+sec+"?", "Overrides in this section will be removed from the draft.", func() {
			for _, f := range config.SectionFields(sec) {
				m.draft.Remove(f.Path)
			}
			m.back()
			m.section(sec)
		})
	}}, row{label: "Done / back", action: m.back})
	m.push(s)
}
func (m *Model) fieldRow(f config.Field) row {
	v, explicit := m.draft.Get(f.Path)
	if !explicit {
		v = m.draft.Value(f)
	}
	detail := config.Summary(f, v)
	// The effect (restart, next task) matters once something is changed; before that it is noise on every row.
	if saved, ok := m.baseline.Document.Get(f.Path); ok != explicit || (ok && !config.Equal(saved, v)) {
		detail += " · changed, " + f.Effect
	}
	return row{id: f.Path, label: f.Label, detail: detail, action: func() { m.fieldMenu(m.draft, f, func() { m.refreshRows() }) }}
}
func (m *Model) refreshRows() {
	for i, r := range m.page.rows {
		if f, ok := config.Find(r.id); ok {
			m.page.rows[i] = m.fieldRow(f)
		}
	}
}
func (m *Model) visible() []row {
	f := strings.ToLower(m.page.filter)
	if m.page.title == "Configuration" && f != "" {
		var out []row
		for _, field := range config.Fields {
			if strings.Contains(strings.ToLower(field.Path+" "+field.Section+" "+field.Label+" "+field.Help), f) {
				out = append(out, m.fieldRow(field))
			}
		}
		for _, r := range m.page.rows {
			if strings.Contains(strings.ToLower(r.label+" "+r.detail), f) {
				out = append(out, r)
			}
		}
		return out
	}
	var out []row
	for _, r := range m.page.rows {
		if f == "" || strings.Contains(strings.ToLower(r.label+" "+r.detail+" "+r.id), f) {
			out = append(out, r)
		}
	}
	return out
}
func (m *Model) confirm(title, help string, yes func()) {
	m.push(screen{title: title, help: help, rows: []row{{label: "Cancel / keep editing", action: m.back}, {label: "Confirm", action: func() { m.back(); yes() }}}})
}
func (m *Model) fieldMenu(doc config.Document, f config.Field, after func()) {
	value, explicit := doc.Get(f.Path)
	if !explicit {
		value = doc.Value(f)
	}
	help := f.Help + "\nSaved/draft: " + config.Summary(f, value) + " · " + f.Effect + "\nSetting: " + f.Path
	if m.opt.Runtime != nil {
		b, _ := json.Marshal(m.opt.Runtime)
		r := config.Document{}
		_ = json.Unmarshal(b, &r)
		v, _ := r.Get(f.Path)
		source := m.opt.Sources[f.Path]
		if source == "" {
			source = "built-in default"
			if m.opt.Runtime.HasOverride(strings.Split(f.Path, ".")[0]) {
				source = "saved configuration"
			}
			if f.Path == "model" || f.Path == "context_window" || f.Path == "vision" {
				source = "catalog/agent or saved override"
			}
		}
		help += "\nRunning: " + config.Summary(f, v) + " (" + source + ")"
	}
	help += "\nDefault: " + config.Summary(f, config.DefaultsDocument().Value(f))
	s := screen{title: f.Label, help: help}
	// onDone returns to the owning section or wizard and refreshes its summaries.
	done := func(v any) { doc.Set(f.Path, v); m.back(); after() }
	reset := func() { doc.Remove(f.Path); m.back(); after() }
	if f.Kind == "provider" {
		m.providerMenu(doc, f, after)
		return
	}
	if f.Kind == "model" {
		m.modelMenu(doc, f, after)
		return
	}
	switch f.Kind {
	case "bool", "auto-bool", "sandbox":
		if f.Kind == "auto-bool" {
			s.rows = append(s.rows, row{label: "Automatic (model catalog)", action: func() { done(nil) }})
		}
		on, off := any(true), any(false)
		if f.Kind == "sandbox" {
			on, off = "project", "off"
		}
		s.rows = append(s.rows, row{label: "On", action: func() { done(on) }}, row{label: "Off", action: func() { done(off) }})
	case "choice", "reasoning":
		for _, o := range f.Choices {
			o := o
			s.rows = append(s.rows, row{label: o.Label, detail: o.Value, action: func() { done(o.Value) }})
		}
		if f.Kind == "reasoning" {
			s.rows = append(s.rows, row{label: "Do not send reasoning effort", action: func() { done("") }})
			s.rows = append(s.rows, row{label: "Custom value…", action: func() { m.input(f, value, done, func() {}) }})
		}
	case "list", "paths", "globs":
		s.rows = append(s.rows, row{label: "Edit rows…", action: func() { m.list(doc, f, value, after) }})
	case "map", "envmap":
		s.rows = append(s.rows, row{label: "Edit key/value rows…", action: func() { m.mapping(doc, f, value, after) }})
	default:
		label := "Edit value…"
		if f.Kind == "optional-int" || f.Kind == "money" || f.Kind == "turn-limit" || f.Kind == "output-limit" || f.Kind == "deadline" {
			label = "On — set limit…"
		}
		if f.Kind == "json" {
			label = "Edit JSON object…"
		}
		s.rows = append(s.rows, row{label: label, action: func() { m.input(f, value, done, func() {}) }})
		switch f.Kind {
		case "optional-int":
			s.rows = append(s.rows, row{label: "Off (provider/model default)", action: func() { done(nil) }})
		case "money":
			s.rows = append(s.rows, row{label: "Off (no cost limit)", action: func() { done(nil) }})
		case "deadline":
			s.rows = append(s.rows, row{label: "Off (no elapsed deadline)", action: func() { done(0) }})
		case "output-limit":
			s.rows = append(s.rows, row{label: "Off (no visible truncation)", action: func() { done(0) }})
		case "turn-limit":
			s.rows = append(s.rows, row{label: "Off (no turn limit)", action: func() { done(0) }})
		case "auto-int":
			s.rows = append(s.rows, row{label: "Automatic", action: func() { done(nil) }})
		}
	}
	s.rows = append(s.rows, row{label: "Use default (remove override)", action: reset}, row{label: "Back / cancel", action: m.back})
	m.push(s)
}
func (m *Model) input(f config.Field, value any, done func(any), cancel func()) {
	ti := textinput.New()
	ti.SetStyles(theme.TextInputStyles())
	ti.Placeholder = "e.g. " + f.Example
	ti.CharLimit = 0
	ti.SetWidth(max(10, m.width-6))
	ti.Focus()
	if f.Sensitive {
		ti.EchoMode = textinput.EchoPassword
		ti.EchoCharacter = '•'
	}
	if value != nil {
		s := fmt.Sprint(value)
		if f.Kind == "json" {
			b, _ := json.MarshalIndent(value, "", "  ")
			s = string(b)
		}
		ti.SetValue(s)
	}
	area := textarea.New()
	area.SetStyles(theme.TextAreaStyles())
	area.Placeholder = "e.g. " + f.Example
	area.ShowLineNumbers = true
	area.CharLimit = 0
	area.SetWidth(max(10, m.width-4))
	area.SetHeight(max(2, min(8, m.height-12)))
	area.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("enter", "shift+enter", "ctrl+j"))
	area.Focus()
	if value != nil && f.Kind == "json" {
		b, _ := json.MarshalIndent(value, "", "  ")
		area.SetValue(string(b))
	}
	m.editor = &edit{field: f, input: ti, area: area, multiline: f.Kind == "json", done: done, cancel: cancel}
	m.problem = ""
}
func (m *Model) providerMenu(doc config.Document, f config.Field, after func()) {
	s := screen{title: "Choose provider", search: true, help: "Saved default: " + config.Summary(f, doc.Value(f)) + "\n" + f.Help + "\nChanging provider clears model and connection overrides in the draft. Custom ACP is configured under Advanced connection and ACP agent."}
	if m.opt.Runtime != nil {
		s.help += "\nRunning provider: " + m.opt.Runtime.Provider + " (saving does not switch it)"
	}
	pick := func(id string) {
		old := doc.Value(config.Field{Path: "provider"})
		if old == id {
			m.back()
			after()
			return
		}
		doc.Set("provider", id)
		for _, p := range []string{"model", "api_type", "api_base", "api_key_env", "context_window"} {
			doc.Remove(p)
		}
		m.back()
		after()
	}
	s.rows = append(s.rows, row{label: "Antigravity (agy)", action: func() { pick("agy") }}, row{label: "Claude Code", action: func() { pick("claude-code") }})
	for _, p := range catalog.Providers() {
		id := string(p.ID)
		s.rows = append(s.rows, row{label: p.Name, detail: id, action: func() { pick(id) }})
	}
	s.rows = append(s.rows, row{label: "Custom ACP provider ID…", action: func() { m.input(f, nil, func(v any) { pick(v.(string)); doc.Set("api_type", "acp") }, func() {}) }}, row{label: "Use default provider", action: func() { doc.Remove("provider"); m.back(); after() }})
	m.push(s)
}
func (m *Model) modelMenu(doc config.Document, f config.Field, after func()) {
	s := screen{title: "Choose model", search: true, help: "Saved model default: " + config.Summary(f, doc.Value(f)) + "\n" + f.Help}
	if m.opt.Runtime != nil {
		s.help += "\nRunning model: " + m.opt.Runtime.Model + " (saving does not switch it)"
	}
	done := func(v any) { doc.Set(f.Path, v); m.back(); after() }
	s.rows = append(s.rows, row{label: "Provider default", action: func() { doc.Remove(f.Path); m.back(); after() }}, row{label: "Custom model ID…", action: func() { m.input(f, nil, done, func() {}) }})
	id, _ := doc.Value(config.Field{Path: "provider"}).(string)
	if id == "claude-code" {
		for _, id := range []string{"sonnet", "opus", "haiku"} {
			id := id
			s.rows = append(s.rows, row{label: id, action: func() { done(id) }})
		}
	}
	for _, p := range catalog.Providers() {
		if string(p.ID) != id {
			continue
		}
		for _, model := range p.Models {
			id := model.ID
			s.rows = append(s.rows, row{label: id, detail: model.Name, action: func() { done(id) }})
		}
	}
	m.push(s)
}
func toList(v any) []any {
	b, _ := json.Marshal(v)
	var xs []any
	_ = json.Unmarshal(b, &xs)
	if xs == nil {
		xs = []any{}
	}
	return xs
}
func toMap(v any) map[string]any {
	b, _ := json.Marshal(v)
	xs := map[string]any{}
	_ = json.Unmarshal(b, &xs)
	if xs == nil {
		xs = map[string]any{}
	}
	return xs
}
func (m *Model) list(doc config.Document, f config.Field, value any, after func()) {
	xs := toList(value)
	var draw func()
	draw = func() {
		s := screen{title: f.Label + " · rows", help: f.Help + "\nEdits are local until Done. Use one row per argument/path; spaces are not split."}
		for i, item := range xs {
			i := i
			s.rows = append(s.rows, row{label: fmt.Sprintf("%d. %v", i+1, item), action: func() {
				m.push(screen{title: "Edit row", rows: []row{
					{label: "Edit…", action: func() {
						sf := f
						sf.Kind = "literal"
						m.input(sf, xs[i], func(v any) { xs[i] = v; m.back(); draw() }, func() {})
					}},
					{label: "Move up", action: func() {
						if i > 0 {
							xs[i], xs[i-1] = xs[i-1], xs[i]
						}
						m.back()
						draw()
					}},
					{label: "Move down", action: func() {
						if i+1 < len(xs) {
							xs[i], xs[i+1] = xs[i+1], xs[i]
						}
						m.back()
						draw()
					}},
					{label: "Remove row", action: func() { xs = append(xs[:i], xs[i+1:]...); m.back(); draw() }},
				}})
			}})
		}
		s.rows = append(s.rows, row{label: "Add row…", action: func() {
			sf := f
			sf.Kind = "literal"
			m.input(sf, nil, func(v any) { xs = append(xs, v); draw() }, func() {})
		}}, row{label: "Done (update draft)", action: func() {
			if e := config.ValidateValue(f, xs); e != nil {
				m.problem = e.Error()
				return
			}
			doc.Set(f.Path, xs)
			m.back()
			m.back()
			after()
		}}, row{label: "Cancel row edits", action: m.back})
		m.page = s
	}
	m.push(screen{})
	draw()
}
func (m *Model) mapping(doc config.Document, f config.Field, value any, after func()) {
	entries := toMap(value)
	var draw func()
	draw = func() {
		s := screen{title: f.Label + " · key/value rows", help: f.Help + "\nValues are hidden. Edits are local until Done."}
		keys := []string{}
		for k := range entries {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			k := k
			s.rows = append(s.rows, row{label: k, detail: "••••", action: func() {
				m.push(screen{title: k, rows: []row{
					{label: "Replace value…", action: func() {
						sf := config.Field{Label: "Value for " + k, Kind: "literal", Example: "${MY_TOKEN} or literal value", Sensitive: true}
						m.input(sf, nil, func(v any) { entries[k] = v; m.back(); draw() }, func() {})
					}},
					{label: "Remove entry", action: func() { delete(entries, k); m.back(); draw() }},
				}})
			}})
		}
		s.rows = append(s.rows, row{label: "Add entry…", action: func() {
			sf := config.Field{Label: "New key", Kind: "text", Example: f.Example}
			m.input(sf, nil, func(v any) {
				k := v.(string)
				if _, ok := entries[k]; ok {
					m.problem = "That key already exists; edit it instead."
					return
				}
				if f.Kind == "envmap" && !config.ValidEnvName(k) {
					m.problem = "Use a variable name such as MY_TOKEN."
					return
				}
				vf := config.Field{Label: "Value for " + k, Kind: "literal", Example: "${MY_TOKEN} or literal value", Sensitive: true}
				m.input(vf, nil, func(v any) { entries[k] = v; draw() }, func() {})
			}, func() {})
		}}, row{label: "Done (update draft)", action: func() {
			if e := config.ValidateValue(f, entries); e != nil {
				m.problem = e.Error()
				return
			}
			doc.Set(f.Path, entries)
			m.back()
			m.back()
			after()
		}}, row{label: "Cancel key/value edits", action: m.back})
		m.page = s
	}
	m.push(screen{})
	draw()
}
func (m *Model) review() {
	if e := config.Validate(m.draft, m.opt.Home); e != nil {
		m.problem = e.Error()
		return
	}
	changes := config.Changed(m.baseline.Document, m.draft)
	s := screen{title: "Review & save", help: "Changes are saved defaults. Your conversation and provider do not switch.\n" + strings.Join(config.Risks(m.baseline.Document, m.draft), "\n")}
	for _, p := range changes {
		if p == "mcp_servers" {
			s.help += "\nMCP servers: next invocation; discovery notes refresh in new sessions" + m.mcpDiff()
			continue
		}
		f, ok := config.Find(p)
		if !ok {
			s.help += "\n" + p + ": saved group override removed or changed"
			continue
		}
		s.help += "\n" + f.Label + ": " + config.Summary(f, m.baseline.Document.Value(f)) + " → " + config.Summary(f, m.draft.Value(f)) + " · " + f.Effect
	}
	if m.repair {
		s.help += "\nReplace the invalid original config.json with this reviewed document."
	}
	if len(changes) == 0 && !m.repair {
		s.help += "\nNo unsaved changes."
	}
	s.rows = []row{{label: "Keep editing", action: m.back}, {label: "Read full change list & warnings", action: func() { m.details(s.help) }}}
	if len(changes) > 0 || m.repair {
		s.rows = append(s.rows, row{id: "save", label: "Confirm risks above & save", detail: "write config.json", action: m.save})
	}
	m.push(s)
}
func (m *Model) storage() {
	m.push(screen{title: "Storage locations", help: "Home: " + m.opt.Home + "\nconfig.json: saved defaults\nauth.json: private credentials\ntrusted.json: exact trusted folders\nAGENTS.md and skills/: personal instructions\nsessions/: conversations and outputs\n\nHome is selected before launch, not a live setting. Example:\nLARIK_ROOK_HOME=~/rook-profile larik-rook\nNo credentials or sessions are migrated automatically.", rows: []row{{label: "Back", action: m.back}}})
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(20, msg.Width)
		m.height = max(8, msg.Height)
		if m.detailView != nil {
			m.detailView.SetWidth(max(16, m.width-2))
			m.detailView.SetHeight(max(3, m.height-2))
			m.detailView.SetContent(lipgloss.NewStyle().Width(max(16, m.width-2)).Render(m.detailText))
		}
		if m.editor != nil {
			m.editor.input.SetWidth(max(10, m.width-6))
			m.editor.area.SetWidth(max(10, m.width-4))
			m.editor.area.SetHeight(max(2, min(12, m.height-10)))
		}
		return m, nil
	case saveMsg:
		m.busy = false
		m.notice = ""
		if msg.err != nil {
			m.problem = msg.err.Error()
			return m, nil
		}
		m.problem = ""
		m.baseline = msg.snapshot
		m.draft = msg.snapshot.Document.Clone()
		m.repair = false
		m.pending = false
		for _, p := range config.Changed(m.launchDocument, msg.snapshot.Document) {
			if f, ok := config.Find(p); ok && f.Effect == config.Restart {
				m.pending = true
				break
			}
		}
		if m.opt.OnSave != nil {
			m.opt.OnSave(m.draft.Clone())
		}
		m.notice = "Saved. Next-task settings apply when idle; connection, provider, agent and sandbox changes require restart. MCP changes apply next invocation."
		m.home()
		return m, nil
	case actionMsg:
		m.cancel = nil
		m.loginMessages = nil
		m.busy = false
		if m.page.title == "Sign-in & API keys" {
			state := m.credentialState()
			_, rest, _ := strings.Cut(m.page.help, "\n")
			m.page.help = state + "\n" + rest
		}
		m.notice = msg.text
		if msg.err != nil {
			m.notice = ""
			m.problem = "The action could not complete. Check sign-in/connectivity or file permissions; no secrets are shown."
		}
		return m, nil
	case progressMsg:
		m.notice = string(msg)
		if m.loginMessages != nil {
			ch := m.loginMessages
			return m, func() tea.Msg { return <-ch }
		}
		return m, nil
	case tea.KeyPressMsg:
		if m.busy {
			if msg.String() == "esc" || msg.String() == "ctrl+c" {
				if m.cancel != nil {
					m.cancel()
					m.notice = "Cancelling…"
				}
			}
			return m, nil
		}
		if m.detailView != nil {
			switch msg.String() {
			case "esc", "ctrl+c", "ctrl+f":
				m.detailView = nil
				return m, nil
			}
			var cmd tea.Cmd
			*m.detailView, cmd = m.detailView.Update(msg)
			return m, cmd
		}
		if m.editor != nil && msg.String() == "ctrl+f" {
			m.details(m.editor.field.Help + "\n" + m.problem)
			return m, nil
		}
		if m.editor != nil {
			cmd := m.editKey(msg)
			return m, tea.Batch(cmd, m.takeCommand())
		}
		switch msg.String() {
		case "ctrl+f":
			m.details(m.page.help + "\n" + m.notice + "\n" + m.problem)
		case "esc", "ctrl+c":
			m.back()
		case "up", "shift+tab":
			m.page.selection--
		case "down", "tab":
			m.page.selection++
		case "pgup":
			m.page.selection -= max(1, m.height-10)
		case "pgdown":
			m.page.selection += max(1, m.height-10)
		case "backspace":
			r := []rune(m.page.filter)
			if len(r) > 0 {
				m.page.filter = string(r[:len(r)-1])
				m.page.selection = 0
			}
		case "ctrl+u":
			m.page.filter = ""
			m.page.selection = 0
		case "space":
			if m.page.search {
				m.page.filter += " "
				m.page.selection = 0
				return m, nil
			}
			fallthrough
		case "enter":
			vis := m.visible()
			if len(vis) > 0 {
				m.page.selection = max(0, min(m.page.selection, len(vis)-1))
				vis[m.page.selection].action()
			}
		default:
			if m.page.search && msg.Text != "" {
				m.page.filter += msg.Text
				m.page.selection = 0
			}
		}
		m.page.selection = max(0, min(m.page.selection, len(m.visible())-1))
	case tea.MouseMsg:
		if m.detailView != nil {
			var cmd tea.Cmd
			*m.detailView, cmd = m.detailView.Update(msg)
			return m, cmd
		}
	case tea.PasteMsg:
		if m.busy || m.detailView != nil {
			return m, nil
		}
		if m.editor == nil {
			if m.page.search {
				m.page.filter += msg.Content
				m.page.selection = 0
			}
			return m, nil
		}
	}
	if m.closed {
		return m, m.Close()
	}
	if m.editor != nil {
		var cmd tea.Cmd
		if m.editor.multiline {
			m.editor.area, cmd = m.editor.area.Update(msg)
		} else {
			m.editor.input, cmd = m.editor.input.Update(msg)
		}
		return m, cmd
	}
	return m, m.takeCommand()
}
func (m *Model) editKey(msg tea.KeyPressMsg) tea.Cmd {
	e := m.editor
	if msg.String() == "esc" || msg.String() == "ctrl+c" {
		m.editor = nil
		m.problem = ""
		e.cancel()
		return nil
	}
	if msg.String() == "ctrl+s" || (!e.multiline && msg.String() == "enter") {
		text := e.input.Value()
		if e.multiline {
			text = e.area.Value()
		}
		if e.rawText {
			if len(text) > e.rawLimit {
				m.problem = fmt.Sprintf("File must fit within %d bytes.", e.rawLimit)
				return nil
			}
			m.editor = nil
			m.problem = ""
			e.textDone(text)
			return nil
		}
		v, err := config.ParseInput(e.field, text)
		if err != nil {
			m.problem = err.Error()
			return nil
		}
		m.editor = nil
		m.problem = ""
		e.done(v)
		return nil
	}
	var cmd tea.Cmd
	if e.multiline {
		e.area, cmd = e.area.Update(msg)
	} else {
		e.input, cmd = e.input.Update(msg)
	}
	return cmd
}
func (m *Model) View() tea.View {
	if m.detailView != nil {
		v := tea.NewView(accent.Render("Details · ↑↓/PgUp/PgDn · Esc back") + "\n" + m.detailView.View())
		v.AltScreen = true
		return v
	}
	width := max(16, m.width-4)
	clip := lipgloss.NewStyle().MaxWidth(width)
	wrap := lipgloss.NewStyle().Width(width)
	padY := 0
	if m.height >= 16 {
		padY = 1
	}
	available := m.height - 2*padY
	lines := []string{clip.Render(accent.Render(m.page.title))}
	if available >= 18 {
		lines = append(lines, clip.Render(muted.Render(filepath.Join(m.opt.Home, "config.json"))))
	}
	badge := fmt.Sprintf("%d unsaved changes", len(config.Changed(m.baseline.Document, m.draft)))
	if m.repair {
		badge = "Repair draft (not saved)"
	}
	if m.pending {
		badge += " · restart pending"
	}
	lines = append(lines, clip.Render(muted.Render(badge)))
	// Notifications get a bounded area so they never push focused controls offscreen.
	var notes []string
	message := m.problem
	if message == "" {
		message = m.notice
	}
	if message != "" {
		notes = strings.Split(wrap.Render(warning.Render(message)), "\n")
		if len(notes) > 2 {
			notes = notes[:2]
		}
	}
	footer := "↑↓ move · Enter choose · Esc back · Ctrl+F details"
	if m.editor != nil {
		e := m.editor
		lines = append(lines, clip.Render(accent.Render(e.field.Label)))
		help := strings.Split(wrap.Render(e.field.Help), "\n")
		n := max(0, min(len(help), (available-8)/3))
		lines = append(lines, help[:n]...)
		lines = append(lines, clip.Render(muted.Render("Example: "+e.field.Example)))
		if e.multiline {
			area := e.area
			area.SetHeight(max(1, available-len(lines)-len(notes)-1))
			lines = append(lines, strings.Split(area.View(), "\n")...)
			footer = "Ctrl+S done · Enter newline · Esc cancel"
		} else {
			lines = append(lines, e.input.View())
			footer = "Enter done · Esc cancel · Ctrl+F details"
		}
	} else {
		help := strings.Split(wrap.Render(m.page.help), "\n")
		n := max(0, min(len(help), (available-6-len(notes))/3))
		lines = append(lines, help[:n]...)
		if m.page.search {
			lines = append(lines, clip.Render(muted.Render("Search: ")+m.page.filter+"▏"))
		}
		vis := m.visible()
		sel := max(0, min(m.page.selection, len(vis)-1))
		budget := max(1, available-len(lines)-len(notes)-1)
		start := max(0, min(sel-budget/2, len(vis)-budget))
		for i := start; i < min(len(vis), start+budget); i++ {
			r := vis[i]
			prefix := "  "
			label := r.label
			if i == sel {
				prefix = accent.Render("› ")
				label = accent.Render(label)
			}
			line := prefix + label
			if r.detail != "" {
				line += "  " + muted.Render(r.detail)
			}
			lines = append(lines, clip.Render(line))
		}
		if len(vis) == 0 {
			lines = append(lines, "No matching settings.")
		}
	}
	lines = append(lines, notes...)
	lines = append(lines, clip.Render(muted.Render(footer)))
	// Bound pathological long labels or terminal sizes without overflowing the pane.
	if len(lines) > available {
		lines = lines[:available-1]
		lines = append(lines, clip.Render(muted.Render(footer)))
	}
	v := tea.NewView(lipgloss.NewStyle().Padding(padY, 2).Render(strings.Join(lines, "\n")))
	v.AltScreen = true
	return v
}

// Shutdown cancels background work when the embedding program exits.
func (m *Model) Shutdown() {
	if m.cancel != nil {
		m.cancel()
	}
}

// Run opens configuration without constructing a provider or creating a session.
func Run(ctx context.Context, opt Options) error {
	model := New(opt)
	defer func() {
		if model.cancel != nil {
			model.cancel()
		}
	}()
	p := tea.NewProgram(model, tea.WithContext(ctx))
	_, e := p.Run()
	return e
}

func (m *Model) takeCommand() tea.Cmd { cmd := m.command; m.command = nil; return cmd }
func (m *Model) details(text string) {
	vp := viewport.New()
	vp.SetWidth(max(16, m.width-2))
	vp.SetHeight(max(3, m.height-2))
	m.detailText = text
	vp.SetContent(lipgloss.NewStyle().Width(max(16, m.width-2)).Render(text))
	m.detailView = &vp
}

func (m *Model) save() {
	base, draft, home := m.baseline, m.draft.Clone(), m.opt.Home
	m.busy = true
	m.cancel = nil
	m.notice = "Saving…"
	m.command = func() tea.Msg { s, e := config.Save(home, base, draft); return saveMsg{s, e} }
}

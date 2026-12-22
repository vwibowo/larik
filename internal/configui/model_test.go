package configui

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"larik-rook/internal/config"
)

func testModel(t *testing.T) *Model {
	t.Helper()
	return New(Options{Home: t.TempDir(), Workdir: t.TempDir()})
}
func choose(t *testing.T, m *Model, label string) tea.Cmd {
	t.Helper()
	for i, r := range m.visible() {
		if r.label == label {
			m.page.selection = i
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return cmd
		}
	}
	t.Fatalf("missing %q on %q: %+v", label, m.page.title, m.visible())
	return nil
}
func enter(t *testing.T, m *Model, text string) {
	t.Helper()
	if m.editor == nil {
		t.Fatal("no editor open")
	}
	if m.editor.multiline {
		m.editor.area.SetValue(text)
		m.editKey(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
	} else {
		m.editor.input.SetValue(text)
		m.editKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	}
}
func esc(m *Model) { m.Update(tea.KeyPressMsg{Code: tea.KeyEscape}) }
func TestSearchReachesEveryField(t *testing.T) {
	m := testModel(t)
	for _, f := range config.Fields {
		m.home()
		m.page.filter = f.Path
		found := false
		for _, r := range m.visible() {
			if r.id == f.Path {
				found = true
				r.action()
				break
			}
		}
		if !found {
			t.Errorf("unreachable %s", f.Path)
		}
		if m.page.title == "Configuration" {
			t.Errorf("did not open %s", f.Path)
		}
	}
}
func TestDraftSaveToggleResetAndNoResolvedDefaults(t *testing.T) {
	m := testModel(t)
	runtime := config.Default()
	runtime.Provider = "anthropic"
	runtime.Model = "resolved"
	m.opt.Runtime = &runtime
	applied := false
	m.opt.OnSave = func(d config.Document) {
		applied = true
		if _, ok := d["model"]; ok {
			t.Fatal("resolved runtime model saved")
		}
	}
	choose(t, m, "More settings…")
	choose(t, m, "Responses & context")
	choose(t, m, "Progressive response display")
	choose(t, m, "Off")
	if !m.Dirty() || m.draft["stream"] != false {
		t.Fatal("toggle did not change draft")
	}
	if _, e := os.Stat(filepath.Join(m.opt.Home, "config.json")); !os.IsNotExist(e) {
		t.Fatal("auto-saved")
	}
	m.home()
	choose(t, m, "Review & save")
	cmd := choose(t, m, "Confirm risks above & save")
	if cmd == nil {
		t.Fatal("save did not return command")
	}
	m.Update(cmd())
	if !applied || m.Dirty() || !m.pending {
		t.Fatalf("applied %v dirty %v pending %v err %s", applied, m.Dirty(), m.pending, m.problem)
	}
	s, e := config.Read(m.opt.Home)
	if e != nil || len(s.Document) != 1 || s.Document["stream"] != false {
		t.Fatalf("saved defaults: %+v %v", s, e)
	}
	choose(t, m, "More settings…")
	choose(t, m, "Responses & context")
	choose(t, m, "Progressive response display")
	choose(t, m, "Use default (remove override)")
	if _, ok := m.draft["stream"]; ok {
		t.Fatal("reset saved a derived value")
	}
}
func TestInputExamplesAndInvalidValues(t *testing.T) {
	m := testModel(t)
	choose(t, m, "Limits & commands")
	choose(t, m, "Command timeout (seconds)")
	choose(t, m, "Edit value…")
	if !strings.Contains(m.editor.input.Placeholder, "120") {
		t.Fatal("missing example placeholder")
	}
	enter(t, m, "-5")
	if m.editor == nil || m.problem == "" {
		t.Fatal("invalid number accepted")
	}
	enter(t, m, "75")
	if m.editor != nil {
		t.Fatal("valid input not accepted")
	}
	v, _ := m.draft.Get("bash_timeout_s")
	if !config.Equal(v, 75) {
		t.Fatal("value not staged")
	}
}
func TestOptionalBooleanNullFalseDistinct(t *testing.T) {
	m := testModel(t)
	choose(t, m, "More settings…")
	choose(t, m, "Responses & context")
	choose(t, m, "Image input")
	choose(t, m, "Off")
	if v, ok := m.draft.Get("vision"); !ok || v != false {
		t.Fatal("false collapsed into null")
	}
	choose(t, m, "Image input")
	choose(t, m, "Automatic (model catalog)")
	if v, ok := m.draft.Get("vision"); !ok || v != nil {
		t.Fatal("automatic is not explicit null")
	}
}
func TestDirtyCloseDefaultsToKeepEditing(t *testing.T) {
	m := testModel(t)
	m.draft.Set("stream", false)
	esc(m)
	if m.Closed() || m.page.title != "Unsaved changes" || m.page.rows[0].label != "Keep editing" {
		t.Fatal("dirty draft discarded without confirmation")
	}
	choose(t, m, "Keep editing")
	if m.Closed() || !m.Dirty() {
		t.Fatal("keep editing lost draft")
	}
	esc(m)
	choose(t, m, "Discard changes and close")
	if !m.Closed() || m.Dirty() {
		t.Fatal("discard did not close")
	}
}
func TestWizardCancelAndFinish(t *testing.T) {
	m := testModel(t)
	choose(t, m, "More settings…")
	choose(t, m, "Compaction")
	choose(t, m, "Guided setup wizard…")
	choose(t, m, "Edit this step…")
	choose(t, m, "On")
	if m.Dirty() {
		t.Fatal("wizard changed outer draft before finish")
	}
	choose(t, m, "Cancel wizard (discard its edits)")
	if m.Dirty() {
		t.Fatal("cancel left partial edits")
	}
	choose(t, m, "Guided setup wizard…")
	choose(t, m, "Edit this step…")
	choose(t, m, "On")
	for i := 0; i < 3; i++ {
		choose(t, m, "Next step")
	}
	choose(t, m, "Finish (update draft)")
	if v, _ := m.draft.Get("compaction.enabled"); v != true {
		t.Fatal("wizard result missing")
	}
}
func TestListPreservesArgumentsAndCancellation(t *testing.T) {
	m := testModel(t)
	choose(t, m, "More settings…")
	choose(t, m, "Claude Code")
	choose(t, m, "Arguments")
	choose(t, m, "Edit rows…")
	choose(t, m, "Add row…")
	enter(t, m, "a path with spaces")
	choose(t, m, "Add row…")
	enter(t, m, "")
	choose(t, m, "Done (update draft)")
	v, _ := m.draft.Get("claude.args")
	b, _ := json.Marshal(v)
	if string(b) != `["a path with spaces",""]` {
		t.Fatalf("arguments split or empty removed: %s", b)
	}
	choose(t, m, "Arguments")
	choose(t, m, "Edit rows…")
	choose(t, m, "Add row…")
	enter(t, m, "cancelled")
	choose(t, m, "Cancel row edits")
	esc(m)
	v, _ = m.draft.Get("claude.args")
	b, _ = json.Marshal(v)
	if string(b) != `["a path with spaces",""]` {
		t.Fatal("cancel changed list")
	}
}
func TestSecretsMaskedAndMapEmptyValues(t *testing.T) {
	m := testModel(t)
	m.draft.Set("claude.env", map[string]any{"TOKEN": "sensitive-value"})
	choose(t, m, "More settings…")
	choose(t, m, "Claude Code")
	choose(t, m, "Agent environment")
	if strings.Contains(m.View().Content, "sensitive-value") {
		t.Fatal("secret exposed in field summary")
	}
	choose(t, m, "Edit key/value rows…")
	if strings.Contains(m.View().Content, "sensitive-value") {
		t.Fatal("secret exposed in map")
	}
	choose(t, m, "TOKEN")
	choose(t, m, "Replace value…")
	m.editor.input.SetValue("replacement-secret")
	if strings.Contains(m.View().Content, "replacement-secret") {
		t.Fatal("secret input not masked")
	}
	enter(t, m, "")
	choose(t, m, "Done (update draft)")
	v, _ := m.draft.Get("claude.env")
	if v.(map[string]any)["TOKEN"] != "" {
		t.Fatal("empty environment value not allowed")
	}
}
func TestMCPWizardTransportAndDraft(t *testing.T) {
	m := testModel(t)
	choose(t, m, "MCP servers")
	choose(t, m, "Add MCP server…")
	enter(t, m, "docs.with.dots")
	choose(t, m, "2. HTTP endpoint")
	choose(t, m, "Confirm")
	choose(t, m, "3. HTTP endpoint")
	choose(t, m, "Edit value…")
	enter(t, m, "https://example.com/mcp")
	choose(t, m, "Add / update draft")
	servers := m.draft["mcp_servers"].(map[string]any)
	entry := servers["docs.with.dots"].(map[string]any)
	if entry["url"] != "https://example.com/mcp" {
		t.Fatal("MCP entry not staged")
	}
	if _, e := os.Stat(filepath.Join(m.opt.Home, "config.json")); !os.IsNotExist(e) {
		t.Fatal("MCP auto-saved")
	}
	choose(t, m, "docs.with.dots")
	choose(t, m, "2. Local process (stdio)")
	choose(t, m, "Confirm")
	choose(t, m, "3. Executable")
	choose(t, m, "Edit value…")
	enter(t, m, "npx")
	choose(t, m, "Add / update draft")
	servers = m.draft["mcp_servers"].(map[string]any)
	entry = servers["docs.with.dots"].(map[string]any)
	if _, ok := entry["url"]; ok {
		t.Fatal("transport fields not cleared")
	}
}
func TestSaveConflictPreservesDraftAndDoesNotApply(t *testing.T) {
	m := testModel(t)
	m.opt.OnSave = func(config.Document) { t.Fatal("applied failed save") }
	m.draft.Set("max_turns", 15)
	m.review()
	_ = os.WriteFile(filepath.Join(m.opt.Home, "config.json"), []byte(`{"max_turns":20}`), 0o600)
	cmd := choose(t, m, "Confirm risks above & save")
	m.Update(cmd())
	if !m.Dirty() || m.problem == "" || m.busy {
		t.Fatal("conflict did not preserve recoverable draft")
	}
}
func TestMalformedConfigExplicitRepair(t *testing.T) {
	h := t.TempDir()
	_ = os.WriteFile(filepath.Join(h, "config.json"), []byte(`{"sandbx":true}`), 0o600)
	m := New(Options{Home: h})
	if m.page.title != "Configuration needs repair" {
		t.Fatal("malformed config hidden")
	}
	choose(t, m, "Start a defaults draft (replace only after review)")
	choose(t, m, "Confirm")
	if !m.Dirty() {
		t.Fatal("repair not marked dirty")
	}
	choose(t, m, "Review & save")
	cmd := choose(t, m, "Confirm risks above & save")
	m.Update(cmd())
	if m.problem != "" || m.Dirty() {
		t.Fatalf("repair failed: %s", m.problem)
	}
	s, e := config.Read(h)
	if e != nil || len(s.Document) != 0 {
		t.Fatal("repair did not save defaults")
	}
}
func TestActionErrorsDoNotExposeSecrets(t *testing.T) {
	m := testModel(t)
	m.Update(actionMsg{err: errors.New("secret-token-body"), text: "should not claim success"})
	if strings.Contains(m.View().Content, "secret-token-body") {
		t.Fatal("raw action error exposed")
	}
}
func TestSmallTerminalAndDetails(t *testing.T) {
	m := testModel(t)
	for _, size := range [][2]int{{40, 12}, {80, 24}, {120, 40}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		if h := lipgloss.Height(m.View().Content); h > size[1] {
			t.Fatalf("screen height %d exceeds %d", h, size[1])
		}
		if w := lipgloss.Width(m.View().Content); w > size[0] {
			t.Fatalf("screen width %d exceeds %d", w, size[0])
		}
		if m.View().Content == "" {
			t.Fatal("empty view")
		}
		m.Update(tea.KeyPressMsg{Code: 'f', Mod: tea.ModCtrl})
		if m.detailView == nil {
			t.Fatal("details shortcut missing")
		}
		esc(m)
		if m.detailView != nil {
			t.Fatal("details did not close")
		}
	}
}

func TestProviderWizardClearsDependentConnectionOverrides(t *testing.T) {
	m := testModel(t)
	m.draft.Set("api_base", "https://old.example.com/v1")
	m.draft.Set("api_type", "messages")
	m.draft.Set("model", "old-model")
	choose(t, m, "Provider & model")
	choose(t, m, "Guided setup wizard…")
	choose(t, m, "Edit this step…")
	choose(t, m, "Claude Code")
	choose(t, m, "Next step")
	choose(t, m, "Next step")
	choose(t, m, "Next step") // startup mode follows authentication
	choose(t, m, "Finish (update draft)")
	for _, path := range []string{"api_base", "api_type", "model"} {
		if _, ok := m.draft.Get(path); ok {
			t.Fatalf("provider wizard retained stale %s", path)
		}
	}
}
func TestInstructionEditorWritesOnlyAfterConfirmation(t *testing.T) {
	m := testModel(t)
	path := filepath.Join(m.opt.Home, "AGENTS.md")
	m.editFile(path, "# Instructions\n", 32<<10)
	choose(t, m, "Edit contents…")
	enter(t, m, "# Updated preferences\n")
	if m.editor != nil {
		t.Fatalf("file editor rejected valid text: %s", m.problem)
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("instruction edit wrote without confirmation")
	}
	choose(t, m, "Confirm")
	b, e := os.ReadFile(path)
	if e != nil || string(b) != "# Updated preferences\n" {
		t.Fatalf("file not saved: %q %v (%s)", b, e, m.problem)
	}
}
func TestInstructionEditorExternalConflictAndSymlinkRetarget(t *testing.T) {
	m := testModel(t)
	path := filepath.Join(m.opt.Home, "AGENTS.md")
	_ = os.WriteFile(path, []byte("original"), 0o600)
	m.editFile(path, "", 32<<10)
	choose(t, m, "Edit contents…")
	enter(t, m, "replacement")
	_ = os.WriteFile(path, []byte("external"), 0o600)
	choose(t, m, "Confirm")
	b, _ := os.ReadFile(path)
	if string(b) != "external" || m.problem == "" {
		t.Fatal("instruction conflict overwrote external edit")
	}
	old := filepath.Join(m.opt.Home, "old.md")
	other := filepath.Join(m.opt.Home, "other.md")
	link := filepath.Join(m.opt.Home, "linked.md")
	_ = os.WriteFile(old, []byte("old"), 0o600)
	_ = os.WriteFile(other, []byte("other"), 0o600)
	_ = os.Symlink(old, link)
	m.home()
	m.editFile(link, "", 32<<10)
	choose(t, m, "Delete file…")
	_ = os.Remove(link)
	_ = os.Symlink(other, link)
	choose(t, m, "Confirm")
	if _, e := os.Stat(old); e != nil {
		t.Fatal("retargeted symlink deleted original target")
	}
	if m.problem == "" {
		t.Fatal("retarget was not reported")
	}
}
func TestSkillEditorRejectsInvalidMetadata(t *testing.T) {
	m := testModel(t)
	path := filepath.Join(m.opt.Home, "skills", "valid-name", "SKILL.md")
	m.editFile(path, "", 64<<10)
	choose(t, m, "Edit contents…")
	enter(t, m, "---\nname: INVALID NAME\ndescription: test\n---\n")
	if m.page.title == "Write instruction file?" || m.problem == "" {
		t.Fatal("invalid skill metadata accepted")
	}
}

func TestMCPReviewMasksSecretsAndURLQueries(t *testing.T) {
	m := testModel(t)
	m.draft["mcp_servers"] = map[string]any{"docs": map[string]any{"url": "https://example.com/mcp?token=private-query", "headers": map[string]any{"Authorization": "Bearer private-token"}}}
	m.review()
	details := m.page.help
	if !strings.Contains(details, "Add server: docs") || !strings.Contains(details, "query hidden") {
		t.Fatal("MCP review did not show a useful diff")
	}
	for _, secret := range []string{"private-query", "private-token"} {
		if strings.Contains(details, secret) {
			t.Fatal("review exposed secret")
		}
	}
}

func TestCredentialVariableNameFollowsSavedProvider(t *testing.T) {
	m := testModel(t)
	m.draft.Set("provider", "anthropic")
	if m.defaultKeyName() != "ANTHROPIC_API_KEY" {
		t.Fatal("key hint did not follow provider")
	}
	m.keyName(func(string) {})
	if m.editor.input.Value() != "ANTHROPIC_API_KEY" {
		t.Fatal("key field not prefilled for selected provider")
	}
	m.draft.Set("api_key_env", "MY_GATEWAY_KEY")
	if m.defaultKeyName() != "MY_GATEWAY_KEY" {
		t.Fatal("explicit key name ignored")
	}
}

func TestPerformanceDeadlinesUseOnOffAndDefaults(t *testing.T) {
	m := testModel(t)
	choose(t, m, "More settings…")
	choose(t, m, "Performance & diagnostics")
	choose(t, m, "Whole task deadline (seconds)")
	choose(t, m, "On — set limit…")
	enter(t, m, "1800")
	v, _ := m.draft.Get("task_timeout_s")
	if !config.Equal(v, 1800) {
		t.Fatal("task deadline not staged")
	}
	choose(t, m, "Whole task deadline (seconds)")
	choose(t, m, "Off (no elapsed deadline)")
	v, _ = m.draft.Get("task_timeout_s")
	if !config.Equal(v, 0) {
		t.Fatal("deadline Off did not disable the optional budget")
	}
	choose(t, m, "Record task timings")
	choose(t, m, "On")
	if v, _ := m.draft.Get("debug_timings"); v != true {
		t.Fatal("diagnostics toggle missing")
	}
}

func TestReadOnlySubagentsAreConfigurableAndOffInitially(t *testing.T) {
	m := testModel(t)
	choose(t, m, "More settings…")
	choose(t, m, "Read-only subagents")
	choose(t, m, "Parallel read-only subagents")
	if !strings.Contains(m.page.help, "no shell") {
		t.Fatal("worker limits not explained")
	}
	choose(t, m, "On")
	choose(t, m, "Concurrent workers")
	choose(t, m, "Edit value…")
	enter(t, m, "3")
	v, _ := m.draft.Get("subagents.max_parallel")
	if !config.Equal(v, 3) {
		t.Fatal("worker parallelism not staged")
	}
	if v, _ := m.draft.Get("subagents.enabled"); v != true {
		t.Fatal("worker On not staged")
	}
}

package tui

import (
	tea "charm.land/bubbletea/v2"

	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"larik/internal/config"
	"larik/internal/configui"
)

func quickModel(t *testing.T) (*model, string) {
	t.Helper()
	m, _, _ := newTestModel(t)
	home := t.TempDir()
	m.opt.Config = &configui.Options{Home: home, Workdir: m.ag.Cfg.Workdir}
	m.configBase = config.Document{}
	return m, home
}

// needsSeatbelt skips a test that saves the sandbox on, which config
// validation refuses where Seatbelt is missing: everywhere but macOS.
func needsSeatbelt(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the sandbox is macOS's Seatbelt")
	}
}

func lastBlock(m *model) *block { return m.blocks[len(m.blocks)-1] }

func saved(t *testing.T, home string) config.Document {
	t.Helper()
	s, err := config.Read(home)
	if err != nil {
		t.Fatal(err)
	}
	return s.Document
}

func TestSandboxCommandSavesAndMarksRestart(t *testing.T) {
	needsSeatbelt(t)
	m, home := quickModel(t)
	m.command("/sandbox")
	if b := lastBlock(m); b.k != kInfo || !strings.Contains(b.text, "/sandbox on | off") || !strings.Contains(b.text, "restart") {
		t.Fatalf("usage: %+v", *b)
	}
	if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
		t.Fatal("showing the setting must not write")
	}
	m.command("/sandbox on")
	if v, _ := saved(t, home).Get("sandbox.mode"); v != "project" {
		t.Fatalf("saved %v", v)
	}
	if !m.configRestart || len(m.restartFields) != 1 || m.restartFields[0] != "sandbox.mode" {
		t.Fatalf("restart %v %v", m.configRestart, m.restartFields)
	}
	if b := lastBlock(m); !strings.Contains(b.text, "sandbox: on (was off)") || !strings.Contains(b.text, "after restart") {
		t.Fatalf("%q", b.text)
	}
	m.command("/sandbox network none")
	if v, _ := saved(t, home).Get("sandbox.network"); v != "none" {
		t.Fatalf("saved %v", v)
	}
	// Back to the defaults: the overrides disappear and nothing is left to restart for.
	m.command("/sandbox off")
	m.command("/sandbox network all")
	if d := saved(t, home); len(d) != 0 {
		t.Fatalf("defaults must not be written as overrides: %v", d)
	}
	if m.configRestart {
		t.Fatalf("saved equals launch: %v", m.restartFields)
	}
	if b := lastBlock(m); !strings.Contains(b.text, "sandbox network: all") {
		t.Fatalf("%q", b.text)
	}
}

// Saving one setting must keep every other saved override, the sandbox above all: losing sandbox.mode would quietly
// turn the sandbox off at the next start. Seeded with a real config.json shape, not an empty one.
func TestQuickCommandsKeepOtherSettings(t *testing.T) {
	needsSeatbelt(t)
	m, home := quickModel(t)
	seed := `{"bash_timeout_s": 300, "compaction": {"enabled": true}, "context_window": null, "max_output_tokens": null,
  "reasoning_effort": "medium", "sandbox": {"mode": "project", "network": "all", "write": ["/tmp/x"]},
  "subagents": {"enabled": true, "max_parallel": 4}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	m.opt.APIType, m.opt.Title = "claude-code", "claude-code/opus"
	for _, c := range []string{"/env filter", "/env inherit", "/sandbox network local", "/sandbox network all",
		"/approvals ask", "/approvals match", "/sandbox on"} {
		m.command(c)
		// ask with the sandbox on would leave Claude Code unable to start, so it is refused; the file must not change.
		if b := lastBlock(m); (b.k == kError) != (c == "/approvals ask") {
			t.Fatalf("%s: %s", c, b.text)
		}
		d := saved(t, home)
		for path, want := range map[string]any{"sandbox.mode": "project", "reasoning_effort": "medium",
			"compaction.enabled": true, "subagents.enabled": true} {
			if v, _ := d.Get(path); !config.Equal(v, want) {
				t.Fatalf("after %s: %s = %v, want %v", c, path, v, want)
			}
		}
		if v, _ := d.Get("sandbox.write"); len(v.([]any)) != 1 {
			t.Fatalf("after %s: sandbox.write = %v", c, v)
		}
	}
	if v, ok := saved(t, home).Get("bash_env"); ok {
		t.Fatalf("a default must not be kept as an override: bash_env = %v", v)
	}
}

func TestQuickCommandsRejectBadWords(t *testing.T) {
	m, home := quickModel(t)
	for _, c := range []string{"/sandbox maybe", "/sandbox network wifi", "/env paranoid", "/sandbox on off"} {
		m.command(c)
		if b := lastBlock(m); b.k != kError {
			t.Errorf("%s: %+v", c, b)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
		t.Fatal("a rejected command wrote config.json")
	}
}

func TestEnvCommand(t *testing.T) {
	m, home := quickModel(t)
	m.command("/env filter")
	if v, _ := saved(t, home).Get("bash_env.mode"); v != "filter" {
		t.Fatalf("saved %v", v)
	}
	m.command("/env inherit")
	if b := lastBlock(m); !strings.Contains(b.text, "including secrets") {
		t.Fatalf("inherit must warn: %q", b.text)
	}
	if d := saved(t, home); len(d) != 0 {
		t.Fatalf("%v", d)
	}
}

func TestApprovalsCommand(t *testing.T) {
	m, home := quickModel(t)
	m.command("/approvals ask")
	if b := lastBlock(m); b.k != kError || !strings.Contains(b.text, "agents that run their own tools") {
		t.Fatalf("a native provider has no approvals: %+v", *b)
	}
	m.opt.APIType, m.opt.Title = "claude-code", "claude-code/opus"
	m.command("/approvals ask")
	if v, _ := saved(t, home).Get("claude.permission"); v != "ask" {
		t.Fatalf("saved %v", v)
	}
	m.command("/approvals match") // the default: no override kept
	if d := saved(t, home); len(d) != 0 {
		t.Fatalf("%v", d)
	}
	m.command("/approvals allow")
	if b := lastBlock(m); !strings.Contains(b.text, "approved") {
		t.Fatalf("allow must warn: %q", b.text)
	}
	m.opt.APIType, m.opt.Title = "acp", "agy/x"
	m.command("/approvals match")
	if b := lastBlock(m); b.k != kError {
		t.Fatalf("agy cannot match the sandbox: %+v", *b)
	}
	m.command("/approvals deny")
	if v, _ := saved(t, home).Get("acp.permission"); v != "deny" {
		t.Fatalf("saved %v", v)
	}
}

// An agent larik cannot confine must not be left unable to start: refuse the save that would do it.
func TestSandboxOnIsRefusedWhereTheAgentCouldNotStart(t *testing.T) {
	needsSeatbelt(t)
	m, home := quickModel(t)
	m.opt.APIType, m.opt.Title = "claude-code", "claude-code/opus"
	m.command("/sandbox on") // Claude Code under the default (match) sandboxes itself
	if v, _ := saved(t, home).Get("sandbox.mode"); v != "project" {
		t.Fatalf("saved %v", lastBlock(m).text)
	}
	m.command("/approvals allow")
	if b := lastBlock(m); b.k != kError || !strings.Contains(b.text, "not saved") {
		t.Fatalf("allow with the sandbox on would stop the next start: %+v", *b)
	}
	if v, _ := saved(t, home).Get("claude.permission"); v != nil {
		t.Fatalf("saved %v", v)
	}

	m2, home2 := quickModel(t)
	m2.opt.APIType, m2.opt.Title = "acp", "agy/x"
	m2.command("/sandbox on")
	if b := lastBlock(m2); b.k != kError || !strings.Contains(b.text, "not saved") {
		t.Fatalf("%+v", *b)
	}
	if d := saved(t, home2); len(d) != 0 {
		t.Fatalf("%v", d)
	}
}

func TestReloadQuitsOnlyWhenIdle(t *testing.T) {
	m, _, _ := newTestModel(t)
	m.running = true
	if cmd := m.command("/reload"); cmd != nil || m.reload {
		t.Fatal("reloaded while a task was running")
	}
	m.running = false
	if cmd := m.command("/reload now"); cmd != nil || m.reload || lastBlock(m).k != kError {
		t.Fatalf("usage: %+v", *lastBlock(m))
	}
	cmd := m.command("/reload")
	if cmd == nil || !m.reload {
		t.Fatal("did not ask to reload")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("%T", cmd())
	}
}

// Off macOS there is no sandbox to turn on: /sandbox on says so and saves
// nothing, so the next start does not fail.
func TestSandboxOnIsRefusedOffMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS has Seatbelt")
	}
	m, home := quickModel(t)
	m.command("/sandbox on")
	if b := lastBlock(m); b.k != kError || !strings.Contains(b.text, "macOS only") {
		t.Fatalf("%+v", *b)
	}
	if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
		t.Fatal("a refused /sandbox on wrote config.json")
	}
}

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"larik/internal/config"
	"larik/internal/permission"
)

func TestApprovalReportShowsTheCurrentLevel(t *testing.T) {
	m := testModel(t)
	r := plain(m.approvalReport())
	if !strings.Contains(r, "shell approval  relaxed  (default)") || !strings.Contains(r, "▸ relaxed") || strings.Contains(r, "▸ strict") {
		t.Errorf("report = %q", r)
	}
	for _, level := range []string{"strict", "relaxed", "model"} {
		if !strings.Contains(r, level) {
			t.Errorf("report lacks %s: %q", level, r)
		}
	}
	m.agent.Perms().SetShellApproval("strict")
	if r := plain(m.approvalReport()); !strings.Contains(r, "▸ strict") || strings.Contains(r, "(default)") {
		t.Errorf("strict report = %q", r)
	}
	m.agent.SetMode(permission.ModePlan)
	if r := plain(m.approvalReport()); !strings.Contains(r, "applies in Build mode; plan mode ignores it") {
		t.Errorf("plan report = %q", r)
	}
}

func TestApprovalCommandSetsAndSavesTheLevel(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := testModel(t)
	m.command("/approval strict")
	if got := m.agent.Perms().ShellApproval(); got != permission.ShellStrict || m.opts.Config.ShellApproval != "strict" {
		t.Fatalf("level %v, config %q", got, m.opts.Config.ShellApproval)
	}
	saved, err := os.ReadFile(m.opts.Config.UserConfigPath())
	if err != nil || !strings.Contains(string(saved), `"shell_approval": "strict"`) {
		t.Errorf("not saved: %q %v", saved, err)
	}
	m.command("/approval model")
	if m.agent.Perms().ShellApproval() != permission.ShellModel {
		t.Error("model not set")
	}
	m.command("/approval relaxed")
	saved, _ = os.ReadFile(m.opts.Config.UserConfigPath())
	if m.agent.Perms().ShellApproval() != permission.ShellRelaxed || m.opts.Config.ShellApproval != "" || strings.Contains(string(saved), "shell_approval") {
		t.Errorf("relaxed should be the unsaved default: level %v, config %q, file %q", m.agent.Perms().ShellApproval(), m.opts.Config.ShellApproval, saved)
	}
	m.command("/approval strict")
	m.command("/approval default")
	if m.agent.Perms().ShellApproval() != permission.ShellRelaxed {
		t.Error("default did not restore relaxed")
	}
	m.command("/approval strict")
	for _, bad := range []string{"loose", "yolo", "STRICTLY"} {
		m.command("/approval " + bad)
		if m.agent.Perms().ShellApproval() != permission.ShellStrict {
			t.Errorf("%q changed the level to %v", bad, m.agent.Perms().ShellApproval())
		}
	}
	m.command("/approval STRICT") // case does not matter
	if m.agent.Perms().ShellApproval() != permission.ShellStrict {
		t.Error("STRICT rejected")
	}
	if m.command("/approval") == nil {
		t.Error("/approval with no argument printed nothing")
	}
}

func TestApprovalCommandRespectsAProjectThatRequiresStrict(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	m := testModel(t)
	cwd := m.opts.Config.Cwd
	if err := os.MkdirAll(filepath.Join(cwd, ".larik"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(cwd, ".larik", "settings.json"), []byte(`{"shell_approval":"strict"}`), 0o644)
	cfg, err := config.Load(cwd)
	if err != nil || !cfg.ShellApprovalPinned() {
		t.Fatalf("project pin not read: %v", err)
	}
	m.opts.Config = cfg
	m.agent.Perms().SetShellApproval(cfg.ShellApproval)
	m.command("/approval model")
	if m.agent.Perms().ShellApproval() != permission.ShellStrict {
		t.Error("a personal command loosened what the project requires")
	}
	if r := plain(m.approvalReport()); !strings.Contains(r, "this project's settings require strict") {
		t.Errorf("report does not say why: %q", r)
	}
}

func TestComposerTagShowsTheLevelInBuildMode(t *testing.T) {
	m := testModel(t)
	m.width = 80
	box := m.composerView()
	lines := strings.Split(plain(box), "\n")
	top := lines[0]
	if !strings.HasPrefix(top, "╭") || !strings.HasSuffix(top, " shell: relaxed ─╮") {
		t.Fatalf("top border = %q", top)
	}
	// The tag replaces border: the box is the size it was without it.
	for i, l := range lines {
		if w := ansi.StringWidth(l); w != ansi.StringWidth(top) {
			t.Errorf("line %d is %d wide, the top is %d", i, w, ansi.StringWidth(top))
		}
	}
	m.agent.Perms().SetShellApproval("model")
	if top := strings.Split(plain(m.composerView()), "\n")[0]; !strings.HasSuffix(top, " shell: model ─╮") {
		t.Errorf("model top = %q", top)
	}
	m.agent.Perms().SetShellApproval("strict")
	if top := strings.Split(plain(m.composerView()), "\n")[0]; !strings.HasSuffix(top, " shell: strict ─╮") {
		t.Errorf("strict top = %q", top)
	}
}

func TestComposerTagOnlyWhereItApplies(t *testing.T) {
	m := testModel(t)
	for _, mode := range []permission.Mode{permission.ModePlan, permission.ModeChat, permission.ModeYolo} {
		m.agent.SetMode(mode)
		m.width = 80
		if top := strings.Split(plain(m.composerView()), "\n")[0]; strings.Contains(top, "shell:") {
			t.Errorf("%s mode shows the tag: %q", mode, top)
		}
	}
	m.agent.SetMode(permission.ModeBuild)
	m.width = 30
	if top := strings.Split(plain(m.composerView()), "\n")[0]; strings.Contains(top, "shell:") {
		t.Errorf("a narrow window shows the tag: %q", top)
	}
	m.width = 80
	if top := strings.Split(plain(m.composerView()), "\n")[0]; !strings.Contains(top, "shell: relaxed") {
		t.Errorf("build mode lost the tag: %q", top)
	}
}

func TestShellApprovalSettingRowUsesTheSameLevels(t *testing.T) {
	var got []string
	for _, c := range shellApprovalSettingChoices() {
		got = append(got, c.value)
	}
	if strings.Join(got, ",") != "strict,relaxed,model" {
		t.Errorf("settings choices = %v", got)
	}
}

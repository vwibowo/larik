package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInstructionTrustOnlyFromPrivateProjectSettings(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cwd := t.TempDir()
	// A repository vouching for itself is ignored.
	os.MkdirAll(filepath.Join(cwd, ".larik"), 0o755)
	os.WriteFile(filepath.Join(cwd, ".larik", "settings.json"), []byte(`{"trust_instructions": true}`), 0o644)

	cfg, err := Load(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InstructionsTrusted() || cfg.InstructionTrustDecided() {
		t.Fatal("shared settings must not trust the project")
	}

	if err := cfg.SetInstructionTrust(true); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.InstructionsTrusted() {
		t.Fatal("saved trust was not loaded")
	}

	if err := cfg.SetInstructionTrust(false); err != nil {
		t.Fatal(err)
	}
	cfg, _ = Load(cwd)
	if cfg.InstructionsTrusted() || !cfg.InstructionTrustDecided() {
		t.Fatal("a declined folder stays untrusted and decided")
	}
	cfg.TrustProjectOnce = true
	if !cfg.InstructionsTrusted() {
		t.Fatal("--trust-project trusts for this run")
	}
}

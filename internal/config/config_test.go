package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnknownKeyIsAnError(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"sandbx":{"mode":"project"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(home); err == nil || !strings.Contains(err.Error(), "sandbx") {
		t.Fatalf("a mistyped key must be reported, got %v", err)
	}
}

func TestKnownKeysKeepDefaults(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"sandbox":{"mode":"project"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || cfg.Sandbox.Mode != "project" || cfg.BashTimeoutS != 120 {
		t.Fatalf("%+v %v", cfg, err)
	}
}

func TestACPSettingsAreKnownKeys(t *testing.T) {
	home := t.TempDir()
	body := `{"provider":"agy","acp":{"command":"agy","args":["acp"],"env":{"A":"b"},"permission":"allow"}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || cfg.ACP.Command != "agy" || cfg.ACP.Permission != "allow" || cfg.ACP.Env["A"] != "b" {
		t.Fatalf("%+v %v", cfg.ACP, err)
	}
}

func TestClaudeSettingsAreKnownKeys(t *testing.T) {
	home := t.TempDir()
	body := `{"provider":"claude-code","model":"sonnet","claude":{"command":"claude","args":["--add-dir","x"],"env":{"A":"b"},"permission":"deny"}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || cfg.Claude.Command != "claude" || cfg.Claude.Permission != "deny" || len(cfg.Claude.Args) != 2 || cfg.Claude.Env["A"] != "b" {
		t.Fatalf("%+v %v", cfg.Claude, err)
	}
}

func TestAllowAgentsIsAKnownSandboxKey(t *testing.T) {
	home := t.TempDir()
	body := `{"sandbox":{"mode":"project","allow_agents":true},"bash_env":{"mode":"filter"}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(home)
	if err != nil || !cfg.Sandbox.AllowAgents || cfg.Sandbox.Mode != "project" {
		t.Fatalf("%+v %v", cfg.Sandbox, err)
	}
}

func TestUnrestrictedDefaults(t *testing.T) {
	check := func(t *testing.T, cfg Config) {
		t.Helper()
		if cfg.Sandbox.Mode != "off" || cfg.Sandbox.Network != "all" || cfg.BashEnv.Mode != "inherit" {
			t.Fatalf("expected unrestricted defaults, got sandbox=%+v bash_env=%+v", cfg.Sandbox, cfg.BashEnv)
		}
	}
	t.Run("built-in", func(t *testing.T) { check(t, Default()) })
	t.Run("missing config", func(t *testing.T) {
		cfg, err := Load(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		check(t, cfg)
	})
	t.Run("empty config", func(t *testing.T) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{}`), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(home)
		if err != nil {
			t.Fatal(err)
		}
		check(t, cfg)
	})
	t.Run("editor defaults", func(t *testing.T) {
		cfg, err := DefaultsDocument().Config()
		if err != nil {
			t.Fatal(err)
		}
		check(t, cfg)
	})
}

func TestClaudeSandboxed(t *testing.T) {
	for _, c := range []struct {
		provider, perm, mode string
		want                 bool
	}{
		{"claude-code", "", "project", true},
		{"claude-code", "rook", "project", true},
		{"claude-code", "ask", "project", false},
		{"claude-code", "rook", "off", false},
		{"agy", "rook", "project", false},
	} {
		cfg := Default()
		cfg.Provider, cfg.Claude.Permission, cfg.Sandbox.Mode = c.provider, c.perm, c.mode
		if got := cfg.ClaudeSandboxed(); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

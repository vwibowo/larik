package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveManagedHooksOnly(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	for _, agent := range []string{"claude", "codex", "gemini"} {
		t.Run(agent, func(t *testing.T) {
			home := t.TempDir()
			path := HookPath(home, agent)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			original := `{"theme":"dark","hooks":{"Stop":[{"hooks":[{"type":"command","command":"'/usr/local/bin/larik' desktop hook ` + agent + ` Stop"},{"type":"command","command":"echo other"}]}]}}`
			if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
				t.Fatal(err)
			}
			installed, err := HookInstalled(home, agent)
			if err != nil || !installed {
				t.Fatalf("managed hook: %v %v", installed, err)
			}
			if err := RemoveHook(home, agent); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(got), "desktop hook "+agent) || !strings.Contains(string(got), "echo other") || !strings.Contains(string(got), "dark") {
				t.Fatalf("unrelated settings changed: %s", got)
			}
		})
	}
}

func TestRemoveHookPreservesUnownedPlugin(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	path := HookPath(home, "opencode")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("user plugin"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveHook(home, "opencode"); err == nil {
		t.Fatal("unowned plugin removed")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "user plugin" {
		t.Fatal("unowned plugin changed")
	}
}

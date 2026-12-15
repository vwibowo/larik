package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPersonalExcludesProjectLayers(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	personal := filepath.Join(configDir(), "config.json")
	if err := os.MkdirAll(filepath.Dir(personal), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(personal, []byte(`{"mode":"accept-edits"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	project := LocalSettingsPath(dir)
	if err := os.MkdirAll(filepath.Dir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project, []byte(`{"mode":"plan"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	user, err := LoadPersonal()
	if err != nil {
		t.Fatal(err)
	}
	effective, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if user.Mode != "accept-edits" || effective.Mode != "plan" {
		t.Fatalf("personal %q, effective %q", user.Mode, effective.Mode)
	}
}

func TestDefaultToolsArePersonal(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	personal := filepath.Join(configDir(), "config.json")
	write(personal, `{"default_tools":["mcp","lsp","lsp"]}`)
	// A shared project file can't change what the model reaches.
	write(filepath.Join(dir, ".larik", "settings.json"), `{"default_tools":["web"]}`)
	c, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.DefaultTools; len(got) != 2 || got[0] != "lsp" || got[1] != "mcp" {
		t.Errorf("default_tools = %v, want [lsp mcp]", got)
	}

	write(personal, `{"default_tools":["lsp","browser"]}`)
	if _, err := Load(dir); err == nil {
		t.Error("an unknown add-on in default_tools should be an error")
	}
}

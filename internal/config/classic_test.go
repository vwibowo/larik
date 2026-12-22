package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetAsideClassic(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return home
	}
	t.Run("earlier agent's file is renamed", func(t *testing.T) {
		home := write(t, `{"model": "anthropic/claude-opus-5", "providers": {}, "theme": "auto"}`)
		moved, err := SetAsideClassic(home)
		if err != nil || moved != filepath.Join(home, "config.json.old-larik") {
			t.Fatalf("moved %q, %v", moved, err)
		}
		if _, err := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(err) {
			t.Fatal("config.json is still there")
		}
		if _, err := Load(home); err != nil {
			t.Fatalf("Load after setting aside: %v", err)
		}
	})
	for _, body := range []string{`{"memory": {"enabled": false}}`, `{"editor_mode": "vim"}`, `{"audio": {}}`,
		`{"model": "x", "lsp": {}}`, `{"permissions": {}, "telemetry": false}`} {
		t.Run("earlier agent's file with only "+body+" is renamed", func(t *testing.T) {
			home := write(t, body)
			if moved, err := SetAsideClassic(home); err != nil || moved == "" {
				t.Fatalf("moved %q, %v", moved, err)
			}
		})
	}
	t.Run("no classic key is one this config reads", func(t *testing.T) {
		for _, k := range classicKeys {
			if _, err := decode([]byte(`{"` + k + `": null}`)); err == nil {
				t.Errorf("%q is read by this config, so a file with it is not the earlier agent's", k)
			}
		}
	})
	t.Run("own file stays", func(t *testing.T) {
		home := write(t, `{"model": "gpt-5", "mode": "plan"}`)
		if moved, err := SetAsideClassic(home); moved != "" || err != nil {
			t.Fatalf("moved %q, %v", moved, err)
		}
	})
	t.Run("own file with a mistake stays for Load to report", func(t *testing.T) {
		home := write(t, `{"modle": "gpt-5"}`)
		if moved, err := SetAsideClassic(home); moved != "" || err != nil {
			t.Fatalf("moved %q, %v", moved, err)
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if moved, err := SetAsideClassic(t.TempDir()); moved != "" || err != nil {
			t.Fatalf("moved %q, %v", moved, err)
		}
	})
	t.Run("an earlier set-aside is not overwritten", func(t *testing.T) {
		home := write(t, `{"providers": {}}`)
		if err := os.WriteFile(filepath.Join(home, "config.json.old-larik"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := SetAsideClassic(home); err == nil {
			t.Fatal("overwrote an earlier set-aside file")
		}
	})
}

func TestHomeFollowsLarikHomeThenXDG(t *testing.T) {
	t.Setenv("LARIK_HOME", "/x/home")
	if got := Home(); got != "/x/home" {
		t.Errorf("Home() = %q with LARIK_HOME", got)
	}
	t.Setenv("LARIK_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "/x/config")
	if got := Home(); got != filepath.Join("/x/config", "larik") {
		t.Errorf("Home() = %q with XDG_CONFIG_HOME", got)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "/h")
	if got := Home(); got != filepath.Join("/h", ".config", "larik") {
		t.Errorf("Home() = %q by default", got)
	}
}

func TestStateDirsCoverDesktop(t *testing.T) {
	t.Setenv("LARIK_HOME", "/x/home")
	t.Setenv("XDG_DATA_HOME", "/x/data")
	t.Setenv("LARIK_DESKTOP_DIR", "/x/desktop")
	got := StateDirs()
	want := []string{"/x/home", filepath.Join("/x/data", "larik"), "/x/desktop"}
	if len(got) != len(want) {
		t.Fatalf("StateDirs() = %q", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("StateDirs()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

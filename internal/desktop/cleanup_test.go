package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"larik/internal/larikdir"
)

func TestCleanupClassicOwnershipAndReport(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	managed := filepath.Join(home, ".agents", "skills", "larik-desktop")
	other := filepath.Join(home, ".agents", "skills", "larik-desktop-browser")
	for _, d := range []string{managed, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(managed, "SKILL.md"), []byte("<!-- Managed by Larik Desktop. -->"), 0o600)
	_ = os.WriteFile(filepath.Join(other, "SKILL.md"), []byte("user skill"), 0o600)
	app := filepath.Join(home, "Applications", "Larik.app", "Contents")
	_ = os.MkdirAll(app, 0o700)
	_ = os.WriteFile(filepath.Join(app, "Info.plist"), []byte("<string>dev.larik.desktop</string>"), 0o600)
	_ = os.MkdirAll(filepath.Join(app, "MacOS"), 0o700)
	_ = os.WriteFile(filepath.Join(app, "MacOS", "larik-desktop"), []byte("larik desktop"), 0o700)
	var report bytes.Buffer
	if err := CleanupClassic(&report, false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "found classic skill") || !strings.Contains(report.String(), "found classic launcher") {
		t.Fatal(report.String())
	}
	if _, err := os.Stat(filepath.Join(managed, "SKILL.md")); err != nil {
		t.Fatal("dry run removed skill")
	}
	report.Reset()
	if err := CleanupClassic(&report, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(managed, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatal("managed skill remains")
	}
	if _, err := os.Stat(filepath.Join(other, "SKILL.md")); err != nil {
		t.Fatal("unmanaged skill removed")
	}
	if _, err := os.Stat(filepath.Join(home, "Applications", "Larik.app")); !os.IsNotExist(err) {
		t.Fatal("classic launcher remains")
	}
}

func TestCleanupClassicActiveHostRefusal(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	// Match the classic host socket name without starting a host process.
	path := classicHostPathForTest(larikdir.Data())
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ln.Close(); os.Remove(path) }()
	stopped := make(chan bool, 1)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			var req struct {
				Op string `json:"op"`
			}
			_ = json.NewDecoder(conn).Decode(&req)
			if req.Op == "stop" {
				stopped <- true
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{"tabs": []map[string]any{{"exited": false}}})
			conn.Close()
		}
	}()
	managed := filepath.Join(home, ".agents", "skills", "larik-desktop")
	_ = os.MkdirAll(managed, 0o700)
	_ = os.WriteFile(filepath.Join(managed, "SKILL.md"), []byte("<!-- Managed by Larik Desktop. -->"), 0o600)
	var report bytes.Buffer
	err = CleanupClassic(&report, true, false)
	if err == nil || !strings.Contains(err.Error(), "active tabs") {
		t.Fatalf("refusal: %v", err)
	}
	select {
	case <-stopped:
		t.Fatal("stopped active host without force")
	default:
	}
	if _, err := os.Stat(filepath.Join(managed, "SKILL.md")); err != nil {
		t.Fatal("active-host refusal removed skill")
	}
	if err := CleanupClassic(&report, true, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("forced cleanup did not stop host")
	}
}

func classicHostPathForTest(dataDir string) string {
	sum := sha256.Sum256([]byte(dataDir))
	name := "larik-desktop-host-" + hex.EncodeToString(sum[:6]) + ".sock"
	dir := os.TempDir()
	if len(filepath.Join(dir, name)) > 100 && runtime.GOOS != "windows" {
		dir = "/tmp"
	}
	return filepath.Join(dir, name)
}

// TestCleanupClassicRemovesControlSkillsAndOldLauncher: the skills and
// launcher of the version before `larik desktop control` go; the current
// app and other skills stay.
func TestCleanupClassicRemovesControlSkillsAndOldLauncher(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	names := []string{"larik-native-browser", "larik-workspace", "larik-database"}
	for _, name := range append(names, "graphify") {
		dir := filepath.Join(home, ".agents", "skills", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: x\n---\n\n<!-- Managed by Larik Desktop. -->\n"), 0o600)
		_ = os.MkdirAll(filepath.Join(home, ".claude", "skills"), 0o700)
		if err := os.Symlink(dir, filepath.Join(home, ".claude", "skills", name)); err != nil {
			t.Fatal(err)
		}
	}
	launcher := func(name, bundle string) string {
		app := filepath.Join(home, "Applications", name)
		_ = os.MkdirAll(filepath.Join(app, "Contents", "MacOS"), 0o700)
		_ = os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte("<string>"+bundle+"</string>"), 0o600)
		_ = os.WriteFile(filepath.Join(app, "Contents", "MacOS", "larik-desktop"), []byte("larik desktop"), 0o700)
		return app
	}
	old := launcher("larik-desktop.app", "dev.larik.terminal")
	current := launcher("Larik Desktop.app", "dev.larik.desktop.panes")

	var report bytes.Buffer
	if err := CleanupClassic(&report, true, false); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(home, ".agents", "skills", name)); !os.IsNotExist(err) {
			t.Errorf("%s remains: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(home, ".claude", "skills", name)); !os.IsNotExist(err) {
			t.Errorf("%s link remains: %v", name, err)
		}
		if !strings.Contains(report.String(), "removed classic skill "+name) {
			t.Errorf("report misses %s: %s", name, report.String())
		}
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "graphify", "SKILL.md")); err != nil {
		t.Error("another skill was removed")
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("old larik-desktop.app remains")
	}
	if _, err := os.Stat(current); err != nil {
		t.Error("current Larik Desktop.app was removed")
	}
}

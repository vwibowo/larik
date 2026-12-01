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

	"larik/internal/config"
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
	path := classicHostPathForTest(config.DataDir())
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

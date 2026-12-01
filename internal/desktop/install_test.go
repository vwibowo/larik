package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstallLauncher(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no launcher here")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	bin := "/opt/it's here/larik"
	where, err := Install(bin)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "darwin" && filepath.Base(where) != "Larik Desktop.app" {
		t.Errorf("installed app: %s", where)
	}
	script := filepath.Join(where, "Contents", "MacOS", "larik-desktop")
	quoted := `'/opt/it'\''s here/larik'`
	if runtime.GOOS == "darwin" {
		// larik runs through a link in the bundle; the app has its icon.
		if dest, err := os.Readlink(filepath.Join(where, "Contents", "MacOS", "larik")); err != nil || dest != bin {
			t.Errorf("link: %q %v", dest, err)
		}
		if icon, err := os.ReadFile(filepath.Join(where, "Contents", "Resources", "larik.icns")); err != nil || string(icon[:4]) != "icns" {
			t.Errorf("icon: %v", err)
		}
		plist := filepath.Join(where, "Contents", "Info.plist")
		if out, err := exec.Command("plutil", "-extract", "CFBundleIdentifier", "raw", "-o", "-", plist).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "dev.larik.desktop.panes" {
			t.Errorf("bundle identifier: %q, %v", out, err)
		}
		if out, err := exec.Command("plutil", "-extract", "NSAppTransportSecurity.NSAllowsArbitraryLoadsInWebContent", "raw", "-o", "-", plist).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "true" {
			t.Errorf("browser HTTP transport policy: %q, %v", out, err)
		}
		quoted = `"$(cd "$(dirname "$0")" && pwd)/larik"`
	}
	if runtime.GOOS == "linux" {
		script = filepath.Join(home, ".local", "share", "larik", "larik-desktop")
		entry, _ := os.ReadFile(where)
		if !strings.Contains(string(entry), "Exec=\""+script+"\"") {
			t.Errorf("entry: %s", entry)
		}
	}
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), quoted) {
		t.Errorf("the script runs bin, quoted: %s", data)
	}
	// The script is valid shell.
	if out, err := exec.Command("sh", "-n", script).CombinedOutput(); err != nil {
		t.Errorf("sh -n: %v %s", err, out)
	}
	removed, err := Uninstall()
	if err != nil || len(removed) == 0 {
		t.Fatal(removed, err)
	}
	if _, err := os.Stat(where); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
}

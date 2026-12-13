//go:build darwin

package rex

import (
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
)

// Spawn opens a hidden helper app for the session server. Launch Services
// gives it a separate app coalition, so a normal Desktop Quit does not send
// SIGTERM to the server and its terminal sessions.
func Spawn() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	dir := Dir()
	app := filepath.Join(dir, "Session Server.app")
	macOS := filepath.Join(app, "Contents", "MacOS")
	if err := os.MkdirAll(macOS, 0o700); err != nil {
		return err
	}
	id := helperBundleID(dir)
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>%s</string>
<key>CFBundleName</key><string>Larik Session Server</string>
<key>CFBundleExecutable</key><string>larik-server</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSUIElement</key><true/>
</dict></plist>
`, id)
	if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(plist), 0o600); err != nil {
		return err
	}
	link := filepath.Join(macOS, "larik-server")
	tmp := link + ".new"
	os.Remove(tmp)
	if err := os.Symlink(exe, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, link); err != nil {
		os.Remove(tmp)
		return err
	}
	logPath := filepath.Join(dir, "server.log")
	args := []string{"-n", "-g", "-a", app, "--env", "LARIK_DESKTOP_DIR=" + dir}
	for _, key := range []string{"HOME", "SHELL", "PATH", "MYGO_GHOSTTY_VT", "XDG_CONFIG_HOME", "XDG_DATA_HOME"} {
		if value, ok := os.LookupEnv(key); ok {
			args = append(args, "--env", key+"="+value)
		}
	}
	args = append(args, "--stdout", logPath, "--stderr", logPath, "--args", "desktop", "-rex-server")
	if output, err := exec.Command("/usr/bin/open", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("opening session server helper: %w: %s", err, output)
	}
	return nil
}

func helperBundleID(dir string) string {
	h := fnv.New64a()
	h.Write([]byte(dir))
	return fmt.Sprintf("dev.larik.desktop.session.%x", h.Sum64())
}

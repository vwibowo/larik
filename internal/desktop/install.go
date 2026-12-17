package desktop

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/plugins/terminal"
)

// Install makes a launcher for Larik Desktop, for the Dock or the
// applications menu, that runs bin: an app bundle in ~/Applications on
// macOS, a .desktop entry on Linux. It returns where it put it. The
// launcher starts larik through the user's login shell, so the window
// gets the environment a terminal would, provider keys included.
func Install(bin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		app := filepath.Join(home, "Applications", "Larik Desktop.app")
		macOS := filepath.Join(app, "Contents", "MacOS")
		resources := filepath.Join(app, "Contents", "Resources")
		for _, d := range []string{macOS, resources} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(filepath.Join(app, "Contents", "Info.plist"), []byte(infoPlist), 0o644); err != nil {
			return "", err
		}
		icon, err := icns()
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(resources, "larik.icns"), icon, 0o644); err != nil {
			return "", err
		}
		library, err := terminal.LibraryPath()
		if err != nil {
			return "", fmt.Errorf("install terminal library: %w", err)
		}
		if err := copyTerminalLibrary(library, filepath.Join(resources, "libghostty-vt.dylib")); err != nil {
			return "", fmt.Errorf("install terminal library: %w", err)
		}
		// larik runs through a link inside the bundle, so that macOS
		// takes it for the app's own process, which it lets show
		// notifications.
		link := filepath.Join(macOS, "larik")
		os.Remove(link)
		if err := os.Symlink(bin, link); err != nil {
			return "", err
		}
		script := launchScript(`"$(cd "$(dirname "$0")" && pwd)/larik"`, true)
		return app, os.WriteFile(filepath.Join(macOS, "larik-desktop"), []byte(script), 0o755)
	case "linux":
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		launcher := filepath.Join(data, "larik", "larik-desktop")
		icon := filepath.Join(data, "larik", "larik.png")
		entry := filepath.Join(data, "applications", "larik.desktop")
		for _, d := range []string{filepath.Dir(launcher), filepath.Dir(entry)} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				return "", err
			}
		}
		if err := os.WriteFile(launcher, []byte(launchScript(shellQuote(bin), false)), 0o755); err != nil {
			return "", err
		}
		png, err := iconPNG(512)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(icon, png, 0o644); err != nil {
			return "", err
		}
		return entry, os.WriteFile(entry, []byte(desktopEntry(launcher, icon)), 0o644)
	}
	return "", fmt.Errorf("larik desktop --install isn't supported on %s yet", runtime.GOOS)
}

// Uninstall removes what Install made, and returns what it removed.
func Uninstall() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var paths []string
	switch runtime.GOOS {
	case "darwin":
		paths = []string{filepath.Join(home, "Applications", "Larik Desktop.app")}
	case "linux":
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		paths = []string{filepath.Join(data, "applications", "larik.desktop"), filepath.Join(data, "larik", "larik-desktop"), filepath.Join(data, "larik", "larik.png")}
	}
	var removed []string
	var errs []error
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			errs = append(errs, err)
			continue
		}
		removed = append(removed, p)
	}
	return removed, errors.Join(errs...)
}

// launchScript starts larik desktop from the home directory, through an
// interactive login shell, as Visual Studio Code reads the shell's
// environment: launchers start apps with almost none. bin is larik's
// path as a shell word, quoted.
//
// Neither the script nor the shell execs larik: they wait for it. macOS
// ties a menu bar icon to the app it launched only when the process that
// makes it is that app's own or a child of it; a process the launcher
// replaced with exec is neither, and its icon is never shown.
func launchScript(bin string, bundledTerminal bool) string {
	script := "#!/bin/sh\n"
	if bundledTerminal {
		// The launcher runs a symlink to bin, so MyGo cannot discover the
		// bundle's Resources directory from os.Executable. The session server
		// inherits this path too.
		script += `export MYGO_GHOSTTY_VT="${MYGO_GHOSTTY_VT:-$(cd "$(dirname "$0")/../Resources" && pwd)/libghostty-vt.dylib}"` + "\n"
	}
	return script +
		"# Made by larik desktop --install. Runs larik desktop with the environment\n" +
		"# of your login shell, so provider keys set there work in the window.\n" +
		"cd \"$HOME\" || exit 1\n" +
		"\"${SHELL:-/bin/sh}\" -ilc '\"$0\" desktop --foreground; exit' " + bin + "\n"
}

func copyTerminalLibrary(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(dst), ".libghostty-vt-*")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err = out.Chmod(0o644); err != nil {
		out.Close()
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	return os.Rename(out.Name(), dst)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>Larik Desktop</string>
	<key>CFBundleDisplayName</key>
	<string>Larik Desktop</string>
	<key>CFBundleIdentifier</key>
	<string>dev.larik.desktop.panes</string>
	<key>CFBundleExecutable</key>
	<string>larik-desktop</string>
	<key>CFBundleIconFile</key>
	<string>larik</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleVersion</key>
	<string>1</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsArbitraryLoadsInWebContent</key>
		<true/>
	</dict>
	<key>NSCameraUsageDescription</key>
	<string>A page in a browser tab asks to use the camera.</string>
	<key>NSMicrophoneUsageDescription</key>
	<string>A page in a browser tab asks to use the microphone.</string>
	<key>NSLocationUsageDescription</key>
	<string>A page in a browser tab asks for your location.</string>
	<key>NSLocationWhenInUseUsageDescription</key>
	<string>A page in a browser tab asks for your location.</string>
</dict>
</plist>
`

func desktopEntry(launcher, icon string) string {
	return "[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=Larik Desktop\n" +
		"Comment=Terminal, browser, files, and database panes\n" +
		"Exec=\"" + launcher + "\"\n" +
		"Icon=" + icon + "\n" +
		"Terminal=false\n" +
		"Categories=Development;\n"
}

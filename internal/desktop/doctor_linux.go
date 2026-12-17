//go:build linux

package desktop

import (
	"os"
	"strings"

	"github.com/ebitengine/purego"
)

func doctorLibraryAvailable(names ...string) bool {
	for _, name := range names {
		lib, err := purego.Dlopen(name, purego.RTLD_LAZY|purego.RTLD_LOCAL)
		if err == nil {
			purego.Dlclose(lib)
			return true
		}
	}
	return false
}

func doctorInstall(archPackage, library string) string {
	data, _ := os.ReadFile("/etc/os-release")
	if strings.Contains(string(data), "ID=arch") || strings.Contains(string(data), "ID_LIKE=arch") {
		return "sudo pacman -S " + archPackage
	}
	return "install the distribution package providing " + library
}

func linuxDoctorChecks() []DoctorCheck {
	return []DoctorCheck{
		{"Native window", "libgtk-3.so.0", doctorInstall("gtk3", "libgtk-3.so.0"), doctorLibraryAvailable("libgtk-3.so.0")},
		{"Browser and PDF preview", "libwebkit2gtk-4.1.so.0 (or 4.0)", doctorInstall("webkit2gtk-4.1", "libwebkit2gtk-4.1.so.0"), doctorLibraryAvailable("libwebkit2gtk-4.1.so.0", "libwebkit2gtk-4.0.so.37")},
		{"System tray", "libayatana-appindicator3.so.1", doctorInstall("libayatana-appindicator", "libayatana-appindicator3.so.1"), doctorLibraryAvailable("libayatana-appindicator3.so.1", "libappindicator3.so.1")},
	}
}

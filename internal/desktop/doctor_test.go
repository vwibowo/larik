package desktop

import (
	"bytes"
	"strings"
	"testing"
)

func TestDoctorReportsMissingDependencyAndInstallStep(t *testing.T) {
	checks := []DoctorCheck{
		{Name: "Native window", Library: "libgtk-3.so.0", Available: true},
		{Name: "System tray", Library: "libayatana-appindicator3.so.1", Install: "sudo pacman -S libayatana-appindicator"},
	}
	var output bytes.Buffer
	if err := printDoctor(&output, checks); err == nil {
		t.Fatal("missing tray library did not fail the doctor")
	}
	for _, want := range []string{"OK      Native window", "MISSING System tray", "sudo pacman -S libayatana-appindicator", "Restart Larik Desktop"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("report does not contain %q: %s", want, output.String())
		}
	}
	title, detail := doctorOnboardingMessage(checks)
	if title != "Desktop needs a few libraries" || !strings.Contains(detail, "sudo pacman -S libayatana-appindicator") {
		t.Fatalf("first launch guidance: %q, %q", title, detail)
	}
}

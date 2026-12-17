package desktop

import (
	"fmt"
	"io"
	"runtime"
	"strings"
)

// DoctorCheck describes one Desktop runtime capability.
type DoctorCheck struct {
	Name, Library, Install string
	Available              bool
}

// DoctorChecks inspects local Desktop dependencies without starting the UI.
func DoctorChecks() []DoctorCheck {
	if runtime.GOOS != "linux" {
		return nil
	}
	return linuxDoctorChecks()
}

// PrintDoctor writes a human-readable report. A missing capability makes the
// command fail so scripts and installers can detect incomplete setup.
func PrintDoctor(w io.Writer) error {
	return printDoctor(w, DoctorChecks())
}

func printDoctor(w io.Writer, checks []DoctorCheck) error {
	if len(checks) == 0 {
		fmt.Fprintln(w, "Larik Desktop doctor: no optional Linux libraries to check on this platform.")
		return nil
	}
	fmt.Fprintln(w, "Larik Desktop doctor")
	missing := false
	for _, check := range checks {
		status := "OK"
		if !check.Available {
			status, missing = "MISSING", true
		}
		fmt.Fprintf(w, "  %-7s %s (%s)\n", status, check.Name, check.Library)
		if !check.Available {
			fmt.Fprintf(w, "          Install: %s\n", check.Install)
		}
	}
	if missing {
		fmt.Fprintln(w, "Restart Larik Desktop after installing missing libraries, then run larik desktop doctor again.")
		return fmt.Errorf("Desktop runtime dependencies are missing")
	}
	fmt.Fprintln(w, "All Desktop runtime libraries are available.")
	return nil
}

func doctorOnboardingMessage(checks []DoctorCheck) (string, string) {
	var missing []string
	for _, check := range checks {
		if !check.Available {
			missing = append(missing, check.Name+": "+check.Install)
		}
	}
	if len(missing) == 0 {
		return "Desktop is ready", "All Desktop runtime libraries are available. Run larik desktop doctor later to check them again."
	}
	return "Desktop needs a few libraries", strings.Join(missing, "\n") + "\n\nRestart Larik Desktop after installing them. Run larik desktop doctor to check again."
}

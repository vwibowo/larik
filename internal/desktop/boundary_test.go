package desktop

import (
	"os/exec"
	"strings"
	"testing"
)

// TestDesktopStaysOutOfTheAgent keeps Desktop independent of the agent:
// it may share the binary, but not the agent's packages.
func TestDesktopStaysOutOfTheAgent(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "larik/internal/desktop/...").Output()
	if err != nil {
		t.Skipf("go list: %v", err)
	}
	allowed := []string{"larik/internal/desktop", "larik/internal/larikdir", "larik/internal/status", "larik/web/mobile"}
	for _, pkg := range strings.Fields(string(out)) {
		if !strings.HasPrefix(pkg, "larik/") {
			continue
		}
		ok := false
		for _, a := range allowed {
			if pkg == a || strings.HasPrefix(pkg, a+"/") {
				ok = true
			}
		}
		if !ok {
			t.Errorf("Desktop depends on %s", pkg)
		}
	}
}

package desktop

import (
	"strings"
	"testing"
)

func TestControlHelpFollowsPaneRegistry(t *testing.T) {
	help := ControlHelp()
	if !ControlOpenKindKnown("empty") || ControlOpenKindKnown("missing") {
		t.Fatal("control kind validation differs from the host chooser")
	}
	for _, plugin := range panePlugins.All() {
		if !ControlOpenKindKnown(plugin.Kind) || !strings.Contains(help, plugin.Kind+": "+strings.Join(plugin.Actions, ", ")) {
			t.Fatalf("control help omits %s actions: %s", plugin.Kind, help)
		}
	}
}

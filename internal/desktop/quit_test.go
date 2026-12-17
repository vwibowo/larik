package desktop

import (
	"runtime"
	"testing"
)

func TestQuitKeepsTraySetting(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	item := a.quitItem()
	if item.Label != "Quit Larik Desktop" || item.Accelerator != "Cmd+Q" {
		t.Fatalf("default ⌘Q: %q %q", item.Label, item.Accelerator)
	}
	prefs.QuitKeepsTray = true
	want := "Quit Larik Desktop"
	if runtime.GOOS == "darwin" {
		want = "Close to Menu Bar"
	}
	if got := quitLabel(); got != want {
		t.Fatalf("with the setting, ⌘Q is %q, want %q", got, want)
	}
	// Without the menu bar icon there is nowhere to stay: ⌘Q quits.
	prefs.TrayHidden = true
	if quitKeepsTray() || quitLabel() != "Quit Larik Desktop" {
		t.Fatal("⌘Q kept Desktop with the menu bar icon off")
	}
}

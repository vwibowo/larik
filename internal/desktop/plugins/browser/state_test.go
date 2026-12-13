package browser

import "testing"

func TestPrepareViewKeepsBrowserFocusState(t *testing.T) {
	b := &State{}
	if !b.PrepareView(true) || b.Current == nil || len(b.Tabs) != 1 || !b.AddrFocus {
		t.Fatal("blank browser did not prepare its address input")
	}
	b.AddrFocus = false
	b.FindOpen, b.FindFocus = true, true
	if !b.PrepareView(false) {
		t.Fatal("find input did not request native focus handoff")
	}
	b.SelectTab(0)
	if b.Current != b.Tabs[0] {
		t.Fatal("active tab changed unexpectedly")
	}
}

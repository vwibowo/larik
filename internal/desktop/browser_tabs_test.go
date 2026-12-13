package desktop

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBrowserTabsRestoreLegacyAndSelectedPage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("in-pane browser tabs are macOS-only")
	}
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })

	a := &App{}
	legacy := &Pane{empty: true}
	a.startBrowserSaved(legacy, &savedBrowser{URL: "https://old.example/", Zoom: 1.25})
	if len(legacy.browserState().Tabs) != 1 || legacy.browserState().URL != "https://old.example/" || legacy.browserState().Zoom != 1.25 {
		t.Fatalf("legacy browser state: %+v", legacy.browserSnapshot())
	}

	p := &Pane{empty: true}
	a.startBrowserSaved(p, &savedBrowser{Tabs: []savedBrowserTab{
		{URL: "https://one.example/", Zoom: 1},
		{URL: "https://two.example/", Zoom: 1.5},
	}, Selected: 1})
	if len(p.browserState().Tabs) != 2 || p.browserState().Selected != 1 || p.browserState().URL != "https://two.example/" {
		t.Fatalf("selected browser tab: %+v", p.browserSnapshot())
	}
	saved := p.browserSnapshot()
	if len(saved.Tabs) != 2 || saved.Selected != 1 || saved.URL != "https://two.example/" {
		t.Fatalf("browser snapshot: %+v", saved)
	}
}

func TestBrowserTabStripSelectsPage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("in-pane browser tabs are macOS-only")
	}
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })
	first := &browserTab{Title: "First page", URL: "https://one.example/", AddrActive: true, ControlRefs: true}
	second := &browserTab{Title: "Second page", URL: "https://two.example/"}
	b := &browserPane{Current: first, Tabs: []*browserTab{first, second}}
	p := &Pane{ID: 1, instance: b}
	a, _ := focusTestApp(p)
	tt := ui.NewTester(a.view, 1000, 650)
	if err := tt.Click("Second page"); err != nil {
		t.Fatal(err)
	}
	if b.Selected != 1 || b.URL != "https://two.example/" {
		t.Fatalf("selected tab = %d, URL = %q", b.Selected, b.URL)
	}
	if first.AddrActive || first.ControlRefs {
		t.Fatal("switching tabs kept the old address focus or element refs")
	}
	if err := tt.Click("New browser tab"); err != nil {
		t.Fatal(err)
	}
	if len(b.Tabs) != 3 || b.Selected != 2 {
		t.Fatalf("new browser tab: count=%d selected=%d", len(b.Tabs), b.Selected)
	}
}

func TestBrowserTabsCloseAndReopen(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("in-pane browser tabs are macOS-only")
	}
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })

	p := &Pane{ID: 1, empty: true}
	tab := &Tab{ID: 2, Focus: p}
	tab.Root = &Node{Pane: p}
	p.Tab, p.Node = tab, tab.Root
	a := &App{tabs: []*Tab{tab}}
	a.startBrowser(p)
	a.openBrowserTab(p)
	p.browserState().Tabs[1].URL = "https://second.example/"
	p.browserState().Tabs[1].Address = p.browserState().Tabs[1].URL
	a.closeBrowserTab(p, p.browserState().Tabs[1])
	if len(p.browserState().Tabs) != 1 || len(p.browserState().Closed) != 1 || p.browserState().Selected != 0 {
		t.Fatalf("after close: %+v", p.browserState())
	}
	a.reopenBrowser()
	if len(p.browserState().Tabs) != 2 || len(p.browserState().Closed) != 0 || p.browserState().URL != "https://second.example/" {
		t.Fatalf("after reopen: %+v", p.browserSnapshot())
	}
}

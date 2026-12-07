package rexapp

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
	if len(legacy.browser.tabs) != 1 || legacy.browser.url != "https://old.example/" || legacy.browser.zoom != 1.25 {
		t.Fatalf("legacy browser state: %+v", legacy.browserSnapshot())
	}

	p := &Pane{empty: true}
	a.startBrowserSaved(p, &savedBrowser{Tabs: []savedBrowserTab{
		{URL: "https://one.example/", Zoom: 1},
		{URL: "https://two.example/", Zoom: 1.5},
	}, Selected: 1})
	if len(p.browser.tabs) != 2 || p.browser.selected != 1 || p.browser.url != "https://two.example/" {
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
	first := &browserTab{title: "First page", url: "https://one.example/", addrActive: true, controlRefs: true}
	second := &browserTab{title: "Second page", url: "https://two.example/"}
	b := &browserPane{browserTab: first, tabs: []*browserTab{first, second}}
	p := &Pane{ID: 1, browser: b}
	a, _ := focusTestApp(p)
	tt := ui.NewTester(a.view, 1000, 650)
	if err := tt.Click("Second page"); err != nil {
		t.Fatal(err)
	}
	if b.selected != 1 || b.url != "https://two.example/" {
		t.Fatalf("selected tab = %d, URL = %q", b.selected, b.url)
	}
	if first.addrActive || first.controlRefs {
		t.Fatal("switching tabs kept the old address focus or element refs")
	}
	if err := tt.Click("New browser tab"); err != nil {
		t.Fatal(err)
	}
	if len(b.tabs) != 3 || b.selected != 2 {
		t.Fatalf("new browser tab: count=%d selected=%d", len(b.tabs), b.selected)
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
	p.browser.tabs[1].url = "https://second.example/"
	p.browser.tabs[1].address = p.browser.tabs[1].url
	a.closeBrowserTab(p, p.browser.tabs[1])
	if len(p.browser.tabs) != 1 || len(p.browser.closed) != 1 || p.browser.selected != 0 {
		t.Fatalf("after close: %+v", p.browser)
	}
	a.reopenBrowser()
	if len(p.browser.tabs) != 2 || len(p.browser.closed) != 0 || p.browser.url != "https://second.example/" {
		t.Fatalf("after reopen: %+v", p.browserSnapshot())
	}
}

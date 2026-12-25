package desktop

import (
	"fmt"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func sidebarTestPrefs(t *testing.T) {
	t.Helper()
	old := prefs
	prefs = defaultSettings()
	t.Cleanup(func() { prefs = old })
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
}

func TestSidebarMaterialAndOpaqueFallback(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	tt := ui.NewTester(a.view, 1000, 600)
	alpha := func(x, y int) uint8 {
		img := tt.Image()
		return img.Pix[img.PixOffset(x, y)+3]
	}
	tt.SetVibrancy(true)
	if got := alpha(100, 550); got != 0 {
		t.Fatalf("vibrant sidebar alpha = %d, want transparent", got)
	}
	if got := alpha(600, 550); got != 0 {
		t.Fatalf("vibrant main content alpha = %d, want transparent", got)
	}
	tt.SetVibrancy(false)
	if got := alpha(100, 550); got != 255 {
		t.Fatalf("fallback sidebar alpha = %d, want opaque", got)
	}
	// The canvas shows above the cards, clear of their shadows, and where there
	// are no panes; the card itself is white, like a pane's.
	for _, point := range [][2]int{{2, 2}, {600, 550}} {
		if got := tt.Image().RGBAAt(point[0], point[1]); got != (color.RGBA{R: 245, G: 245, B: 247, A: 255}) {
			t.Fatalf("light opaque Desktop at %v = %v, want soft gray", point, got)
		}
	}
	if got := tt.Image().RGBAAt(100, 550); got != (color.RGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("light opaque sidebar card = %v, want white", got)
	}
	tt.SetDark(true)
	if got := alpha(100, 550); got != 255 {
		t.Fatalf("dark fallback sidebar alpha = %d, want opaque", got)
	}
	if got := tt.Image().RGBAAt(2, 2); got != (color.RGBA{R: 24, G: 24, B: 27, A: 255}) {
		t.Fatalf("dark opaque Desktop = %v, want existing dark canvas", got)
	}
}

// The search has an outline, but its face stays the sidebar's material.
func TestSidebarSearchTransparent(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, vibrant := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%v/vibrant=%v", dark, vibrant), func(t *testing.T) {
				sidebarTestPrefs(t)
				a := &App{}
				tt := ui.NewTester(a.view, 1000, 600)
				tt.SetDark(dark)
				tt.SetVibrancy(vibrant)
				search, ok := tt.Find("Search tabs and panes")
				if !ok {
					t.Fatal("missing sidebar search")
				}
				check := func() {
					t.Helper()
					img := tt.Image()
					x := int(search.X + search.W/2)
					got := img.RGBAAt(x, int(search.Y+4))
					want := img.RGBAAt(x, 550)
					if got != want {
						t.Fatalf("search face = %v, sidebar face = %v", got, want)
					}
				}
				check()
				if err := tt.Click("Search tabs and panes"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				check()
			})
		}
	}
}

// The title bar runs the window's width; the sidebar is a card under it,
// left of the panes, with the divider in the gap between them.
func TestSidebarCardUnderFullWidthTitleBar(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 600)
	toggle, ok := tt.Find("Hide Sidebar")
	if !ok {
		t.Fatal("missing sidebar toggle")
	}
	search, ok := tt.Find("Search tabs and panes")
	if !ok {
		t.Fatal("missing sidebar search")
	}
	if toggle.X+toggle.W > gap+defaultSidebarWidth || toggle.Y+toggle.H > titleH {
		t.Fatalf("toggle %v should sit in the title bar over the sidebar", toggle)
	}
	if search.Y < titleH || search.X < gap {
		t.Fatalf("sidebar search %v should sit in a card under the title bar", search)
	}
	divider, ok := tt.Find("Divider")
	pane := a.tab().Focus.bounds
	if !ok || divider.X != gap+defaultSidebarWidth || pane.X != divider.X+divider.W || pane.Y != divider.Y {
		t.Fatalf("divider %v should sit in the gap left of the pane %v", divider, pane)
	}

	// Hovered, the divider shows the panes' grip at its middle, and no
	// accent line along it.
	tt.SetVibrancy(false)
	midX, midY := int(divider.X+divider.W/2), int(divider.Y+divider.H/2)
	before := tt.Image().RGBAAt(midX, midY)
	tt.MoveTo(ui.Point{X: float32(midX), Y: float32(midY)})
	tt.Frame()
	if got := tt.Image().RGBAAt(midX, midY); got == before {
		t.Fatal("hovered divider shows no grip")
	}
	accent := ui.LightTheme().Accent
	if got := tt.Image().RGBAAt(midX, int(divider.Y)+40); got.R == accent.R && got.G == accent.G && got.B == accent.B {
		t.Fatal("hovered divider draws an accent line")
	}
}

func TestLightOpaquePaneCard(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1000, 600)
	tt.SetVibrancy(false)
	tt.SetDark(false)
	tt.Frame()
	r := a.tab().Focus.bounds
	if r.W == 0 || r.H == 0 {
		t.Fatal("pane bounds are empty")
	}
	if got := tt.Image().RGBAAt(int(r.X+20), int(r.Y+70)); got != (color.RGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("light opaque pane = %v, want white", got)
	}
	if got := tt.Image().RGBAAt(100, 550); got != (color.RGBA{R: 255, G: 255, B: 255, A: 255}) {
		t.Fatalf("light opaque sidebar card = %v, want white", got)
	}
	if got := tt.Image().RGBAAt(2, 2); got != (color.RGBA{R: 245, G: 245, B: 247, A: 255}) {
		t.Fatalf("light opaque canvas = %v, want soft gray", got)
	}
}

func TestSidebarTogglePersistsAndAutoHides(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	tt := ui.NewTester(a.view, 1000, 600)
	sidebarOn := func() bool { _, ok := tt.Find("Tabs and panes"); return ok }
	if !sidebarOn() || prefs.SidebarHidden {
		t.Fatal("sidebar should be shown by default")
	}
	if err := tt.Click("Hide Sidebar"); err != nil {
		t.Fatal(err)
	}
	if sidebarOn() || !prefs.SidebarHidden {
		t.Fatal("sidebar toggle did not hide it")
	}
	data, err := os.ReadFile(settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeSettings(data)
	if err != nil || !decoded.SidebarHidden {
		t.Fatalf("sidebar preference was not saved: %v", err)
	}
	if err := tt.Click("Show Sidebar"); err != nil {
		t.Fatal(err)
	}
	if !sidebarOn() || prefs.SidebarHidden {
		t.Fatal("sidebar toggle did not show it")
	}
	tt.Resize(760, 600)
	if sidebarOn() || prefs.SidebarHidden || !tt.HasText("Widen window to show Sidebar") {
		t.Fatal("narrow window did not temporarily hide sidebar")
	}
	tt.Resize(1000, 600)
	if !sidebarOn() || prefs.SidebarHidden {
		t.Fatal("sidebar did not return when the window widened")
	}
}

func TestSidebarSelectsTabAndPane(t *testing.T) {
	sidebarTestPrefs(t)
	first := &Pane{ID: 11, empty: true, startDir: t.TempDir()}
	firstTab := &Tab{ID: 10, Name: "Alpha", Focus: first}
	firstTab.Root = &Node{ID: 12, Pane: first}
	first.Tab, first.Node = firstTab, firstTab.Root
	other := &Pane{ID: 21, empty: true, startDir: t.TempDir()}
	browser := &Pane{ID: 22, instance: &browserPane{Current: &browserTab{}}}
	secondTab := &Tab{ID: 20, Name: "Beta", Focus: other}
	secondTab.Root = &Node{ID: 23, A: &Node{ID: 24, Pane: other}, B: &Node{ID: 25, Pane: browser}, Ratio: 0.5}
	other.Tab, other.Node = secondTab, secondTab.Root.A
	browser.Tab, browser.Node = secondTab, secondTab.Root.B
	a := &App{tabs: []*Tab{firstTab, secondTab}}
	tt := ui.NewTester(a.view, 1100, 650)
	if err := tt.Click("Beta"); err != nil {
		t.Fatal(err)
	}
	if a.tab() != secondTab || secondTab.Focus != other {
		t.Fatal("tab row did not select the tab")
	}
	if err := tt.Click("Browser"); err != nil {
		t.Fatal(err)
	}
	if a.tab() != secondTab || secondTab.Focus != browser {
		t.Fatal("pane row did not select the pane")
	}
	tt.Type("example.com")
	if browser.browserState().Address != "example.com" {
		t.Fatalf("pane row did not hand off keyboard focus: %q", browser.browserState().Address)
	}
	tt.ClickAt(ui.Point{X: 100, Y: 500})
	tt.Key(0, ui.KeyUp)
	if secondTab.Focus != other {
		t.Fatal("sidebar keyboard navigation did not select the previous pane")
	}
	tt.ClickAt(ui.Point{X: 100, Y: 500})
	tt.Key(0, ui.KeyB)
	if secondTab.Focus != browser {
		t.Fatal("sidebar type selection did not select the Browser pane")
	}
}

func TestSidebarHighlightsOnlyFocusedPane(t *testing.T) {
	sidebarTestPrefs(t)
	first := &Pane{ID: 11, empty: true}
	firstTab := &Tab{ID: 10, Name: "Alpha", Focus: first}
	firstTab.Root = &Node{ID: 12, Pane: first}
	first.Tab, first.Node = firstTab, firstTab.Root
	second := &Pane{ID: 21, instance: &browserPane{Current: &browserTab{Title: "Beta Page"}}}
	secondTab := &Tab{ID: 20, Name: "Beta", Focus: second}
	secondTab.Root = &Node{ID: 22, Pane: second}
	second.Tab, second.Node = secondTab, secondTab.Root
	a := &App{tabs: []*Tab{firstTab, secondTab}, active: 1}
	tt := ui.NewTester(a.view, 1000, 600)
	tt.SetVibrancy(false)
	background := func(label string) [4]uint8 {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing sidebar row %q", label)
		}
		pixel := tt.Image().RGBAAt(gap+19, int(r.Y+r.H/2)) // in the row, left of its text
		return [4]uint8{pixel.R, pixel.G, pixel.B, pixel.A}
	}
	alpha, beta, page := background("Alpha"), background("Beta"), background("Beta Page")
	if dir := os.Getenv("LARIK_SIDEBAR_SHOT"); dir != "" {
		f, _ := os.Create(filepath.Join(dir, "sidebar.png"))
		png.Encode(f, tt.Image())
		f.Close()
	}
	if alpha != beta || page == beta {
		t.Fatalf("selection should belong to the pane only: Alpha=%v Beta=%v Page=%v", alpha, beta, page)
	}
}

func TestSidebarDisclosureDoesNotSwitchTabs(t *testing.T) {
	sidebarTestPrefs(t)
	first := &Pane{ID: 11, empty: true}
	firstTab := &Tab{ID: 10, Name: "Alpha", Focus: first}
	firstTab.Root = &Node{ID: 12, Pane: first}
	first.Tab, first.Node = firstTab, firstTab.Root
	second := &Pane{ID: 21, instance: &browserPane{Current: &browserTab{Title: "Beta Page"}}}
	secondTab := &Tab{ID: 20, Name: "Beta", Focus: second}
	secondTab.Root = &Node{ID: 22, Pane: second}
	second.Tab, second.Node = secondTab, secondTab.Root
	a := &App{tabs: []*Tab{firstTab, secondTab}}
	tt := ui.NewTester(a.view, 1000, 600)
	if err := tt.Click("Collapse Beta"); err != nil {
		t.Fatal(err)
	}
	if a.tab() != firstTab || *a.sidebarExpanded(secondTab) || tt.HasText("Beta Page") {
		t.Fatal("disclosure changed the selected tab or failed to collapse")
	}
	if err := tt.Click("Expand Beta"); err != nil {
		t.Fatal(err)
	}
	if !*a.sidebarExpanded(secondTab) || !tt.HasText("Beta Page") {
		t.Fatal("disclosure did not expand")
	}
}

func TestSidebarSearchFiltersAndRestoresCollapsedTabs(t *testing.T) {
	sidebarTestPrefs(t)
	first := &Pane{ID: 11, empty: true}
	firstTab := &Tab{ID: 10, Name: "Alpha", Focus: first}
	firstTab.Root = &Node{ID: 12, Pane: first}
	first.Tab, first.Node = firstTab, firstTab.Root
	scratch := &Pane{ID: 21, instance: &browserPane{Current: &browserTab{Title: "Scratch"}}}
	docs := &Pane{ID: 22, instance: &browserPane{Current: &browserTab{Title: "Docs", URL: "https://example.com/reference"}}}
	secondTab := &Tab{ID: 20, Name: "Beta", Focus: scratch}
	secondTab.Root = &Node{ID: 23, A: &Node{ID: 24, Pane: scratch}, B: &Node{ID: 25, Pane: docs}, Ratio: 0.5}
	scratch.Tab, scratch.Node = secondTab, secondTab.Root.A
	docs.Tab, docs.Node = secondTab, secondTab.Root.B
	a := &App{tabs: []*Tab{firstTab, secondTab}}
	tt := ui.NewTester(a.view, 1000, 600)
	sidebarHas := func(label string) bool {
		for _, text := range tt.Texts() {
			if text == "Divider" {
				break
			}
			if text == label {
				return true
			}
		}
		return false
	}
	if err := tt.Click("Collapse Beta"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Search tabs and panes"); err != nil {
		t.Fatal(err)
	}
	tt.Type("b")
	if a.sidebarSearch != "b" || !first.empty {
		t.Fatalf("new-pane shortcut intercepted search input: query=%q empty=%v", a.sidebarSearch, first.empty)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("docs")
	if a.sidebarSearch != "docs" || !sidebarHas("Docs") || sidebarHas("Scratch") || sidebarHas("Collapse Alpha") || *a.sidebarExpanded(secondTab) {
		t.Fatalf("pane search did not reveal only the matching pane: query=%q texts=%v", a.sidebarSearch, tt.Texts())
	}
	if err := tt.Click("Docs"); err != nil {
		t.Fatal(err)
	}
	if a.tab() != secondTab || secondTab.Focus != docs {
		t.Fatal("filtered pane did not activate")
	}
	if err := tt.Click("Search tabs and panes"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("BETA")
	if a.sidebarSearch != "BETA" || !sidebarHas("Scratch") || !sidebarHas("Docs") {
		t.Fatalf("tab search should reveal all its panes: query=%q texts=%v", a.sidebarSearch, tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("no such pane")
	if !sidebarHas("No matching tabs or panes") {
		t.Fatal("empty search did not explain the result")
	}
	tt.Key(0, ui.KeyEscape)
	if a.sidebarSearch != "" || sidebarHas("Docs") || *a.sidebarExpanded(secondTab) {
		t.Fatal("clearing search did not restore the collapsed tab")
	}
	if err := tt.Click("Search tabs and panes"); err != nil {
		t.Fatal(err)
	}
	tt.Type("reference")
	if !sidebarHas("Docs") || sidebarHas("Scratch") {
		t.Fatal("search did not match pane details")
	}
}

func TestSidebarResizePersists(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	tt := ui.NewTester(a.view, 1100, 600)
	if prefs.SidebarWidth != defaultSidebarWidth {
		t.Fatalf("default width = %v", prefs.SidebarWidth)
	}
	// The divider is the gap right of the sidebar card.
	tt.Press(ui.Point{X: gap + defaultSidebarWidth + gap/2, Y: 280}, 0)
	tt.MoveTo(ui.Point{X: gap + 270 + gap/2, Y: 280})
	tt.Release(ui.Point{X: gap + 270 + gap/2, Y: 280})
	if prefs.SidebarWidth < 250 || prefs.SidebarWidth > 290 {
		t.Fatalf("dragged width = %v", prefs.SidebarWidth)
	}
	previous := prefs.SidebarWidth
	tt.ClickAt(ui.Point{X: gap + previous + gap/2, Y: 280})
	tt.Key(0, ui.KeyRight)
	if prefs.SidebarWidth <= previous {
		t.Fatalf("keyboard resize did not move divider: before %v, after %v", previous, prefs.SidebarWidth)
	}
	tt.Advance(400 * time.Millisecond)
	data, err := os.ReadFile(settingsPath())
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeSettings(data)
	if err != nil || decoded.SidebarWidth != prefs.SidebarWidth {
		t.Fatalf("width was not saved: got %v, err %v", decoded.SidebarWidth, err)
	}
	tt.Resize(800, 600)
	if got := sidebarWidthLimit(800); got != 280 || prefs.SidebarWidth != decoded.SidebarWidth {
		t.Fatalf("narrow window changed saved width: limit %v, saved %v", got, prefs.SidebarWidth)
	}
	prefs.SidebarWidth = sidebarMaxWidth
	tt.Frame()
	divider, ok := tt.Find("Divider")
	if !ok || divider.X < gap+278 || divider.X > gap+282 || prefs.SidebarWidth != sidebarMaxWidth {
		t.Fatalf("narrow window should only constrain displayed width: divider %v, saved %v", divider.X, prefs.SidebarWidth)
	}
	tt.Resize(1100, 600)
	divider, ok = tt.Find("Divider")
	if !ok || divider.X < gap+318 || divider.X > gap+322 {
		t.Fatalf("saved width did not return when widened: divider %v", divider.X)
	}
}

func TestSidebarWidthSettingsDefaults(t *testing.T) {
	for _, raw := range []string{`{}`, `{"sidebarWidth":0}`, `{"sidebarWidth":400}`} {
		decoded, err := decodeSettings([]byte(raw))
		if err != nil || decoded.SidebarWidth != defaultSidebarWidth {
			t.Fatalf("decode %s: width %v, err %v", raw, decoded.SidebarWidth, err)
		}
	}
}

func TestDesktopSidebarVibrancyPreference(t *testing.T) {
	sidebarTestPrefs(t)
	if runtime.GOOS != "linux" && desktopWindowVibrancy() != mygo.VibrancySidebar {
		t.Fatal("blurred Desktop should request sidebar material")
	}
	prefs.DesktopOpacity = 0.7
	switch runtime.GOOS {
	case "darwin":
		if got := desktopWindowVibrancy(); got != mygo.VibrancyUnderWindow {
			t.Fatalf("translucent Desktop vibrancy = %s, want under-window blur", got)
		}
	case "windows":
		if got := desktopWindowVibrancy(); got != mygo.VibrancyAcrylic {
			t.Fatalf("translucent Desktop vibrancy = %s, want acrylic blur", got)
		}
	case "linux":
		if got := desktopWindowVibrancy(); got != mygo.VibrancyNone {
			t.Fatalf("Linux vibrancy = %s, want none", got)
		}
	}
	prefs.WindowBlur = false
	if got := desktopWindowVibrancy(); got != mygo.VibrancyNone {
		t.Fatalf("blur disabled, vibrancy = %s", got)
	}
}

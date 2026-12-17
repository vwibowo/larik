package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestLauncherValidate(t *testing.T) {
	good := []launcher{
		{Name: "Dev", Run: "npm run dev"},
		{Name: "App", URL: "http://localhost:3000"},
		{Name: "Docs", URL: "https://example.com/docs"},
	}
	for _, l := range good {
		if err := l.validate(); err != nil {
			t.Errorf("%+v: %v", l, err)
		}
	}
	bad := []launcher{
		{Run: "ls"},
		{Name: "Both", Run: "ls", URL: "http://x"},
		{Name: "Neither"},
		{Name: "File", URL: "file:///etc/passwd"},
		{Name: "JS", URL: "javascript:alert(1)"},
		{Name: "NoHost", URL: "http://"},
		{Name: "Long", Run: strings.Repeat("x", maxRunLength+1)},
		{Name: "Nul", Run: "a\x00b"},
	}
	for _, l := range bad {
		if l.validate() == nil {
			t.Errorf("%+v accepted", l)
		}
	}
}

// launcherProject makes HOME/proj with a launchers file, and returns proj.
func launcherProject(t *testing.T, body string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := projectLauncherRecheck
	projectLauncherRecheck = 0
	t.Cleanup(func() { projectLauncherRecheck = old })
	proj := filepath.Join(home, "proj")
	if err := os.MkdirAll(filepath.Join(proj, ".larik"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proj, "sub", "deeper"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeLaunchers(t, proj, body)
	return proj
}

func writeLaunchers(t *testing.T, proj, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(proj, projectLaunchersFile), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectLaunchers(t *testing.T) {
	proj := launcherProject(t, `{"launchers":[{"name":"Dev","run":"npm run dev"},{"name":"Bad"}]}`)
	root, list, err := projectLaunchers(filepath.Join(proj, "sub", "deeper"))
	if root != proj || len(list) != 1 || list[0].Name != "Dev" {
		t.Fatalf("root %q list %+v", root, list)
	}
	if err == nil || !strings.Contains(err.Error(), "Bad") {
		t.Fatalf("invalid entry should be reported, got %v", err)
	}
	// Outside the project, up to the home folder, there is none.
	if root, list, _ := projectLaunchers(filepath.Dir(proj)); root != "" || len(list) != 0 {
		t.Fatalf("home folder found %q %+v", root, list)
	}
	// An edited file is read again.
	writeLaunchers(t, proj, `{"launchers":[{"name":"App","url":"http://localhost:3000"},{"name":"Test","run":"go test ./..."}]}`)
	future := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(proj, projectLaunchersFile), future, future)
	if _, list, err := projectLaunchers(proj); err != nil || len(list) != 2 || list[0].Name != "App" {
		t.Fatalf("edited file: %+v, %v", list, err)
	}
	writeLaunchers(t, proj, `{not json`)
	future = future.Add(2 * time.Second)
	os.Chtimes(filepath.Join(proj, projectLaunchersFile), future, future)
	if _, list, err := projectLaunchers(proj); err == nil || len(list) != 0 {
		t.Fatalf("broken file: %+v, %v", list, err)
	}
}

// stubLaunches records what launchers open instead of starting them.
func stubLaunches(t *testing.T) (runs, urls *[]string) {
	t.Helper()
	runs, urls = &[]string{}, &[]string{}
	oldRun, oldBrowser := launchRun, launchBrowser
	launchRun = func(a *App, p *Pane, run string) {
		*runs = append(*runs, p.startDir+": "+run)
		p.empty = false
	}
	launchBrowser = func(a *App, p *Pane, link string) {
		*urls = append(*urls, link)
		p.empty = false
	}
	t.Cleanup(func() { launchRun, launchBrowser = oldRun, oldBrowser })
	return runs, urls
}

func TestEmptyPaneLaunchers(t *testing.T) {
	sidebarTestPrefs(t)
	proj := launcherProject(t, `{"launchers":[{"name":"App","url":"http://localhost:3000"}]}`)
	prefs.Launchers = []launcher{{Name: "Hello", Run: "echo hi"}, {Name: "Broken"}}
	runs, urls := stubLaunches(t)

	a := &App{}
	sub := filepath.Join(proj, "sub")
	a.newTab(sub)
	tt := ui.NewTester(a.view, 1100, 800)
	if _, ok := tt.Find("Open Hello"); !ok {
		t.Fatal("global launcher missing")
	}
	if _, ok := tt.Find("Open App"); !ok {
		t.Fatal("project launcher missing")
	}
	if _, ok := tt.Find("Open Broken"); ok {
		t.Fatal("invalid global launcher shown")
	}
	tt.Click("Open Hello")
	tt.Frame()
	if len(*runs) != 1 || (*runs)[0] != sub+": echo hi" {
		t.Fatalf("global launcher ran %v, want echo hi in the pane's folder", *runs)
	}

	// Key 2 is the project's launcher.
	a.newTab(sub)
	tt.Frame()
	tt.Key(0, ui.Key2)
	tt.Frame()
	if len(*urls) != 1 || (*urls)[0] != "http://localhost:3000" {
		t.Fatalf("key 2 opened %v", *urls)
	}

	// With the browser off, the URL launcher is gone.
	off := false
	prefs.BrowserEnabled = &off
	a.newTab(sub)
	tt.Frame()
	if _, ok := tt.Find("Open App"); ok {
		t.Fatal("browser launcher shown with the browser off")
	}
}

func TestProjectLauncherRunsInProjectRoot(t *testing.T) {
	sidebarTestPrefs(t)
	proj := launcherProject(t, `{"launchers":[{"name":"Test","run":"go test ./..."}]}`)
	runs, _ := stubLaunches(t)
	a := &App{}
	a.newTab(filepath.Join(proj, "sub", "deeper"))
	tt := ui.NewTester(a.view, 1100, 800)
	tt.Key(0, ui.Key1)
	tt.Frame()
	if len(*runs) != 1 || (*runs)[0] != proj+": go test ./..." {
		t.Fatalf("project launcher ran %v, want it in %s", *runs, proj)
	}
}

func TestLauncherSettings(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	for i, e := range settingsEntries {
		if e.title == "Workspace" {
			a.settingsSection = i
		}
	}
	// Tall enough that the launchers, under the Workspace rows, show.
	tt := ui.NewTester(a.settingsView, 1000, 1000)
	tt.Click("Add launcher")
	tt.Frame()
	if len(prefs.Launchers) != 1 || prefs.Launchers[0].validate() != nil {
		t.Fatalf("added %+v", prefs.Launchers)
	}
	tt.Click("Add launcher")
	tt.Frame()
	prefs.Launchers[1].Name = "Second"
	// The first row's Move down; its Move up is disabled.
	tt.Click("Move down")
	tt.Frame()
	tt.Frame()
	if prefs.Launchers[0].Name != "Second" {
		t.Fatalf("move down: %+v", prefs.Launchers)
	}
	data, err := os.ReadFile(settingsPath())
	if err != nil || !strings.Contains(string(data), `"Second"`) {
		t.Fatalf("launchers not saved: %s, %v", data, err)
	}
	tt.Click("Remove launcher")
	tt.Frame()
	tt.Frame()
	if len(prefs.Launchers) != 1 {
		t.Fatalf("remove: %+v", prefs.Launchers)
	}
}

func TestPaletteListsLaunchers(t *testing.T) {
	sidebarTestPrefs(t)
	proj := launcherProject(t, `{"launchers":[{"name":"App","url":"http://localhost:3000"}]}`)
	prefs.Launchers = []launcher{{Name: "Hello", Run: "echo hi"}}
	runs, urls := stubLaunches(t)

	a := &App{}
	a.newTab(proj)
	titles := func() []string {
		var out []string
		for _, it := range a.paletteItems() {
			if strings.HasPrefix(it.title, "Launch: ") {
				out = append(out, it.title+" = "+it.detail)
			}
		}
		return out
	}
	if got := titles(); len(got) != 2 || got[0] != "Launch: Hello = echo hi" || got[1] != "Launch: App = http://localhost:3000" {
		t.Fatalf("launcher rows = %q", got)
	}
	a.paletteQuery = "localhost"
	if got := titles(); len(got) != 1 {
		t.Fatalf("filtered = %q", got)
	}
	a.paletteQuery = ""

	run := func(title string) {
		t.Helper()
		for _, it := range a.paletteItems() {
			if it.title == title {
				it.run()
				return
			}
		}
		t.Fatalf("no row %q", title)
	}
	// The focused pane is empty: the launcher runs in it.
	run("Launch: Hello")
	if len(*runs) != 1 || len(a.tab().panes()) != 1 {
		t.Fatalf("runs=%v panes=%d", *runs, len(a.tab().panes()))
	}
	// Now it is not: a new pane opens beside it.
	run("Launch: App")
	if len(*urls) != 1 || len(a.tab().panes()) != 2 || a.tab().Focus == a.tab().panes()[0] {
		t.Fatalf("urls=%v panes=%d", *urls, len(a.tab().panes()))
	}
}

func TestTabStripHidesWithOneTab(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 800)
	if _, ok := tt.Find("Tabs"); !ok {
		t.Fatal("tab strip missing by default")
	}
	prefs.HideSingleTab = true
	tt.Frame()
	if _, ok := tt.Find("Tabs"); ok {
		t.Fatal("tab strip shown with one tab")
	}
	a.newTab(t.TempDir())
	tt.Frame()
	if _, ok := tt.Find("Tabs"); !ok {
		t.Fatal("tab strip hidden with two tabs")
	}
}

// An empty pane's glyph is the Larik mark, which only programIcon draws;
// the palette and the Activity view list empty panes too.
func TestPaletteDrawsEmptyPanes(t *testing.T) {
	sidebarTestPrefs(t)
	a := &App{}
	a.newTab(t.TempDir())
	tt := ui.NewTester(a.view, 1100, 800)
	a.openPalette()
	tt.Frame()
	if _, ok := tt.Find("New Pane"); !ok {
		t.Fatal("the empty pane is not listed")
	}
	a.openActivity()
	tt.Frame()
}

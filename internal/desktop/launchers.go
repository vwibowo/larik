package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A launcher is a button of the empty pane that the user defines: a
// terminal that runs a command line, or a browser at a URL. Global ones are
// in the settings, a project's in its .larik/launchers.json.
type launcher struct {
	Name string `json:"name"`
	Run  string `json:"run,omitempty"`
	URL  string `json:"url,omitempty"`
}

// projectLaunchersFile is where a project keeps its launchers, under the
// project's root.
const projectLaunchersFile = ".larik/launchers.json"

// maxLaunchers bounds a list, so a broken file can't flood the pane.
const maxLaunchers = 30

func (l launcher) isBrowser() bool { return strings.TrimSpace(l.URL) != "" }

func (l launcher) validate() error {
	run, link := strings.TrimSpace(l.Run), strings.TrimSpace(l.URL)
	switch {
	case strings.TrimSpace(l.Name) == "":
		return errors.New("a launcher needs a name")
	case run != "" && link != "":
		return fmt.Errorf("%s: choose a command or a URL, not both", l.Name)
	case run == "" && link == "":
		return fmt.Errorf("%s: needs a command or a URL", l.Name)
	case link != "":
		u, err := url.Parse(link)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("%s: the URL must start with http:// or https://", l.Name)
		}
		return nil
	}
	if err := validateRun(l.Run); err != nil {
		return fmt.Errorf("%s: %s", l.Name, strings.TrimPrefix(err.Error(), "--run "))
	}
	return nil
}

// detail is what the empty pane shows under a launcher's name: what a
// click runs or opens.
func (l launcher) detail() string {
	if l.isBrowser() {
		return strings.TrimSpace(l.URL)
	}
	return strings.TrimSpace(l.Run)
}

func (l launcher) glyph() string {
	if l.isBrowser() {
		return "globe"
	}
	return "square-terminal"
}

// tile is the tile of the pane the launcher opens.
func (l launcher) tile() program {
	if l.isBrowser() {
		return kindTile("browser")
	}
	return shellTile
}

// validLaunchers keeps the launchers that validate, at most maxLaunchers,
// and returns the first error of those it dropped.
func validLaunchers(list []launcher) ([]launcher, error) {
	var out []launcher
	var first error
	for _, l := range list {
		if err := l.validate(); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if len(out) < maxLaunchers {
			out = append(out, l)
		}
	}
	return out, first
}

// findProjectLaunchers walks up from dir to the nearest folder holding a
// .larik/launchers.json, stopping at the home folder or the root. It
// returns "" when there is none.
func findProjectLaunchers(dir string) string {
	if dir == "" {
		return ""
	}
	home, _ := os.UserHomeDir()
	dir = filepath.Clean(dir)
	for {
		if st, err := os.Stat(filepath.Join(dir, projectLaunchersFile)); err == nil && st.Mode().IsRegular() {
			return dir
		}
		if dir == home {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// projectLauncherSet is a project's launchers as last read.
type projectLauncherSet struct {
	root     string // the project's folder, "" for none
	list     []launcher
	err      error
	modTime  time.Time
	checked  time.Time
	fileSize int64
}

var projectLauncherCache = struct {
	sync.Mutex
	byDir map[string]*projectLauncherSet
}{byDir: map[string]*projectLauncherSet{}}

// projectLauncherRecheck is how often a folder's launchers file is looked
// at again: the empty pane asks every frame.
var projectLauncherRecheck = time.Second

// projectLaunchers returns the launchers of the project dir is in, and the
// project's folder. They are read again only when the file changes, and
// that is looked at once a second at most.
func projectLaunchers(dir string) (root string, list []launcher, err error) {
	projectLauncherCache.Lock()
	defer projectLauncherCache.Unlock()
	set := projectLauncherCache.byDir[dir]
	now := time.Now()
	if set != nil && now.Sub(set.checked) < projectLauncherRecheck {
		return set.root, set.list, set.err
	}
	root = findProjectLaunchers(dir)
	if root == "" {
		set = &projectLauncherSet{checked: now}
		projectLauncherCache.byDir[dir] = set
		return "", nil, nil
	}
	path := filepath.Join(root, projectLaunchersFile)
	st, statErr := os.Stat(path)
	if set != nil && set.root == root && statErr == nil && st.ModTime().Equal(set.modTime) && st.Size() == set.fileSize {
		set.checked = now
		return set.root, set.list, set.err
	}
	set = &projectLauncherSet{root: root, checked: now}
	if statErr == nil {
		set.modTime, set.fileSize = st.ModTime(), st.Size()
	}
	set.list, set.err = readProjectLaunchers(path)
	projectLauncherCache.byDir[dir] = set
	return set.root, set.list, set.err
}

func readProjectLaunchers(path string) ([]launcher, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var file struct {
		Launchers []launcher `json:"launchers"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("%s: %v", projectLaunchersFile, err)
	}
	list, err := validLaunchers(file.Launchers)
	if err != nil {
		err = fmt.Errorf("%s: %v", projectLaunchersFile, err)
	}
	return list, err
}

// paneLauncher is a launcher as an empty pane offers it: where its
// terminal starts, and which list it came from.
type paneLauncher struct {
	launcher
	dir     string
	project bool
}

// launchersFor lists the launchers an empty pane in dir offers: the global
// ones, then its project's. Browser launchers are left out while the
// browser is off. It returns the project's folder and any error of its file.
func launchersFor(dir string) (out []paneLauncher, root string, err error) {
	global, _ := validLaunchers(prefs.Launchers)
	for _, l := range global {
		out = append(out, paneLauncher{launcher: l, dir: dir})
	}
	root, project, err := projectLaunchers(dir)
	for _, l := range project {
		out = append(out, paneLauncher{launcher: l, dir: root, project: true})
	}
	if !prefs.browserOn() {
		kept := out[:0]
		for _, l := range out {
			if !l.isBrowser() {
				kept = append(kept, l)
			}
		}
		out = kept
	}
	return out, root, err
}

// Where a launcher starts; tests replace them.
var (
	launchRun     = (*App).startRun
	launchBrowser = func(a *App, p *Pane, link string) { a.startBrowserSaved(p, &savedBrowser{URL: link}) }
)

// openLauncher makes an empty pane what a launcher asks for: a terminal
// running its command line in its folder, or a browser at its URL.
func (a *App) openLauncher(p *Pane, l paneLauncher) {
	if p == nil || p.closed || !p.empty {
		return
	}
	if l.isBrowser() {
		launchBrowser(a, p, strings.TrimSpace(l.URL))
		return
	}
	if st, err := os.Stat(l.dir); err == nil && st.IsDir() {
		p.startDir, p.info.Dir = l.dir, l.dir
	}
	launchRun(a, p, l.Run)
}

// openLauncherFromPalette runs a launcher from the command palette: in the
// focused pane when it is empty, else in a new pane split beside it.
func (a *App) openLauncherFromPalette(l paneLauncher) {
	t := a.tab()
	if t == nil {
		t = a.newTab(l.dir)
	}
	if t.Focus == nil || !t.Focus.empty {
		a.split(false)
	}
	if p := t.Focus; p != nil && p.empty {
		a.openLauncher(p, l)
	}
}

// launcherKeys open the first nine launchers of an empty pane.
var launcherKeys = []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}

// launcherKey is the key of the i-th launcher: 1 to 9, then none.
func launcherKey(i int) string {
	if i < 9 {
		return fmt.Sprint(i + 1)
	}
	return ""
}

// launcherSettings edits the global launchers, and tells of a project's.
func (a *App) launcherSettings() {
	c := ui.Current()
	t := c.Theme()
	settingsGroup("Launchers", func() {
		settingsRow("Your launchers", "Your own buttons in every new pane: a terminal that runs a command, or a browser at a URL. Keys 1–9 open them.", func() {
			// TODO(mygo 1.0): this handler changes prefs.Launchers, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button("Add launcher").Key("launcher-add").OnClick(func() {
				prefs.Launchers = append(prefs.Launchers, launcher{Name: "New launcher", Run: "echo hello"})
				a.savePreferences()
			})
		})
		// A move or a removal waits for the list to be drawn.
		var after func()
		for i := range prefs.Launchers {
			settingsDivider()
			if fn := a.launcherRow(t, i); fn != nil {
				after = fn
			}
		}
		if after != nil {
			after()
			a.savePreferences()
			// TODO(mygo 1.0): c.Invalidate is gone: change a signal, and what reads it updates (from a goroutine, in c.Post)
			c.Invalidate()
		}
	})
	settingsGroup("Launchers in a project", func() {
		settingsRow("Project launchers", "Save a "+projectLaunchersFile+" in a project to add its own buttons to new panes in it. Their commands run in the project’s folder, and only when clicked. "+
			`For example: {"launchers": [{"name": "Dev server", "run": "npm run dev"}, {"name": "App", "url": "http://localhost:3000"}]}`, func() {})
	})
}

// launcherRow edits the i-th global launcher: its name, whether it opens a
// terminal or a browser, its command line or URL, its place in the list.
// It returns a move or a removal, to be done once the list is drawn.
func (a *App) launcherRow(t *ui.Theme, i int) func() {
	l := &prefs.Launchers[i]
	kinds := []string{"Terminal", "Browser"}
	kind := kinds[0]
	if l.isBrowser() {
		kind = kinds[1]
	}
	changed := false
	remove, up, down := false, false, false
	ui.Column().Key(fmt.Sprintf("launcher-row-%d", i)).Style(s.Width(s.Fill), s.Padding(12, 16), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep l.Name in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(&l.Name).Placeholder("Name").Key(fmt.Sprintf("launcher-name-%d", i)).Style(s.Width(150)).Label("Launcher name").Changed() {
				changed = true
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep kind in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&kind, kinds).Key(fmt.Sprintf("launcher-kind-%d", i)).Style(s.Width(110)).Changed() {
				// The command line and the URL trade places, so switching
				// back and forth loses nothing typed.
				if kind == kinds[1] {
					l.URL, l.Run = l.Run, ""
					if !strings.HasPrefix(l.URL, "http") {
						l.URL = "http://localhost:3000"
					}
				} else {
					l.Run, l.URL = l.URL, ""
				}
				changed = true
			}
			value, placeholder := &l.Run, "Command, e.g. npm run dev"
			if kind == kinds[1] {
				value, placeholder = &l.URL, "URL, e.g. http://localhost:3000"
			}
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.TextInput(value).Placeholder(placeholder).Key(fmt.Sprintf("launcher-value-%d", i)).Style(s.Grow(1), s.MinWidth(120)).Label(placeholder).Changed() {
				changed = true
			}
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			up = ui.Button("↑").Key(fmt.Sprintf("launcher-up-%d", i)).Disabled(i == 0).Label("Move up").Clicked()
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			down = ui.Button("↓").Key(fmt.Sprintf("launcher-down-%d", i)).Disabled(i == len(prefs.Launchers)-1).Label("Move down").Clicked()
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			remove = ui.Button("Remove").Key(fmt.Sprintf("launcher-remove-%d", i)).Label("Remove launcher").Clicked()
		})
		if err := l.validate(); err != nil {
			// TODO(mygo 1.0): .TextColor(t.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(err.Error()).Style(s.FontSize(11.5), s.TextColor(t.Danger))
		}
	})
	list := prefs.Launchers
	switch {
	case remove:
		return func() { prefs.Launchers = append(list[:i:i], list[i+1:]...) }
	case up && i > 0:
		return func() { list[i-1], list[i] = list[i], list[i-1] }
	case down && i+1 < len(list):
		return func() { list[i], list[i+1] = list[i+1], list[i] }
	case changed:
		a.savePreferences()
	}
	return nil
}

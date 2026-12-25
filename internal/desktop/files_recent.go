package desktop

import (
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// noteRecentFile records a file edited or saved in a Files pane as a
// recent document: the Dock menu, File › Open Recent (here Shell › Open
// Recent) and the system's lists show it, and choosing it comes back
// through openFileFromSystem. Files only previewed are not recorded.
var noteRecentFile = func(path string) {
	if !appRunning || path == "" {
		return
	}
	if err := mygo.App.AddRecentDocument(path); err != nil {
		log.Printf("recent document %s: %v", path, err)
	}
}

// openFileFromSystem shows a file the system asks Desktop to open, from
// Open Recent, the Dock or the file manager: in a Files pane whose folder
// holds it, else in a new Files tab on its folder. A folder opens as that
// tab's folder.
func (a *App) openFileFromSystem(path string) {
	path = filepath.Clean(path)
	info, err := os.Stat(path)
	if err != nil {
		a.err = "Can't open " + filepath.Base(path) + ": " + err.Error()
		a.changed()
		return
	}
	if a.isRemote() {
		a.err = "Files opens this computer's files: switch to it to open " + filepath.Base(path)
		a.changed()
		return
	}
	dir := path
	if !info.IsDir() {
		dir = filepath.Dir(path)
	}
	for i, t := range a.tabs {
		for _, p := range t.panes() {
			if f := p.filesState(); f != nil && !p.closed && filesPathInside(f.Root, path) {
				a.selectTab(i)
				t.setFocus(p)
				a.focusReq = p
				a.openInFiles(p, path, info.IsDir())
				return
			}
		}
	}
	t := a.newTab(dir)
	p := t.Focus
	a.startFiles(p)
	a.openInFiles(p, path, info.IsDir())
}

// openInFiles selects path in a Files pane, opening the folders above it,
// unless it is the pane's folder itself.
func (a *App) openInFiles(p *Pane, path string, dir bool) {
	f := p.filesState()
	if f == nil || path == f.Root {
		a.changed()
		return
	}
	for parent := filepath.Dir(path); filesPathInside(f.Root, parent) && parent != f.Root; parent = filepath.Dir(parent) {
		open := true
		f.Open[parent] = &open
		a.loadFilesDir(p, parent)
	}
	a.selectFile(p, path, dir)
	a.changed()
}

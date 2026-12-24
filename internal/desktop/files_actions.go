package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	filespane "larik/internal/desktop/plugins/files"
)

type filesEdit struct {
	pane              *Pane
	path, kind, name  string
	err               string
	open, focus, busy bool
}

type filesPicker struct {
	source, target *Pane
	paths          []string
	dest           string
	copying, open  bool
}

type filesTransfer struct {
	source, target         *Pane
	sourceRoot, targetRoot string
	paths                  []string
	dest                   string
	copying                bool
	at, done               int
	failures               []string
	lastDest               string
}

type filesConflict struct {
	transfer  *filesTransfer
	src, dest string
	open      bool
}

type filesTrash struct {
	pane  *Pane
	root  string
	paths []string
	open  bool
}

type filesDrag struct {
	source  *Pane
	paths   []string
	copying bool
}

func (a *App) filesDialogs() {
	a.filesEditDialog()
	a.filesPickerDialog()
	a.filesConflictDialog()
	a.filesTrashDialog()
}

func (a *App) beginFilesEdit(p *Pane, path, kind string) {
	if p == nil || p.filesState() == nil || !filespane.WithinRoot(p.filesState().Root, path) || kind == "rename" && path == p.filesState().Root {
		return
	}
	name := ""
	if kind == "rename" {
		name = filepath.Base(path)
	}
	a.filesEdit = &filesEdit{pane: p, path: path, kind: kind, name: name, open: true, focus: true}
}

func (a *App) filesEditDialog() {
	e := a.filesEdit
	if e == nil {
		return
	}
	if e.pane.closed || e.pane.filesState() == nil || !filespane.WithinRoot(e.pane.filesState().Root, e.path) {
		a.filesEdit = nil
		return
	}
	filespane.EditDialog(filespane.EditDialogOptions{
		Open: &e.open, Path: e.path, Kind: e.kind, Name: &e.name,
		Error: e.err, Busy: e.busy, Focus: &e.focus,
		Commit: func() { a.commitFilesEdit(e) },
		Cancel: func() { a.filesEdit = nil },
	})
	if !e.open && a.filesEdit == e {
		a.filesEdit = nil
	}
}

func validFilesName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, `/\`) && strings.IndexByte(name, 0) < 0
}

func (a *App) commitFilesEdit(e *filesEdit) {
	if e.busy || e.pane.filesState() == nil {
		return
	}
	name := strings.TrimSpace(e.name)
	if !validFilesName(name) {
		e.err = "Enter a name without a path separator."
		return
	}
	root := e.pane.filesState().Root
	parent := e.path
	if e.kind == "rename" {
		parent = filepath.Dir(e.path)
	}
	dest := filepath.Join(parent, name)
	if !filespane.WithinRoot(root, dest) || e.kind == "rename" && e.path == root {
		e.err = "The name must stay inside this folder."
		return
	}
	if e.kind == "rename" && dest == e.path {
		a.filesEdit = nil
		return
	}
	if err := filePathStaysInRoot(root, parent); err != nil {
		e.err = err.Error()
		return
	}
	if e.kind == "rename" {
		if err := filePathStaysInRoot(root, e.path); err != nil {
			e.err = err.Error()
			return
		}
	}
	if _, err := os.Lstat(dest); err == nil {
		e.err = "An item with that name already exists."
		return
	} else if !os.IsNotExist(err) {
		e.err = err.Error()
		return
	}
	e.busy = true
	a.filesWork(func() {
		var err error
		switch e.kind {
		case "file":
			var file *os.File
			file, err = os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
			if err == nil {
				err = file.Close()
			}
		case "folder":
			err = os.Mkdir(dest, 0o755)
		case "rename":
			err = os.Rename(e.path, dest)
		default:
			err = errors.New("unknown file action")
		}
		a.filesResult(func() {
			if a.filesEdit != e || e.pane.closed || e.pane.filesState() == nil || e.pane.filesState().Root != root {
				return
			}
			e.busy = false
			if err != nil {
				e.err = err.Error()
				return
			}
			a.filesEdit = nil
			if e.kind == "rename" {
				for old, expanded := range e.pane.filesState().Open {
					if old == e.path || strings.HasPrefix(old, e.path+string(filepath.Separator)) {
						e.pane.filesState().Open[dest+strings.TrimPrefix(old, e.path)] = expanded
						delete(e.pane.filesState().Open, old)
					}
				}
			}
			a.refreshFiles(e.pane)
			open := true
			e.pane.filesState().Open[parent] = &open
			if e.kind == "folder" {
				e.pane.filesState().Open[dest] = &open
			}
			a.selectFilesResult(e.pane, dest)
		})
	})
}

func filePathStaysInRoot(root, path string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if !filespane.WithinRoot(realRoot, realPath) {
		return errors.New("file path resolves outside the explorer folder")
	}
	return nil
}

func (a *App) duplicateFilesEntry(p *Pane, path string) {
	if p == nil || p.filesState() == nil || path == p.filesState().Root || !filespane.WithinRoot(p.filesState().Root, path) {
		return
	}
	root := p.filesState().Root
	a.filesWork(func() {
		err := filePathStaysInRoot(root, path)
		var dest string
		if err == nil {
			dest, err = filespane.DuplicatePath(path)
		}
		a.filesResult(func() {
			if err != nil {
				a.err = "Can't duplicate “" + filepath.Base(path) + "”: " + err.Error()
				return
			}
			if !p.closed && p.filesState() != nil && p.filesState().Root == root {
				a.refreshFiles(p)
				a.selectFilesResult(p, dest)
			}
		})
	})
}

func normalizeFilesSelection(paths []string) []string {
	unique := make([]string, 0, len(paths))
	for _, path := range paths {
		if path != "" && !slices.Contains(unique, path) {
			unique = append(unique, path)
		}
	}
	out := make([]string, 0, len(unique))
	for _, path := range unique {
		nested := false
		for _, other := range unique {
			if other != path && filespane.WithinRoot(other, path) {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, path)
		}
	}
	return out
}

func (a *App) beginFilesPicker(p *Pane, paths []string, copying bool) {
	if p == nil || p.filesState() == nil || a.filesTransfer != nil || a.filesPicker != nil {
		return
	}
	paths = normalizeFilesSelection(paths)
	if len(paths) == 0 {
		return
	}
	a.filesPicker = &filesPicker{source: p, target: p, paths: paths, dest: p.filesState().Root, copying: copying, open: true}
}

func (a *App) filesPickerDialog() {
	q := a.filesPicker
	if q == nil {
		return
	}
	if q.source.closed || q.target.closed || q.source.filesState() == nil || q.target.filesState() == nil {
		a.filesPicker = nil
		return
	}
	action := "Move"
	if q.copying {
		action = "Copy"
	}
	filespane.MoveDialog(filespane.MoveDialogOptions{
		Open: &q.open, Count: len(q.paths), Action: action, Dest: &q.dest, State: q.target.filesState(),
		LoadDir: func(path string) { a.loadFilesDir(q.target, path) },
		Cancel:  func() { a.filesPicker = nil },
		Move: func() {
			a.filesPicker = nil
			a.startFilesTransfer(q.source, q.target, q.paths, q.dest, q.copying)
		},
	})
	if !q.open && a.filesPicker == q {
		a.filesPicker = nil
	}
}

func (a *App) startFilesTransfer(source, target *Pane, paths []string, dest string, copying bool) {
	if a.filesTransfer != nil || source == nil || target == nil || source.filesState() == nil || target.filesState() == nil ||
		!filespane.WithinRoot(target.filesState().Root, dest) {
		return
	}
	paths = normalizeFilesSelection(paths)
	if len(paths) == 0 {
		return
	}
	b := &filesTransfer{source: source, target: target, sourceRoot: source.filesState().Root,
		targetRoot: target.filesState().Root, paths: paths, dest: dest, copying: copying}
	a.filesTransfer = b
	a.nextFilesTransfer(b)
}

func (a *App) transferAlive(b *filesTransfer) bool {
	return a.filesTransfer == b && !b.source.closed && !b.target.closed &&
		b.source.filesState() != nil && b.target.filesState() != nil && b.source.filesState().Root == b.sourceRoot && b.target.filesState().Root == b.targetRoot
}

func (a *App) nextFilesTransfer(b *filesTransfer) {
	if !a.transferAlive(b) {
		a.filesTransfer, a.filesConflict = nil, nil
		return
	}
	for b.at < len(b.paths) {
		src := b.paths[b.at]
		dest := filepath.Join(b.dest, filepath.Base(src))
		if err := filespane.ValidateMove(b.sourceRoot, b.targetRoot, src, b.dest, filePathStaysInRoot); err != nil {
			b.failures = append(b.failures, filepath.Base(src)+": "+err.Error())
			b.at++
			continue
		}
		if src == dest && !b.copying {
			b.at++
			continue
		}
		if _, err := os.Lstat(dest); err == nil {
			a.filesConflict = &filesConflict{transfer: b, src: src, dest: dest, open: true}
			return
		} else if !os.IsNotExist(err) {
			b.failures = append(b.failures, filepath.Base(src)+": "+err.Error())
			b.at++
			continue
		}
		a.performFilesTransfer(b, src, dest, false)
		return
	}
	a.finishFilesTransfer(b)
}

func (a *App) filesConflictDialog() {
	q := a.filesConflict
	if q == nil {
		return
	}
	if !a.transferAlive(q.transfer) {
		a.filesConflict = nil
		return
	}
	choose := func(choice string) {
		a.filesConflict = nil
		b := q.transfer
		switch choice {
		case "replace":
			if q.src == q.dest {
				b.at++
				a.nextFilesTransfer(b)
			} else {
				a.performFilesTransfer(b, q.src, q.dest, true)
			}
		case "both":
			dest, err := filespane.AvailableName(q.dest, filespane.IsDirectory(q.src))
			if err != nil {
				b.failures = append(b.failures, err.Error())
				b.at++
				a.nextFilesTransfer(b)
			} else {
				a.performFilesTransfer(b, q.src, dest, false)
			}
		default:
			b.at++
			a.nextFilesTransfer(b)
		}
	}
	filespane.ConflictDialog(filespane.ConflictDialogOptions{Open: &q.open, Dest: q.dest, Choose: choose})
	if !q.open && a.filesConflict == q {
		choose("skip")
	}
}

func (a *App) trashFilesItem(path string) error {
	if a.filesTrashItem != nil {
		return a.filesTrashItem(path)
	}
	if a.win == nil {
		return errors.New("system Trash is unavailable")
	}
	return mygo.Shell.TrashItem(path)
}

func (a *App) performFilesTransfer(b *filesTransfer, src, dest string, replace bool) {
	a.filesWork(func() {
		err := filespane.ValidateMove(b.sourceRoot, b.targetRoot, src, b.dest, filePathStaysInRoot)
		if err == nil {
			if b.copying {
				err = filespane.CopyPathTo(src, dest, replace, a.trashFilesItem)
			} else {
				err = filespane.MovePath(src, dest, replace, a.trashFilesItem)
			}
		}
		a.filesResult(func() {
			if a.filesTransfer != b {
				return
			}
			if err != nil {
				b.failures = append(b.failures, filepath.Base(src)+": "+err.Error())
			} else {
				b.done++
				b.lastDest = dest
			}
			b.at++
			a.nextFilesTransfer(b)
		})
	})
}

func (a *App) finishFilesTransfer(b *filesTransfer) {
	a.filesTransfer = nil
	if !b.source.closed && b.source.filesState() != nil && b.source.filesState().Root == b.sourceRoot {
		a.refreshFiles(b.source)
	}
	if b.target != b.source && !b.target.closed && b.target.filesState() != nil && b.target.filesState().Root == b.targetRoot {
		a.refreshFiles(b.target)
	}
	if b.lastDest != "" && !b.target.closed && b.target.filesState() != nil && b.target.filesState().Root == b.targetRoot {
		a.selectFilesResult(b.target, b.lastDest)
	}
	if len(b.failures) > 0 {
		a.err = fmt.Sprintf("%d file action(s) failed: %s", len(b.failures), b.failures[0])
	}
}

func (a *App) beginTrashFiles(p *Pane, paths []string) {
	if p == nil || p.filesState() == nil || a.filesTrash != nil || a.filesTransfer != nil {
		return
	}
	paths = normalizeFilesSelection(paths)
	if len(paths) == 0 {
		return
	}
	for _, path := range paths {
		if path == p.filesState().Root || !filespane.WithinRoot(p.filesState().Root, path) {
			return
		}
	}
	a.filesTrash = &filesTrash{pane: p, root: p.filesState().Root, paths: paths, open: true}
}

func (a *App) filesTrashDialog() {
	q := a.filesTrash
	if q == nil {
		return
	}
	if q.pane.closed || q.pane.filesState() == nil || q.pane.filesState().Root != q.root {
		a.filesTrash = nil
		return
	}
	title := fmt.Sprintf("Move %d item(s) to Trash?", len(q.paths))
	if len(q.paths) == 1 {
		title = fmt.Sprintf("Move “%s” to Trash?", filepath.Base(q.paths[0]))
	}
	// TODO(mygo 1.0): ui.AlertDialog takes a signal in 1.0, not a pointer: keep q.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialog returns nothing in 1.0: each button is a ui.AlertButton{Label, Destructive, OnClick} that runs what it does; Escape closes the alert, running none
	// TODO(mygo 1.0): ui.AlertDismissed is gone: Escape closes an alert, running none of its buttons' OnClick
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialog(&q.open, title,
		"You can restore the items from the system Trash until it is emptied.", "Cancel", "Move to Trash").Key("files-trash") {
	case 1:
		a.filesTrash = nil
		a.filesWork(func() {
			var failures []string
			for _, path := range q.paths {
				if err := filePathStaysInRoot(q.root, path); err != nil {
					failures = append(failures, filepath.Base(path)+": "+err.Error())
				} else if err := a.trashFilesItem(path); err != nil {
					failures = append(failures, filepath.Base(path)+": "+err.Error())
				}
			}
			a.filesResult(func() {
				if !q.pane.closed && q.pane.filesState() != nil && q.pane.filesState().Root == q.root {
					a.refreshFiles(q.pane)
				}
				if len(failures) > 0 {
					a.err = fmt.Sprintf("%d item(s) could not be moved to Trash: %s", len(failures), failures[0])
				}
			})
		})
	case 0, ui.AlertDismissed:
		a.filesTrash = nil
	}
}

func (a *App) clickFilesEntry(p *Pane, path string, dir bool, mods ui.Modifiers) {
	change := p.filesState().ClickPath(path, dir, mods, true)
	if change.Apply {
		a.selectFile(p, change.Path, change.Dir)
	}
}

// Operations replace the highlighted selection with their new result.
// Ordinary clicks manage Picked through ClickPath so multi-selection survives.
func (a *App) selectFilesResult(p *Pane, path string) {
	if p.filesState() == nil {
		return
	}
	p.filesState().Picked, p.filesState().Anchor = []string{path}, path
	a.selectFile(p, path, filespane.IsDirectory(path))
}

func (a *App) rightClickFilesEntry(p *Pane, path string, dir bool) {
	change := p.filesState().RightClickPath(path, dir, true)
	if change.Apply {
		a.selectFile(p, change.Path, change.Dir)
	}
}

func (a *App) dragFilesEntry(item ui.Element, p *Pane, entry filespane.Entry) {
	c := ui.Current()
	item.Drag(filesDrag{source: p, paths: p.filesState().DragPaths(entry.Path), copying: c.Modifiers()&ui.Alt != 0})
}

func (a *App) filesDropTarget(item ui.Element, p *Pane, dest string, opacity float32, accent s.Color) {
	// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
	if _, over := ui.DragOver[filesDrag](item); over {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		item.Background(accent.Alpha(opacity))
	}
	// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
	if drag, ok := ui.Drop[filesDrag](item); ok {
		a.startFilesTransfer(drag.source, p, drag.paths, dest, drag.copying)
	}
}

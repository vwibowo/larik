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

	"larik/internal/desktop/pane"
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

// filesDrag is entries dragged from a Files pane: the one pressed, which
// with the selection it is in says what moves as it drops.
type filesDrag struct {
	source *Pane
	entry  string
}

// filesDialogs makes the Files panes' dialogs once: each shows while the
// host has its operation pending.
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
	filespane.EditDialog(a.revision(), func() *filespane.EditDialogOptions {
		e := a.filesEdit
		if e == nil || e.pane.closed || e.pane.filesState() == nil || !filespane.WithinRoot(e.pane.filesState().Root, e.path) {
			return nil
		}
		return &filespane.EditDialogOptions{
			Key: e, Path: e.path, Kind: e.kind, Name: &e.name,
			Error: e.err, Busy: e.busy,
			Commit: func() { a.commitFilesEdit(e) },
			Cancel: func() {
				if a.filesEdit == e {
					a.filesEdit = nil
				}
			},
		}
	})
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
	filespane.MoveDialog(a.revision(), func() *filespane.MoveDialogOptions {
		q := a.filesPicker
		if q == nil || q.source.closed || q.target.closed || q.source.filesState() == nil || q.target.filesState() == nil {
			return nil
		}
		action := "Move"
		if q.copying {
			action = "Copy"
		}
		return &filespane.MoveDialogOptions{
			Key: q, Count: len(q.paths), Action: action, Dest: &q.dest, State: q.target.filesState(),
			LoadDir: func(path string) { a.loadFilesDir(q.target, path) },
			Cancel: func() {
				if a.filesPicker == q {
					a.filesPicker = nil
				}
			},
			Move: func() {
				a.filesPicker = nil
				a.startFilesTransfer(q.source, q.target, q.paths, q.dest, q.copying)
			},
		}
	})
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

func (a *App) filesConflictChoice(q *filesConflict) func(string) {
	return func(choice string) {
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
}

func (a *App) filesConflictDialog() {
	filespane.ConflictDialog(a.revision(), func() *filespane.ConflictDialogOptions {
		q := a.filesConflict
		if q == nil || !a.transferAlive(q.transfer) {
			return nil
		}
		return &filespane.ConflictDialogOptions{Key: q, Dest: q.dest, Choose: a.filesConflictChoice(q)}
	})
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
	rev := a.revision()
	current := func() *filesTrash {
		q := a.filesTrash
		if q == nil || q.pane.closed || q.pane.filesState() == nil || q.pane.filesState().Root != q.root {
			return nil
		}
		return q
	}
	open := ui.NewSignal(false)
	ui.Watch(pane.Live(rev, func() bool { return current() != nil }), func(on, _ bool) { open.Set(on) })
	ui.Watch(open.Get, func(on, was bool) {
		if was && !on && a.filesTrash != nil {
			a.filesTrash = nil // Escape
			rev.Bump()
		}
	})
	title := pane.Live(rev, func() string {
		q := current()
		switch {
		case q == nil:
			return ""
		case len(q.paths) == 1:
			return fmt.Sprintf("Move “%s” to Trash?", filepath.Base(q.paths[0]))
		}
		return fmt.Sprintf("Move %d item(s) to Trash?", len(q.paths))
	})
	ui.AlertDialog(open, title, "You can restore the items from the system Trash until it is emptied.",
		ui.AlertButton{Label: "Cancel", OnClick: func() { a.filesTrash = nil; rev.Bump() }},
		ui.AlertButton{Label: "Move to Trash", Destructive: true, OnClick: func() {
			q := current()
			a.filesTrash = nil
			rev.Bump()
			if q == nil {
				return
			}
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
		}})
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
	item.Drag(filesDrag{source: p, entry: entry.Path})
}

// filesDropTarget takes the entries dragged onto item into dest: the
// selection the drag started from, copied with Option held as they drop.
func (a *App) filesDropTarget(item ui.Element, p *Pane, dest string, opacity float32, accent s.Color) {
	c := ui.Current()
	over := ui.NewSignal(false)
	item.Style(s.When(over.Get, s.Background(accent.Alpha(opacity))))
	item.OnDragOver(func(_ filesDrag, in bool) { over.Set(in) })
	item.OnDrop(func(drag filesDrag, _ ui.Point) {
		over.Set(false)
		if drag.source.closed || drag.source.filesState() == nil {
			return
		}
		paths := drag.source.filesState().DragPaths(drag.entry)
		a.startFilesTransfer(drag.source, p, paths, dest, c.Modifiers()&ui.Alt != 0)
		a.bump()
	})
}

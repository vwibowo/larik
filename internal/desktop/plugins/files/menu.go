package files

import (
	"path/filepath"
	"slices"

	"github.com/egoist/mygo/ui"
)

type MenuOptions struct {
	State     *State
	Path      string
	Dir, Root bool
	Bulk      bool
	Remote    bool
	OpenPath  func(string)
	ShowFile  func(string)
	CopyText  func(string)
	BeginEdit func(string, string)
	Duplicate func(string)
	Copy      func([]string)
	Move      func([]string)
	Trash     func([]string, bool)
}

// Menu builds the actions for one entry. Host callbacks own dialogs and I/O.
func Menu(m *ui.Menu, v MenuOptions) {
	f, path := v.State, v.Path
	if f == nil || !WithinRoot(f.Root, path) {
		return
	}
	bulk := v.Bulk && !v.Root
	if bulk && !slices.Contains(f.Picked, path) {
		f.Picked, f.Anchor = []string{path}, path
	}
	if v.Dir {
		m.Item("New File…").OnClick(func() {
			v.BeginEdit(path, "file")
		})
		m.Item("New Folder…").OnClick(func() {
			v.BeginEdit(path, "folder")
		})
		m.Separator()
	}
	if !v.Remote {
		m.Item("Open externally").OnClick(func() {
			if v.OpenPath != nil {
				v.OpenPath(path)
			}
		})
		m.Item(RevealLabel()).OnClick(func() {
			if v.ShowFile != nil {
				v.ShowFile(path)
			}
		})
	}
	m.Item("Copy Path").OnClick(func() {
		if v.CopyText != nil {
			v.CopyText(path)
		}
	})
	if v.Root {
		return
	}
	paths := []string{path}
	if bulk {
		paths = slices.Clone(f.Picked)
	}
	m.Item("Copy Relative Path").OnClick(func() {
		if v.CopyText != nil {
			rel, _ := filepath.Rel(f.Root, path)
			v.CopyText(rel)
		}
	})
	m.Separator()
	if len(paths) == 1 {
		m.Item("Rename…").OnClick(func() { v.BeginEdit(path, "rename") })
		m.Item("Duplicate").OnClick(func() { v.Duplicate(path) })
	}
	m.Item("Copy To…").OnClick(func() {
		v.Copy(paths)
	})
	m.Item("Move To…").OnClick(func() {
		v.Move(paths)
	})
	m.Item("Move to Trash…").OnClick(func() {
		v.Trash(paths, bulk)
	})
}

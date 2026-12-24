package files

import (
	"path/filepath"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type EditDialogOptions struct {
	Open   *bool
	Path   string
	Kind   string
	Name   *string
	Error  string
	Busy   bool
	Focus  *bool
	Commit func()
	Cancel func()
}

func EditDialog(v EditDialogOptions) {
	title := "Rename"
	switch v.Kind {
	case "file":
		title = "New File"
	case "folder":
		title = "New Folder"
	}
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(v.Open, func() {
		ui.Column().Style(s.Width(340), s.Gap(10)).Children(func() {
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Text(filepath.Base(v.Path)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			field := ui.TextInput(v.Name).Placeholder("Name").OnSubmit(v.Commit).Key("files-name").Label("Name").Style(s.Width(s.Fill))
			if *v.Focus {
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				field.Focus().SetTextSelection(0, utf8.RuneCountInString(*v.Name))
				*v.Focus = false
			}
			if v.Error != "" {
				ui.Text(v.Error).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			}
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				ui.Button("Cancel").Key("cancel").OnClick(func() {
					v.Cancel()
				})
				ui.Button(title).Key("commit").Disabled(v.Busy).OnClick(func() {
					v.Commit()
				})
			})
		})
	}).Key("files-edit").
		Label(title)
}

type MoveDialogOptions struct {
	Open    *bool
	Count   int
	Action  string
	Dest    *string
	State   *State
	LoadDir func(string)
	Move    func()
	Cancel  func()
}

func MoveDialog(v MoveDialogOptions) {
	action := v.Action
	if action == "" {
		action = "Move"
	}
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(v.Open, func() {
		ui.Column().Style(s.Width(410), s.Gap(10)).Children(func() {
			ui.Textf("%s %d item(s) to…", action, v.Count).Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Text("Choose a folder in this explorer").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.ScrollView().Style(s.Height(300)).Children(func() {
				ui.Tree(func() { moveFolders(v, v.State.Root, 0) })
			})
			ui.Text(*v.Dest).Style(s.FontSize(11), s.SingleLine(true)).Tooltip(*v.Dest)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("Cancel").OnClick(func() {
					v.Cancel()
				})
				ui.Button(action).OnClick(func() {
					v.Move()
				})
			})
		})
	}).Key("files-move").
		Label(action + " files")
}

func moveFolders(v MoveDialogOptions, dir string, depth int) {
	if depth > 80 {
		return
	}
	f := v.State
	v.LoadDir(dir)
	open := f.Open[dir]
	if open == nil {
		value := dir == f.Root
		open = &value
		f.Open[dir] = open
	}
	// TODO(mygo 1.0): ui.TreeItem is gone: ui.Tree(roots, key, children, row) makes the tree from data, and what is open is .Expanded(set), a *ui.Set of keys
	item := ui.TreeItem(filepath.Base(dir), open, func() {
		if *open {
			if entries := f.Dirs[dir]; entries != nil && entries.Loaded {
				for _, e := range entries.Entries {
					if e.Dir {
						moveFolders(v, e.Path, depth+1)
					}
				}
			}
		}
	}).Key("move-" + dir).
		Selected(*v.Dest == dir)
	if item.Clicked() {
		*v.Dest = dir
		*open = true
	}
}

type ConflictDialogOptions struct {
	Open   *bool
	Dest   string
	Choose func(string)
}

func ConflictDialog(v ConflictDialogOptions) {
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(v.Open, func() {
		ui.Column().Style(s.Width(410), s.Gap(10)).Children(func() {
			ui.Text("An item already exists").Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Textf("“%s” already exists in %s. Replace moves the existing item to Trash.", filepath.Base(v.Dest), filepath.Dir(v.Dest)).Style(s.FontSize(12))
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("Skip").OnClick(func() {
					v.Choose("skip")
				})
				ui.Button("Keep Both").OnClick(func() {
					v.Choose("both")
				})
				ui.Button("Replace").OnClick(func() {
					v.Choose("replace")
				})
			})
		})
	}).Key("files-conflict").
		Label("File name conflict")
}

package files

import (
	"path/filepath"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

// EditDialogOptions are a pending new file, new folder or rename. Key is
// the edit's identity: the dialog opens anew for another.
type EditDialogOptions struct {
	Key    any
	Path   string
	Kind   string
	Name   *string
	Error  string
	Busy   bool
	Commit func()
	Cancel func()
}

// EditDialog shows the dialog of the edit current returns, while it
// returns one.
func EditDialog(rev *pane.Rev, current func() *EditDialogOptions) {
	key := func() any {
		if o := current(); o != nil {
			return o.Key
		}
		return nil
	}
	cancel := func() {
		if o := current(); o != nil && o.Cancel != nil {
			o.Cancel()
		}
	}
	pane.Modal(rev, key, cancel, func(panel ui.Element) {
		v := current()
		if v == nil {
			return
		}
		title := "Rename"
		switch v.Kind {
		case "file":
			title = "New File"
		case "folder":
			title = "New Folder"
		}
		panel.Key("files-edit").Label(title)
		name := pane.Ptr(rev, v.Name)
		commit := func() {
			if o := current(); o != nil {
				o.Commit()
				rev.Bump()
			}
		}
		ui.Column().Style(s.Width(340), s.Gap(10)).Children(func() {
			ui.Text(title).Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Text(filepath.Base(v.Path)).Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			field := ui.TextInput(name).Placeholder("Name").OnSubmit(commit)
			field.Key("files-name").Label("Name").Style(s.Width(s.Fill))
			field.Focus()
			field.SetTextSelection(0, utf8.RuneCountInString(*v.Name))
			errText := pane.Live(rev, func() string {
				if o := current(); o != nil {
					return o.Error
				}
				return ""
			})
			ui.Show(func() bool { return errText() != "" }, func() {
				ui.Text(errText).Style(s.FontSize(12), s.TextColor(s.Palette.Danger))
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End), s.Align(s.Center)).Children(func() {
				ui.Button("Cancel").Key("cancel").OnClick(func() {
					cancel()
					rev.Bump()
				})
				ui.Button(title).Key("commit").Disabled(pane.Bool(rev, func() bool {
					o := current()
					return o == nil || o.Busy
				})).OnClick(commit)
			})
		})
	})
}

// MoveDialogOptions are a pending copy or move of Count items to a folder
// the user picks.
type MoveDialogOptions struct {
	Key     any
	Count   int
	Action  string
	Dest    *string
	State   *State
	LoadDir func(string)
	Move    func()
	Cancel  func()
}

func MoveDialog(rev *pane.Rev, current func() *MoveDialogOptions) {
	key := func() any {
		if o := current(); o != nil {
			return o.Key
		}
		return nil
	}
	cancel := func() {
		if o := current(); o != nil && o.Cancel != nil {
			o.Cancel()
		}
	}
	pane.Modal(rev, key, cancel, func(panel ui.Element) {
		v := current()
		if v == nil {
			return
		}
		action := v.Action
		if action == "" {
			action = "Move"
		}
		panel.Key("files-move").Label(action + " files")
		f := v.State
		dest := pane.Ptr(rev, v.Dest)
		open := ui.NewSet(f.Root)
		v.LoadDir(f.Root)
		folders := func(dir string) []string {
			rev.Track()
			d := f.Dirs[dir]
			if d == nil || !d.Loaded {
				return []string{}
			}
			var out []string
			for _, e := range d.Entries {
				if e.Dir {
					out = append(out, e.Path)
				}
			}
			if out == nil {
				out = []string{}
			}
			return out
		}
		ui.WatchFunc(open.Keys, func(keys, _ []string) {
			for _, dir := range keys {
				v.LoadDir(dir)
			}
		}, nil)
		ui.Column().Style(s.Width(410), s.Gap(10)).Children(func() {
			ui.Textf("%s %d item(s) to…", action, v.Count).Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Text("Choose a folder in this explorer").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			ui.Tree([]string{f.Root}, func(dir string) string { return dir }, folders, func(dir string, _ ui.TreeRow) {
				ui.Text(filepath.Base(dir)).Style(s.SingleLine(true), s.Ellipsis("…"))
			}).Expanded(open).Select(dest).RowLabel(filepath.Base).Label("Folders").
				Style(s.Height(300))
			ui.Text(dest).Style(s.FontSize(11), s.SingleLine(true)).Tooltip(dest)
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("Cancel").OnClick(func() {
					cancel()
					rev.Bump()
				})
				ui.Button(action).OnClick(func() {
					if o := current(); o != nil {
						o.Move()
						rev.Bump()
					}
				})
			})
		})
	})
}

// ConflictDialogOptions ask what to do about an item already at Dest.
type ConflictDialogOptions struct {
	Key    any
	Dest   string
	Choose func(string)
}

func ConflictDialog(rev *pane.Rev, current func() *ConflictDialogOptions) {
	key := func() any {
		if o := current(); o != nil {
			return o.Key
		}
		return nil
	}
	choose := func(what string) {
		if o := current(); o != nil {
			o.Choose(what)
			rev.Bump()
		}
	}
	pane.Modal(rev, key, func() { choose("skip") }, func(panel ui.Element) {
		v := current()
		if v == nil {
			return
		}
		panel.Key("files-conflict").Label("File name conflict")
		ui.Column().Style(s.Width(410), s.Gap(10)).Children(func() {
			ui.Text("An item already exists").Style(s.FontSize(16), s.FontWeight(s.Bold))
			ui.Textf("“%s” already exists in %s. Replace moves the existing item to Trash.", filepath.Base(v.Dest), filepath.Dir(v.Dest)).Style(s.FontSize(12))
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				ui.Button("Skip").OnClick(func() { choose("skip") })
				ui.Button("Keep Both").OnClick(func() { choose("both") })
				ui.Button("Replace").OnClick(func() { choose("replace") })
			})
		})
	})
}

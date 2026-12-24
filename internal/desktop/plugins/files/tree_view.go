package files

import (
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/pane"
)

type TreeViewOptions struct {
	Rev                         *pane.Rev
	State                       *State
	MoreIcon                    *ui.SVG
	Bulk, CanBrowse             bool
	Menu                        func(*ui.Menu, string, bool, bool)
	DropTarget                  func(ui.Element, string, float32)
	BrowseRoot, Refresh, Search func()
	LoadDir                     func(string)
	SelectNone                  func()
	Trash                       func([]string)
	ClickFile                   func(string, bool, ui.Modifiers)
	RightClick                  func(string, bool)
	DragItem                    func(ui.Element, Entry)
	// FocusTree asks for the keyboard focus in the tree; OnTreeFocus is
	// told once the tree took it.
	FocusTree   func() bool
	OnTreeFocus func()
}

// treeNode is a row of the Files tree: an entry, or a note in place of a
// folder's entries (loading, an error, empty).
type treeNode struct {
	Entry
	Note string
}

func (n treeNode) key() string {
	if n.Note != "" {
		return "\x00" + n.Path + "\x00" + n.Note
	}
	return n.Path
}

// treeKids are the rows under dir, as the search or the folders loaded
// say, nil for a file.
func (f *State) treeKids(dir string, root bool) []treeNode {
	var entries []Entry
	if f.HasQuery() {
		entries = f.Search.Tree[dir]
	} else {
		d := f.Dirs[dir]
		switch {
		case d == nil || !d.Loaded:
			return []treeNode{{Entry: Entry{Path: dir}, Note: "Loading…"}}
		case d.Err != "":
			return []treeNode{{Entry: Entry{Path: dir}, Note: "Can't open folder: " + d.Err}}
		}
		entries = d.Entries
		if len(entries) == 0 && root {
			return []treeNode{{Entry: Entry{Path: dir}, Note: "This folder is empty"}}
		}
	}
	out := make([]treeNode, len(entries))
	for i, e := range entries {
		out[i] = treeNode{Entry: e}
	}
	if out == nil {
		out = []treeNode{}
	}
	return out
}

// opened tells whether the folder at path shows its entries.
func (f *State) opened(path string) bool {
	if open := f.Open[path]; open != nil {
		return *open
	}
	return f.HasQuery()
}

// VisibleRows are the paths the tree shows, in order: the rows a Shift
// click selects a range of, and Select All selects.
func (f *State) VisibleRows() []string {
	var rows []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 80 {
			return
		}
		for _, n := range f.treeKids(dir, depth == 0) {
			if n.Note != "" {
				continue
			}
			rows = append(rows, n.Path)
			if n.Dir && f.opened(n.Path) {
				walk(n.Path, depth+1)
			}
		}
	}
	walk(f.Root, 0)
	return rows
}

func (f *State) searchStatus() string {
	switch {
	case f.Search.Loading:
		return "Searching…"
	case f.Search.Err != "":
		return f.Search.Err
	case f.Search.More:
		return fmt.Sprintf("First %d matches · refine your search", MaxFileMatches)
	case f.Search.Matches == 0:
		return "No matching files or folders"
	}
	return fmt.Sprintf("%d matches", f.Search.Matches)
}

func TreeView(theme *ui.Theme, v TreeViewOptions) {
	f := v.State
	rev := v.Rev
	var searchField ui.Element
	query := pane.Field(rev, func() string { return f.Query }, func(q string) { f.Query = q })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Gap(3), s.Padding(6, 6, 6, 9), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			field := ui.SearchField(query).Placeholder("Find files")
			field.OnChange(func() {
				f.Query = query.Peek()
				f.FocusTreePending = false
				v.Search()
				rev.Bump()
			})
			field.Key("file-search").Label("Search files and folders").Style(s.Grow(1), s.MinWidth(0)).
				OnShortcut(0, ui.KeyEscape, func() { f.Query = ""; v.Search(); rev.Bump() })
			searchField = field.Element
			ui.Watch(pane.Live(rev, func() bool { return f.FocusSearch }), func(want, _ bool) {
				if want {
					searchField.Focus()
					f.FocusSearch = false
				}
			})
			more := ui.Box().Key("files-more").Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(6),
				s.Hover(s.Background(theme.SurfaceHover))).Focusable().Label("More").Tooltip("More")
			more.Children(func() {
				ui.Icon(v.MoreIcon).Style(s.Width(15), s.Height(15), s.TextColor(theme.Text))
			}).Menu(func(m *ui.Menu) {
				m.Item("Refresh").Shortcut(ui.Cmd, ui.KeyR).OnClick(func() {
					v.Refresh()
					rev.Bump()
				})
				m.Separator()
				m.Item("Show hidden files").Checked(f.ShowHidden).OnClick(func() {
					f.ShowHidden = !f.ShowHidden
					v.Refresh()
					rev.Bump()
				})
				m.Item("Show ignored files").Checked(f.ShowIgnored).OnClick(func() {
					f.ShowIgnored = !f.ShowIgnored
					v.Refresh()
					rev.Bump()
				})
				if v.CanBrowse {
					m.Separator()
					m.Item("Choose Folder…").Tooltip(f.Root).OnClick(func() {
						v.BrowseRoot()
						rev.Bump()
					})
				}
			})
		})
		ui.Show(pane.Bool(rev, f.HasQuery), func() {
			ui.Text(pane.Live(rev, f.searchStatus)).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Padding(7, 12))
		})
		scroll := ui.Column().Key("files-scroll").Style(s.Grow(1), s.MinHeight(0)).Label("Files tree area " + filepath.Base(f.Root))
		scroll.ContextMenu(func(m *ui.Menu) { v.Menu(m, f.Root, true, true) })
		if v.Bulk {
			v.DropTarget(scroll, f.Root, 0.12)
		}
		scroll.Children(func() {
			treeView(v)
		})
	})
}

func treeView(v TreeViewOptions) {
	f := v.State
	rev := v.Rev
	// The folders open, mirrored with f.Open, which the host also writes.
	open := ui.NewSet[string]()
	openKeys := func() []string {
		var keys []string
		for path, on := range f.Open {
			if on != nil && *on {
				keys = append(keys, path)
			}
		}
		slices.Sort(keys)
		return keys
	}
	ui.WatchFunc(pane.Live(rev, openKeys), func(keys, _ []string) {
		if !slices.Equal(keys, sortedKeys(open.PeekKeys())) {
			open.Replace(keys...)
		}
	}, slices.Equal)
	ui.WatchFunc(func() []string { return sortedKeys(open.Keys()) }, func(keys, _ []string) {
		changed := false
		for path, on := range f.Open {
			if on != nil && *on && !slices.Contains(keys, path) {
				off := false
				f.Open[path] = &off
				changed = true
			}
		}
		for _, path := range keys {
			if on := f.Open[path]; on == nil || !*on {
				yes := true
				f.Open[path] = &yes
				changed = true
				if !f.HasQuery() {
					v.LoadDir(path)
				}
			}
		}
		if changed {
			rev.Bump()
		}
	}, slices.Equal)
	// The root's entries load as the tree shows them.
	ui.Watch(pane.Live(rev, func() string {
		if f.HasQuery() {
			return ""
		}
		return f.Root
	}), func(root, _ string) {
		if root != "" {
			v.LoadDir(root)
		}
	})
	roots := pane.Live(rev, func() []treeNode { return f.treeKids(f.Root, true) })
	children := func(n treeNode) []treeNode {
		if !n.Dir || n.Note != "" {
			return nil
		}
		rev.Track()
		return f.treeKids(n.Path, false)
	}
	var tree *ui.TreeElement[treeNode, string]
	tree = ui.Tree(roots, treeNode.key, children, func(n treeNode, r ui.TreeRow) {
		if n.Note != "" {
			ui.Text(n.Note).Style(s.FontSize(12), s.Opacity(0.6), s.SingleLine(true))
			return
		}
		row := r.Element()
		row.Selected(pane.Bool(rev, func() bool { return f.PickedPath(n.Path) }))
		// The label, not the whole row, takes clicks: the row's arrow opens
		// and closes the folder on its own.
		label := ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(filepath.Base(n.Path)).Style(s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
		})
		label.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind != ui.PointerPress {
				return
			}
			if ev.Button == 1 {
				v.RightClick(n.Path, n.Dir)
				rev.Bump()
				return
			}
			if ev.Button != 0 {
				return
			}
			if n.Dir {
				toggle, extend := SelectionModifiers(ev.Mods)
				if !v.Bulk || !toggle && !extend {
					open.Add(n.Path)
				}
			}
			v.ClickFile(n.Path, n.Dir, ev.Mods)
			rev.Bump()
		})
		row.ContextMenu(func(m *ui.Menu) { v.Menu(m, n.Path, n.Dir, false) })
		v.DragItem(row, n.Entry)
		if v.Bulk && n.Dir {
			v.DropTarget(row, n.Path, 0.2)
		}
	}).Expanded(open).RowLabel(func(n treeNode) string {
		if n.Note != "" {
			return n.Note
		}
		return filepath.Base(n.Path)
	}).Label("Files")
	tree.Key("files-tree").Style(s.Padding(6, 8), s.Grow(1), s.MinHeight(0))
	if v.Bulk {
		tree.OnShortcut(ui.Cmd, ui.KeyA, func() {
			f.Picked = f.VisibleRows()
			if len(f.Picked) > 0 {
				f.Anchor = f.Picked[0]
			}
			rev.Bump()
		}).
			OnShortcut(0, ui.KeyEscape, func() { f.Picked = nil; v.SelectNone(); rev.Bump() }).
			OnShortcut(ui.Cmd, ui.KeyBackspace, func() { v.Trash(slices.Clone(f.Picked)) })
	}
	// Focus requests: the tree takes the focus, and its chosen row shows.
	// It waits for the rows to load, as the request may come first.
	ui.Watch(pane.Live(rev, func() bool {
		ready := f.HasQuery() && !f.Search.Loading || !f.HasQuery() && f.Dirs[f.Root] != nil && f.Dirs[f.Root].Loaded
		return ready && v.FocusTree != nil && v.FocusTree()
	}), func(want, _ bool) {
		if !want {
			return
		}
		tree.Focus()
		if v.OnTreeFocus != nil {
			v.OnTreeFocus()
		}
	})
}

func sortedKeys(keys []string) []string {
	keys = slices.Clone(keys)
	slices.Sort(keys)
	return keys
}

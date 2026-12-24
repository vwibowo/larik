package files

import (
	"fmt"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type TreeViewOptions struct {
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
	FocusTree                   bool
	OnTreeFocus                 func()
	onRow                       func(ui.Element, string)
}

func TreeView(theme *ui.Theme, v TreeViewOptions) {
	f := v.State
	var first, selected, searchField ui.Element
	hasFirst, hasSelected := false, false
	v.onRow = func(item ui.Element, path string) {
		if !hasFirst {
			first, hasFirst = item, true
		}
		if path == f.Selected {
			selected, hasSelected = item, true
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Gap(3), s.Padding(6, 6, 6, 9), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep f.Query in a *ui.Signal and pass it
			field := ui.SearchField(&f.Query).Placeholder("Find files").
				OnChange(func() { f.FocusTreePending = false; v.Search() }).Key("file-search").Label("Search files and folders").Style(s.Grow(1), s.MinWidth(0)).
				OnShortcut(0, ui.KeyEscape, func() { f.Query = ""; v.Search() })
			searchField = field
			if f.FocusSearch {
				// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
				field.Focus()
				f.FocusSearch = false
			}
			more := ui.Box().Key("files-more").Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(6)).Focusable().Label("More").Tooltip("More")
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if more.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				more.Background(theme.SurfaceHover)
			}
			more.Children(func() {
				// TODO(mygo 1.0): .TextColor(theme.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(v.MoreIcon).Style(s.Width(15), s.Height(15), s.TextColor(theme.Text))
			}).Menu(func(m *ui.Menu) {
				m.Item("Refresh").Shortcut(ui.Cmd, ui.KeyR).OnClick(func() {
					v.Refresh()
				})
				m.Separator()
				// TODO(mygo 1.0): this handler changes f.ShowHidden, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.Item("Show hidden files").Checked(f.ShowHidden).OnClick(func() {
					f.ShowHidden = !f.ShowHidden
					v.Refresh()
				})
				// TODO(mygo 1.0): this handler changes f.ShowIgnored, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				m.Item("Show ignored files").Checked(f.ShowIgnored).OnClick(func() {
					f.ShowIgnored = !f.ShowIgnored
					v.Refresh()
				})
				if v.CanBrowse {
					m.Separator()
					m.Item("Choose Folder…").Tooltip(f.Root).OnClick(func() {
						v.BrowseRoot()
					})
				}
			})
		})
		if f.HasQuery() {
			status := fmt.Sprintf("%d matches", f.Search.Matches)
			switch {
			case f.Search.Loading:
				status = "Searching…"
			case f.Search.Err != "":
				status = f.Search.Err
			case f.Search.More:
				status = fmt.Sprintf("First %d matches · refine your search", MaxFileMatches)
			case f.Search.Matches == 0:
				status = "No matching files or folders"
			}
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(status).Style(s.FontSize(11), s.TextColor(theme.TextMuted), s.Padding(7, 12))
		}
		scroll := ui.ScrollView().Key("files-scroll").Style(s.Grow(1)).Label("Files tree area " + filepath.Base(f.Root))
		scroll.ContextMenu(func(m *ui.Menu) { v.Menu(m, f.Root, true, true) })
		if v.Bulk {
			v.DropTarget(scroll, f.Root, 0.12)
		}
		scroll.Children(func() {
			if !f.HasQuery() {
				v.LoadDir(f.Root)
			}
			f.Rows = f.Rows[:0]
			tree := ui.Tree(func() { treeChildren(v, f.Root, 0) }).Key("files-tree").Style(s.Padding(6, 8))
			if v.Bulk {
				tree.OnShortcut(ui.Cmd, ui.KeyA, func() {
					f.Picked = slices.Clone(f.Rows)
					if len(f.Picked) > 0 {
						f.Anchor = f.Picked[0]
					}
				}).
					OnShortcut(0, ui.KeyEscape, func() { f.Picked = nil; v.SelectNone() }).
					OnShortcut(ui.Cmd, ui.KeyBackspace, func() { v.Trash(slices.Clone(f.Picked)) })
			}
			f.LastRows = slices.Clone(f.Rows)
		})
	})
	if v.FocusTree {
		focused := true
		switch {
		case hasSelected:
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			selected.Focus()
		case hasFirst:
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			first.Focus()
		case f.HasQuery() && !f.Search.Loading,
			!f.HasQuery() && f.Dirs[f.Root] != nil && f.Dirs[f.Root].Loaded:
			// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
			searchField.Focus()
		default:
			focused = false
		}
		if focused && v.OnTreeFocus != nil {
			v.OnTreeFocus()
		}
	}
}

func treeChildren(v TreeViewOptions, dir string, depth int) {
	if depth > 80 { // avoid building an unbounded widget tree
		return
	}
	f := v.State
	var entries []Entry
	if f.HasQuery() {
		entries = f.Search.Tree[dir]
	} else {
		d := f.Dirs[dir]
		if d == nil || !d.Loaded {
			// TODO(mygo 1.0): ui.TreeItem is gone: ui.Tree(roots, key, children, row) makes the tree from data, and what is open is .Expanded(set), a *ui.Set of keys
			ui.TreeItem("Loading…", nil, nil).Disabled(true)
			return
		}
		if d.Err != "" {
			ui.TreeItem("Can't open folder: "+d.Err, nil, nil).Disabled(true)
			return
		}
		entries = d.Entries
		if len(entries) == 0 && dir == f.Root {
			ui.TreeItem("This folder is empty", nil, nil).Disabled(true)
		}
	}
	for _, entry := range entries {
		e := entry
		f.Rows = append(f.Rows, e.Path)
		if e.Dir {
			open := f.Open[e.Path]
			if open == nil {
				initial := f.HasQuery()
				open = &initial
				f.Open[e.Path] = open
			}
			item := ui.TreeItem(filepath.Base(e.Path), open, func() {
				if *open && !f.HasQuery() {
					v.LoadDir(e.Path)
				}
				treeChildren(v, e.Path, depth+1)
			}).Key(e.Path).
				Selected(f.PickedPath(e.Path))
			if v.onRow != nil {
				v.onRow(item, e.Path)
			}
			if item.Clicked() {
				toggle, extend := SelectionModifiers(item.ClickModifiers())
				if !v.Bulk || !toggle && !extend {
					*open = true
					if !f.HasQuery() {
						v.LoadDir(e.Path)
					}
				}
				v.ClickFile(e.Path, true, item.ClickModifiers())
			}
			if item.RightClicked() {
				v.RightClick(e.Path, true)
			}
			item.ContextMenu(func(m *ui.Menu) { v.Menu(m, e.Path, true, false) })
			v.DragItem(item, e)
			if v.Bulk {
				v.DropTarget(item, e.Path, 0.2)
			}
		} else {
			item := ui.TreeItem(filepath.Base(e.Path), nil, nil).Key(e.Path).Selected(f.PickedPath(e.Path))
			if v.onRow != nil {
				v.onRow(item, e.Path)
			}
			if item.Clicked() {
				v.ClickFile(e.Path, false, item.ClickModifiers())
			}
			if item.RightClicked() {
				v.RightClick(e.Path, false)
			}
			item.ContextMenu(func(m *ui.Menu) { v.Menu(m, e.Path, false, false) })
			v.DragItem(item, e)
		}
	}
}

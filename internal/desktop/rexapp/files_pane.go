package rexapp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"larik/internal/desktop/rexapp/internal/filespane"
)

// savedFiles contains navigation preferences, never file contents.
type savedFiles struct {
	Root        string  `json:"root,omitempty"`
	Selected    string  `json:"selected,omitempty"`
	Query       string  `json:"query,omitempty"`
	ShowHidden  bool    `json:"show_hidden,omitempty"`
	ShowIgnored bool    `json:"show_ignored,omitempty"`
	Wrap        bool    `json:"wrap,omitempty"`
	TreeWidth   float32 `json:"tree_width,omitempty"`
}

func (p *Pane) filesSnapshot() *savedFiles {
	if p.files == nil {
		return nil
	}
	f := p.files
	return &savedFiles{Root: f.Root, Selected: f.Selected, Query: f.Query, ShowHidden: f.ShowHidden,
		ShowIgnored: f.ShowIgnored, Wrap: f.Wrap, TreeWidth: f.TreeW}
}

func (a *App) startFiles(p *Pane) { a.startFilesSaved(p, nil) }

func (a *App) startFilesSaved(p *Pane, saved *savedFiles) {
	if p == nil || p.closed || !p.empty {
		return
	}
	root := p.startDir
	if saved != nil && saved.Root != "" {
		root = saved.Root
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		root = p.startDir
	}
	f := filespane.NewState(filepath.Clean(root))
	f.ShowHidden, f.ShowIgnored, f.Wrap = prefs.FilesShowHidden, prefs.FilesShowIgnored, prefs.FilesWrap
	if saved != nil {
		f.Query, f.ShowHidden, f.ShowIgnored, f.Wrap = saved.Query, saved.ShowHidden, saved.ShowIgnored, saved.Wrap
		if saved.TreeWidth >= 120 && saved.TreeWidth <= 800 {
			f.TreeW = saved.TreeWidth
		}
	}
	p.empty, p.files, p.startDir, p.info.Dir = false, f, f.Root, f.Root
	if f.HasQuery() {
		a.searchFiles(p)
	}
	if saved != nil && saved.Selected != "" && filesPathInside(f.Root, saved.Selected) {
		if info, err := os.Stat(saved.Selected); err == nil {
			a.selectFile(p, saved.Selected, info.IsDir())
		}
	}
	if p.Tab != nil && a.tab() == p.Tab && p.Tab.Focus == p {
		a.focusReq = p
	}
	a.changed()
}

func (a *App) closeFiles(p *Pane) {
	if p.files != nil {
		p.files.Close()
	}
}

func filesPathInside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (a *App) filesWork(fn func()) {
	if a.win == nil {
		fn()
	} else {
		go fn()
	}
}

func (a *App) filesResult(fn func()) {
	if a.win == nil {
		fn()
	} else {
		a.win.Update(fn)
	}
}

func (a *App) loadFilesDir(p *Pane, path string) {
	f := p.files
	if f == nil || !filesPathInside(f.Root, path) {
		return
	}
	d := f.Dirs[path]
	if d == nil {
		d = &filespane.Directory{}
		f.Dirs[path] = d
	}
	if d.Loaded || d.Loading {
		return
	}
	d.Loading = true
	a.filesWork(func() {
		entries, err := filespane.ReadDir(f.Ctx, f.Root, path, f.ShowHidden, f.ShowIgnored)
		a.filesResult(func() {
			if p.closed || p.files != f || f.Ctx.Err() != nil {
				return
			}
			d.Entries, d.Loaded, d.Loading = entries, true, false
			if err != nil {
				d.Err = err.Error()
			}
		})
	})
}

func (a *App) searchFiles(p *Pane) {
	f := p.files
	if f == nil {
		return
	}
	if f.SearchCancel != nil {
		f.SearchCancel()
	}
	f.SearchSeq++
	f.Search = filespane.Search{}
	query := strings.TrimSpace(f.Query)
	if query == "" {
		return
	}
	ctx, cancel := context.WithCancel(f.Ctx)
	f.SearchCancel = cancel
	seq := f.SearchSeq
	f.Search.Loading = true
	a.filesWork(func() {
		if a.win != nil {
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		result := filespane.Find(ctx, f.Root, query, f.ShowHidden, f.ShowIgnored)
		a.filesResult(func() {
			if !p.closed && p.files == f && f.SearchSeq == seq && ctx.Err() == nil {
				f.Search = result
				for _, entries := range result.Tree {
					for _, entry := range entries {
						if entry.Dir {
							open := true
							f.Open[entry.Path] = &open
						}
					}
				}
			}
		})
	})
}

func (a *App) selectFile(p *Pane, path string, dir bool) {
	f := p.files
	if f == nil || path != "" && !filesPathInside(f.Root, path) {
		return
	}
	f.Selected = path
	if f.Narrow {
		f.PreviewOnly = path != "" && !dir
	}
	f.PreviewSeq++
	f.ClosePreview()
	f.Preview = filespane.Preview{}
	if dir || path == "" {
		a.changed()
		return
	}
	seq := f.PreviewSeq
	f.Preview = filespane.Preview{Path: path, Loading: true}
	a.filesWork(func() {
		preview := filespane.ReadPreview(path)
		a.filesResult(func() {
			if p.closed || p.files != f || f.PreviewSeq != seq || f.Ctx.Err() != nil {
				return
			}
			if preview.Pdf {
				if a.win != nil {
					web, err := a.win.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
					if err == nil {
						preview.Web = web
						preview.Loading = true
						preview.WebOff = append(preview.WebOff, web.Page().OnDidFinishLoad(func() {
							a.filesResult(func() {
								if p.files == f && f.PreviewSeq == seq {
									f.Preview.Loading = false
								}
							})
						}), web.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
							a.filesResult(func() {
								if p.files == f && f.PreviewSeq == seq {
									f.Preview.Loading = false
									f.Preview.Note = "Can't preview this PDF: " + loadErr.Description
								}
							})
						}))
						err = web.Page().LoadFile(path)
					}
					if err != nil {
						preview.Loading = false
						preview.Note = "Can't preview this PDF: " + err.Error()
					}
				} else {
					preview.Note = "Open this PDF externally to view it."
				}
			} else if preview.Note == "" && preview.Image == nil {
				buf := editor.NewBuffer(preview.Text)
				buf.SetLanguage(editor.LanguageFor(path))
				preview.Code = &editor.State{Buffer: buf, ReadOnly: true, SoftWrap: f.Wrap, NoFolding: true,
					NoActiveLine: true, NoScrollPastEnd: true, Label: "Preview " + filepath.Base(path)}
			}
			f.Preview = preview
			a.changed()
		})
	})
}

func (a *App) refreshFiles(p *Pane) {
	f := p.files
	if f == nil {
		return
	}
	saved := p.filesSnapshot()
	f.Close()
	p.files = filespane.NewState(f.Root)
	next := p.files
	next.Query, next.ShowHidden, next.ShowIgnored, next.Wrap, next.TreeW = saved.Query, saved.ShowHidden, saved.ShowIgnored, saved.Wrap, saved.TreeWidth
	next.Anchor = f.Anchor
	for _, path := range f.Picked {
		if filespane.WithinRoot(next.Root, path) {
			if _, err := os.Lstat(path); err == nil {
				next.Picked = append(next.Picked, path)
			}
		}
	}
	for path, opened := range f.Open {
		value := *opened
		next.Open[path] = &value
	}
	if next.HasQuery() {
		a.searchFiles(p)
	}
	if saved.Selected != "" && filesPathInside(next.Root, saved.Selected) {
		if info, err := os.Stat(saved.Selected); err == nil {
			a.selectFile(p, saved.Selected, info.IsDir())
		}
	}
	a.changed()
}

func (a *App) chooseFilesRoot(p *Pane) {
	if a.win == nil || p.files == nil {
		return
	}
	win, old := a.win, p.files
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Choose a folder", DefaultPath: old.Root, Directory: true})
		win.Update(func() {
			if p.closed || p.files != old || a.win != win {
				return
			}
			if err != nil {
				a.err = err.Error()
			} else if len(paths) > 0 {
				if info, err := os.Stat(paths[0]); err == nil && info.IsDir() {
					settings := p.filesSnapshot()
					old.Close()
					p.files = filespane.NewState(filepath.Clean(paths[0]))
					p.files.ShowHidden, p.files.ShowIgnored, p.files.Wrap, p.files.TreeW = settings.ShowHidden, settings.ShowIgnored, settings.Wrap, settings.TreeWidth
					p.startDir, p.info.Dir = p.files.Root, p.files.Root
					a.changed()
				}
			}
		})
	}()
}

var (
	filesBackIcon     = databaseSVG(`<path d="m15 18-6-6 6-6"/>`)
	filesWrapIcon     = databaseSVG(`<path d="M4 6h12a4 4 0 0 1 0 8H7m3-3-3 3 3 3M4 19h6"/>`)
	filesExternalIcon = databaseSVG(`<path d="M14 3h7v7m0-7-9 9"/><path d="M20 13v7a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h7"/>`)
)

func (a *App) filesButton(c *ui.Context, key string, graphic *ui.SVG, tip string, on bool, fn func()) {
	b := ui.Box(c.Key(key)).Size(28, 28).Center().Radius(6).Focusable().Label(tip).Tooltip(tip)
	if on || b.Hovered() {
		b.Background(c.Theme().SurfaceHover)
	}
	b.Children(func() { ui.Icon(c, graphic).Size(15, 15).TextColor(c.Theme().Text) })
	if b.Clicked() && fn != nil {
		fn()
	}
}

func (a *App) filesMenu(m *ui.Menu, p *Pane, path string, dir, root bool) {
	if root {
		if m.Item("Choose Folder…").Chosen() {
			a.chooseFilesRoot(p)
		}
		if m.Item("Refresh").Chosen() {
			a.refreshFiles(p)
		}
		m.Separator()
	}
	filespane.Menu(m, filespane.MenuOptions{
		State: p.files, Path: path, Dir: dir, Root: root, Bulk: true,
		OpenPath:  func(path string) { _ = mygo.Shell.OpenExternal(path) },
		ShowFile:  mygo.Shell.ShowItemInFolder,
		CopyText:  a.services.WriteClipboard,
		BeginEdit: func(path, kind string) { a.beginFilesEdit(p, path, kind) },
		Duplicate: func(path string) { a.duplicateFilesEntry(p, path) },
		Copy:      func(paths []string) { a.beginFilesPicker(p, paths, true) },
		Move:      func(paths []string) { a.beginFilesPicker(p, paths, false) },
		Trash:     func(paths []string, _ bool) { a.beginTrashFiles(p, paths) },
	})
}

func (a *App) filesView(c *ui.Context, p *Pane, opacity float32) {
	f := p.files
	if f == nil {
		return
	}
	theme := c.Theme()
	wantFocus := a.focusReq == p && a.tab() == p.Tab
	if wantFocus && f.PreviewOnly {
		f.PreviewOnly = false
	}
	if wantFocus {
		f.FocusTreePending = true
	}
	focusSearch := f.FocusSearch
	if focusSearch {
		f.FocusTreePending = false
	}
	pane := filespane.View(c, "files-"+filepath.Clean(f.Root), &f.Narrow, &f.PreviewOnly, &f.TreeW, func() {
		filespane.TreeView(c, theme, filespane.TreeViewOptions{
			State: f, RootLabel: shortDir(f.Root), RefreshShortcut: "⌘R",
			FocusTree: f.FocusTreePending, OnTreeFocus: func() { f.FocusTreePending = false; a.focusReq = nil },
			FolderIcon: icon("folder-open"), ReloadIcon: icon("rotate-ccw"), FilterIcon: icon("search"),
			CanBrowse: a.win != nil, Bulk: true,
			Menu: func(m *ui.Menu, path string, dir, root bool) { a.filesMenu(m, p, path, dir, root) },
			DropTarget: func(item ui.Element, path string, opacity float32) {
				a.filesDropTarget(item, p, path, opacity)
			},
			SmallButton: func(key string, graphic *ui.SVG, tip string, fn func()) {
				a.filesButton(c, key, graphic, tip, false, fn)
			},
			IconButton: func(key string, graphic *ui.SVG, tip string, on bool, fn func()) {
				a.filesButton(c, key, graphic, tip, on, fn)
			},
			BrowseRoot: func() { a.chooseFilesRoot(p) }, Refresh: func() { a.refreshFiles(p) }, Search: func() { a.searchFiles(p) },
			LoadDir:    func(path string) { a.loadFilesDir(p, path) },
			SelectNone: func() { p.files.Picked = nil; a.selectFile(p, "", false) },
			Trash:      func(paths []string) { a.beginTrashFiles(p, paths) },
			ClickFile:  func(path string, dir bool, mods ui.Modifiers) { a.clickFilesEntry(p, path, dir, mods) },
			RightClick: func(path string, dir bool) { a.rightClickFilesEntry(p, path, dir) },
			DragItem:   func(item ui.Element, entry filespane.Entry) { a.dragFilesEntry(c, item, p, entry) },
		})
	}, func() {
		filespane.PreviewView(c, theme, filespane.PreviewViewOptions{
			State: f, Opacity: opacity, BackIcon: filesBackIcon, WrapIcon: filesWrapIcon,
			ExternalIcon: filesExternalIcon, FolderIcon: icon("folder-open"),
			IconButton: func(key string, graphic *ui.SVG, tip string, on bool, fn func()) {
				a.filesButton(c, key, graphic, tip, on, fn)
			},
			OpenPath: func(path string) { _ = mygo.Shell.OpenExternal(path) },
			ShowFile: func(path string) { mygo.Shell.ShowItemInFolder(path) },
		})
	})
	if wantFocus && a.focusReq == p {
		if !focusSearch {
			pane.Focus()
		}
		a.focusReq = nil
	} else if f.FocusTreePending && pane.FocusWithin() && !pane.Focused() {
		f.FocusTreePending = false
	}
}

func (a *App) filesShortcuts(c *ui.Context) {
	t := a.tab()
	if t == nil || t.Focus == nil || t.Focus.files == nil || a.paletteOpen {
		return
	}
	p := t.Focus
	if c.Shortcut(ui.Cmd, ui.KeyR) {
		a.refreshFiles(p)
	}
	if c.Shortcut(ui.Cmd, ui.KeyF) {
		p.files.FocusSearch = true
	}
}

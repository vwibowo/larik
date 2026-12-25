package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	filespane "larik/internal/desktop/plugins/files"
)

type savedFiles = filespane.Saved

func (p *Pane) filesState() *filespane.State {
	if p == nil {
		return nil
	}
	f, _ := p.instance.(*filespane.State)
	return f
}

func (p *Pane) filesSnapshot() *savedFiles {
	if p.filesState() == nil {
		return nil
	}
	return p.filesState().Snapshot()
}

func (a *App) startFiles(p *Pane) { a.startFilesSaved(p, nil) }

func (a *App) startFilesSaved(p *Pane, saved *savedFiles) {
	if p == nil || p.closed || !p.empty {
		return
	}
	f := filespane.NewRestoredState(p.startDir, saved, filespane.Defaults{
		ShowHidden: prefs.FilesShowHidden, ShowIgnored: prefs.FilesShowIgnored, Wrap: prefs.FilesWrap,
	})
	p.empty, p.instance, p.startDir, p.info.Dir = false, f, f.Root, f.Root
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
	a.watchFilesTree(p)
	a.changed()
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
		a.win.Update(a.bumped(fn))
	}
}

func (a *App) loadFilesDir(p *Pane, path string) {
	f := p.filesState()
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
			if p.closed || p.filesState() != f || f.Ctx.Err() != nil {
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
	f := p.filesState()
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
			if !p.closed && p.filesState() == f && f.SearchSeq == seq && ctx.Err() == nil {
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

// selectFile previews path, first asking what to do with unsaved edits
// to another file. Selecting the file being edited again keeps its edits.
func (a *App) selectFile(p *Pane, path string, dir bool) {
	f := p.filesState()
	if f == nil || path != "" && !filesPathInside(f.Root, path) {
		return
	}
	if f.Preview.Editing && path != "" && path == f.Preview.Path {
		f.Selected = path
		if f.Narrow {
			f.PreviewOnly = true
		}
		a.changed()
		return
	}
	if f.Dirty() {
		a.guardFilesEdits(p, func() { a.loadFile(p, path, dir, false) }, func() {
			if cur := p.filesState(); cur != nil {
				cur.Picked, cur.Anchor = nil, cur.Selected
			}
		})
		return
	}
	a.loadFile(p, path, dir, false)
}

// loadFile reads path into the preview, in edit mode when edit is set and
// the file is text.
func (a *App) loadFile(p *Pane, path string, dir, edit bool) {
	f := p.filesState()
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
			if p.closed || p.filesState() != f || f.PreviewSeq != seq || f.Ctx.Err() != nil {
				return
			}
			if preview.Pdf {
				if a.win != nil && !mygo.WebViewAvailable() {
					preview.Loading = false
					preview.Note = webViewUnavailableText("PDF preview")
				} else if a.win != nil {
					web, err := a.win.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
					if err == nil {
						preview.Web = web
						preview.Loading = true
						preview.WebOff = append(preview.WebOff, web.Page().OnDidFinishLoad(func() {
							a.filesResult(func() {
								if p.filesState() == f && f.PreviewSeq == seq {
									f.Preview.Loading = false
								}
							})
						}), web.Page().OnDidFailLoad(func(loadErr *mygo.LoadError) {
							a.filesResult(func() {
								if p.filesState() == f && f.PreviewSeq == seq {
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
			if edit {
				f.SetEditing(true)
			}
			a.watchFilesPreview(p)
			a.changed()
		})
	})
}

func (a *App) refreshFiles(p *Pane) {
	f := p.filesState()
	if f == nil {
		return
	}
	saved := p.filesSnapshot()
	// Unsaved edits survive a refresh; a file open for editing without
	// changes reloads, still in edit mode.
	var keep *filespane.Preview
	editing := f.Preview.Editing && f.Preview.Path == saved.Selected
	if editing && f.Dirty() {
		carried := f.Preview
		carried.MD = nil
		keep = &carried
		f.Preview = filespane.Preview{}
	}
	f.Close()
	p.instance = filespane.NewState(f.Root)
	next := p.filesState()
	next.Query, next.ShowHidden, next.ShowIgnored, next.Wrap, next.TreeW = saved.Query, saved.ShowHidden, saved.ShowIgnored, saved.Wrap, saved.TreeWidth
	next.MarkdownSource = saved.MarkdownSource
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
	if keep != nil {
		next.Selected, next.Preview = saved.Selected, *keep
	} else if saved.Selected != "" && filesPathInside(next.Root, saved.Selected) {
		if info, err := os.Stat(saved.Selected); err == nil {
			a.loadFile(p, saved.Selected, info.IsDir(), editing && !info.IsDir())
		}
	}
	a.watchFilesTree(p)
	a.changed()
}

func (a *App) chooseFilesRoot(p *Pane) {
	if a.win == nil || p.filesState() == nil {
		return
	}
	a.guardFilesEdits(p, func() { a.openFilesRootDialog(p) }, nil)
}

func (a *App) openFilesRootDialog(p *Pane) {
	if a.win == nil || p.closed || p.filesState() == nil {
		return
	}
	win, old := a.win, p.filesState()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: win, Title: "Choose a folder", DefaultPath: old.Root, Directory: true})
		win.Update(a.bumped(func() {
			if p.closed || p.filesState() != old || a.win != win {
				return
			}
			if err != nil {
				a.err = err.Error()
			} else if len(paths) > 0 {
				if info, err := os.Stat(paths[0]); err == nil && info.IsDir() {
					settings := p.filesSnapshot()
					old.Close()
					p.instance = filespane.NewState(filepath.Clean(paths[0]))
					p.filesState().ShowHidden, p.filesState().ShowIgnored, p.filesState().Wrap, p.filesState().TreeW = settings.ShowHidden, settings.ShowIgnored, settings.Wrap, settings.TreeWidth
					p.filesState().MarkdownSource = settings.MarkdownSource
					p.startDir, p.info.Dir = p.filesState().Root, p.filesState().Root
					a.watchFilesTree(p)
					a.changed()
				}
			}
		}))
	}()
}

var (
	filesBackIcon     = databaseSVG(`<path d="m15 18-6-6 6-6"/>`)
	filesWrapIcon     = databaseSVG(`<path d="M4 6h12a4 4 0 0 1 0 8H7m3-3-3 3 3 3M4 19h6"/>`)
	filesExternalIcon = databaseSVG(`<path d="M14 3h7v7m0-7-9 9"/><path d="M20 13v7a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V5a1 1 0 0 1 1-1h7"/>`)
	filesEditIcon     = databaseSVG(`<path d="M21.174 6.812a1 1 0 0 0-3.986-3.987L3.842 16.174a2 2 0 0 0-.5.83l-1.321 4.352a.5.5 0 0 0 .623.622l4.353-1.32a2 2 0 0 0 .83-.497z"/><path d="m15 5 4 4"/>`)
	filesSaveIcon     = databaseSVG(`<path d="M15.2 3a2 2 0 0 1 1.4.6l3.8 3.8a2 2 0 0 1 .6 1.4V19a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2z"/><path d="M17 21v-7a1 1 0 0 0-1-1H8a1 1 0 0 0-1 1v7"/><path d="M7 3v4a1 1 0 0 0 1 1h7"/>`)
	filesChangesIcon  = databaseSVG(`<path d="M15 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V7Z"/><path d="M9 10h6"/><path d="M12 13V7"/><path d="M9 17h6"/>`)
	filesDiscardIcon  = databaseSVG(`<path d="M9 14 4 9l5-5"/><path d="M4 9h10.5a5.5 5.5 0 0 1 0 11H11"/>`)
	filesSourceIcon   = databaseSVG(`<path d="m16 18 6-6-6-6"/><path d="m8 6-6 6 6 6"/>`)
	filesMoreIcon     = databaseSVG(`<circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/><circle cx="5" cy="12" r="1"/>`)
	filesRenderIcon   = databaseSVG(`<path d="M12 7v14"/><path d="M3 18a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1h5a4 4 0 0 1 4 4 4 4 0 0 1 4-4h5a1 1 0 0 1 1 1v13a1 1 0 0 1-1 1h-6a3 3 0 0 0-3 3 3 3 0 0 0-3-3z"/>`)
)

func (a *App) filesButton(key string, graphic *ui.SVG, tip string, on bool, fn func()) {
	b := ui.Box().Key(key).Style(s.Width(28), s.Height(28), s.Align(s.Center), s.Justify(s.Center), s.Radius(6),
		s.When(on, s.Background(s.Palette.SurfaceHover)), s.Hover(s.Background(s.Palette.SurfaceHover))).
		Role(ui.RoleButton).Focusable().Label(tip).Tooltip(tip)
	b.Children(func() { ui.Icon(graphic).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Text)) })
	b.OnClick(func() {
		if fn != nil {
			fn()
			a.bump()
		}
	})
}

func (a *App) filesMenu(m *ui.Menu, p *Pane, path string, dir, root bool) {
	if root {
		m.Item("Choose Folder…").OnClick(func() {
			a.chooseFilesRoot(p)
		})
		m.Item("Refresh").OnClick(func() {
			a.refreshFiles(p)
		})
		m.Separator()
	}
	filespane.Menu(m, filespane.MenuOptions{
		State: p.filesState(), Path: path, Dir: dir, Root: root, Bulk: true,
		OpenPath:  func(path string) { _ = mygo.Shell.OpenExternal(path) },
		ShowFile:  mygo.Shell.ShowItemInFolder,
		CopyText:  a.writeClipboard,
		BeginEdit: func(path, kind string) { a.beginFilesEdit(p, path, kind) },
		Duplicate: func(path string) { a.duplicateFilesEntry(p, path) },
		Copy:      func(paths []string) { a.beginFilesPicker(p, paths, true) },
		Move:      func(paths []string) { a.beginFilesPicker(p, paths, false) },
		Trash:     func(paths []string, _ bool) { a.beginTrashFiles(p, paths) },
	})
}

func (a *App) filesView(p *Pane, opacity float32) {
	f := p.filesState()
	if f == nil {
		return
	}
	rev := a.revision()
	filespane.PaneView(filespane.PaneViewOptions{
		State: f, Rev: rev, Focus: func() bool { return a.focusReq == p && a.tab() == p.Tab }, OnFocusHandled: func() { a.focusReq = nil },
		Tree: filespane.TreeViewOptions{
			MoreIcon: filesMoreIcon, OnTreeFocus: func() { a.focusReq = nil },
			CanBrowse: a.win != nil, Bulk: true,
			Menu: func(m *ui.Menu, path string, dir, root bool) { a.filesMenu(m, p, path, dir, root) },
			DropTarget: func(item ui.Element, path string, opacity float32) {
				a.filesDropTarget(item, p, path, opacity, colorsOf().accent)
			},
			BrowseRoot: func() { a.chooseFilesRoot(p) }, Refresh: func() { a.refreshFiles(p) }, Search: func() { a.searchFiles(p) },
			LoadDir:    func(path string) { a.loadFilesDir(p, path) },
			SelectNone: func() { p.filesState().Picked = nil; a.selectFile(p, "", false) },
			Trash:      func(paths []string) { a.beginTrashFiles(p, paths) },
			ClickFile:  func(path string, dir bool, mods ui.Modifiers) { a.clickFilesEntry(p, path, dir, mods) },
			RightClick: func(path string, dir bool) { a.rightClickFilesEntry(p, path, dir) },
			DragItem:   func(item ui.Element, entry filespane.Entry) { a.dragFilesEntry(item, p, entry) },
		},
		Preview: filespane.PreviewViewOptions{
			Opacity: opacity, BackIcon: filesBackIcon, WrapIcon: filesWrapIcon,
			ExternalIcon: filesExternalIcon, FolderIcon: icon("folder-open"),
			EditIcon: filesEditIcon, SaveIcon: filesSaveIcon, DiscardIcon: filesDiscardIcon, ChangesIcon: filesChangesIcon, SourceIcon: filesSourceIcon, RenderIcon: filesRenderIcon,
			ToggleEdit: func() { a.toggleFilesEdit(p) },
			Save:       func() { a.saveFilesEdits(p, false, nil, nil) },
			Discard:    func() { a.discardFilesEdits(p) },
			OpenLink:   func(dest string) { a.openFilesLink(p, dest) },
			IconButton: func(key string, graphic *ui.SVG, tip string, on bool, fn func()) {
				a.filesButton(key, graphic, tip, on, fn)
			},
			OpenPath: func(path string) { _ = mygo.Shell.OpenExternal(path) },
			ShowFile: func(path string) { mygo.Shell.ShowItemInFolder(path) },
		},
	})
}

func (a *App) filesShortcuts() {
	filespane.Shortcuts(a.revision(), func() (*filespane.State, filespane.ShortcutActions) {
		t := a.tab()
		if t == nil || t.Focus == nil || t.Focus.filesState() == nil || a.paletteOpen || a.cheatOpen {
			return nil, filespane.ShortcutActions{}
		}
		p := t.Focus
		return p.filesState(), filespane.ShortcutActions{
			Refresh:    func() { a.refreshFiles(p) },
			ToggleEdit: func() { a.toggleFilesEdit(p) },
			Save:       func() { a.saveFilesEdits(p, false, nil, nil) },
		}
	})
}

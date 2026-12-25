package files

import (
	"fmt"
	"larik/internal/desktop/locales"
	"path/filepath"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"larik/internal/desktop/pane"
)

type PreviewViewOptions struct {
	Rev          *pane.Rev
	State        *State
	Opacity      float32
	BackIcon     *ui.SVG
	WrapIcon     *ui.SVG
	ExternalIcon *ui.SVG
	FolderIcon   *ui.SVG
	EditIcon     *ui.SVG
	SaveIcon     *ui.SVG
	DiscardIcon  *ui.SVG
	ChangesIcon  *ui.SVG
	SourceIcon   *ui.SVG
	RenderIcon   *ui.SVG
	IconButton   func(string, *ui.SVG, string, bool, func())
	OpenPath     func(string)
	ShowFile     func(string)
	// ToggleEdit enters edit mode, or leaves it after asking about
	// unsaved changes; Save writes the edits.
	ToggleEdit, Save, Discard func()
	// OpenLink follows a link in a Markdown preview.
	OpenLink func(string)
}

// previewTools is what decides the preview's toolbar buttons.
type previewTools struct {
	narrow, path, dirty, canEdit, editing, markdownToggle, mdSource, wrapToggle, wrap, changes bool
}

// previewBody is what decides the preview's body: it is made anew as
// this changes.
type previewBody struct {
	mode string
	path string
	code any
	web  any
}

func (f *State) previewBody() previewBody {
	p := &f.Preview
	b := previewBody{path: p.Path}
	switch {
	case f.Selected == "":
		b.mode = "none"
	case p.Path == "":
		b.mode = "folder"
	case p.Note != "":
		b.mode = "note"
	case p.Image != nil:
		b.mode, b.code = "image", p.Image
	case p.Web != nil:
		b.mode, b.web = "web", p.Web
	case p.Loading:
		b.mode = "loading"
	case p.Code != nil && f.ShowsChanges():
		b.mode, b.code = "changes", p.Code
	case p.Code != nil && f.ShowsRendered():
		b.mode, b.code = "markdown", p.Code
	case p.Code != nil:
		b.mode, b.code = "code", p.Code
	default:
		b.mode = "unsupported"
	}
	return b
}

// previewMeta is the line under the preview's name.
func (f *State) previewMeta() string {
	if f.Selected == "" {
		return ""
	}
	parent, _ := filepath.Rel(f.Root, filepath.Dir(f.Selected))
	if parent == "." {
		parent = locales.FilesProjectRoot()
	}
	meta := parent
	if f.Preview.Path != "" && !f.Preview.Loading {
		meta += " · " + SizeLabel(f.Preview.Size)
	}
	switch f.Preview.Disk {
	case DiskChanged:
		meta += " · " + locales.FilesChangedOnDisk()
	case DiskDeleted:
		meta += " · " + locales.FilesDeletedOnDisk()
	}
	switch {
	case f.Preview.Saving:
		meta += " · " + locales.FilesSaving()
	case f.Preview.Editing:
		meta += " · " + locales.FilesEditing()
	}
	return meta
}

func PreviewView(theme *ui.Theme, v PreviewViewOptions) {
	f := v.State
	rev := v.Rev
	muted := s.TextColor(theme.TextMuted)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		ui.Row().Style(s.Height(48), s.Gap(7), s.Padding(0, 9, 0, 12), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Show(pane.Bool(rev, func() bool { return f.Narrow }), func() {
				v.IconButton("back-to-files", v.BackIcon, "Back to Files", false, func() { f.PreviewOnly = false; rev.Bump() })
			})
			name := pane.Live(rev, func() string {
				if f.Selected != "" {
					return filepath.Base(f.Selected)
				}
				return "Preview"
			})
			selected := pane.Live(rev, func() string { return f.Selected })
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(selected)
					ui.Show(pane.Bool(rev, f.Dirty), func() {
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(theme.Text.Alpha(0.7))).Label(locales.FilesUnsaved).Tooltip(locales.FilesUnsaved)
					})
				})
				ui.Show(pane.Bool(rev, func() bool { return f.Selected != "" }), func() {
					meta := pane.Live(rev, f.previewMeta)
					ui.Text(meta).Style(s.FontSize(10), muted, s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(meta)
				})
			})
			ui.DynamicOn(pane.Live(rev, func() previewTools {
				return previewTools{
					path: f.Preview.Path != "", dirty: f.Dirty(), canEdit: f.CanEdit(), editing: f.Preview.Editing,
					markdownToggle: f.Preview.Markdown && f.Preview.Code != nil && !f.Preview.Editing, mdSource: f.MarkdownSource,
					wrapToggle: f.Preview.Code != nil && !f.ShowsRendered(), wrap: f.Wrap, changes: f.Preview.ShowChanges,
				}
			}), func(t previewTools) {
				if !t.path {
					return
				}
				if t.dirty && v.ChangesIcon != nil {
					tip := locales.FilesShowChanges()
					if t.changes {
						tip = locales.FilesHideChanges()
					}
					v.IconButton("file-changes", v.ChangesIcon, tip, t.changes, func() { f.Preview.ShowChanges = !f.Preview.ShowChanges; rev.Bump() })
				}
				if t.dirty && v.Discard != nil {
					v.IconButton("discard-file", v.DiscardIcon, locales.FilesDiscard(), false, v.Discard)
				}
				if t.dirty && v.Save != nil {
					v.IconButton("save-file", v.SaveIcon, "Save ("+ShortcutLabel("S")+")", false, v.Save)
				}
				if t.canEdit && v.ToggleEdit != nil {
					tip := "Edit (" + ShortcutLabel("E") + ")"
					if t.editing {
						tip = "Done editing (" + ShortcutLabel("E") + ")"
					}
					v.IconButton("edit-file", v.EditIcon, tip, t.editing, v.ToggleEdit)
				}
				if t.markdownToggle {
					graphic, tip := v.SourceIcon, "Show source"
					if t.mdSource {
						graphic, tip = v.RenderIcon, "Show rendered"
					}
					v.IconButton("markdown-source", graphic, tip, false, func() { f.MarkdownSource = !f.MarkdownSource; rev.Bump() })
				}
				if t.wrapToggle {
					v.IconButton("wrap-lines", v.WrapIcon, "Wrap lines", t.wrap, func() {
						f.Wrap = !f.Wrap
						if f.Preview.Code != nil {
							f.Preview.Code.SoftWrap = f.Wrap
							f.Preview.Code.Refresh()
						}
						rev.Bump()
					})
				}
				v.IconButton("open-external", v.ExternalIcon, "Open externally", false, func() {
					if v.OpenPath != nil {
						v.OpenPath(f.Selected)
					}
				})
				v.IconButton("reveal-file", v.FolderIcon, RevealLabel(), false, func() {
					if v.ShowFile != nil {
						v.ShowFile(f.Selected)
					}
				})
			})
		})
		ui.DynamicOn(pane.Live(rev, f.previewBody), func(b previewBody) {
			p := &f.Preview
			switch b.mode {
			case "none":
				ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(7)).Children(func() {
					ui.Icon(v.FolderIcon).Style(s.FontSize(28), muted)
					ui.Text("Select a file to preview").Style(s.FontSize(13), muted)
				})
			case "folder":
				ui.Text("Choose a file in this folder to preview it.").Style(s.FontSize(12), muted, s.Margin(s.AutoMargin))
			case "note":
				ui.Text(pane.Live(rev, func() string { return p.Note })).Style(s.FontSize(12), muted, s.Padding(14))
			case "image":
				ui.Image(p.Image).Fit(ui.Contain).Style(s.Grow(1), s.MinHeight(0), s.Padding(12))
			case "web":
				ui.WebView(p.Web).Key("pdf-preview").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
					ui.Show(pane.Bool(rev, func() bool { return p.Loading }), func() {
						ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(6, 10), s.Radius(6), s.Background(theme.Background), s.Position(s.Absolute), s.Top(12), s.Left(12)).Children(func() {
							pane.Spinner(12)
							ui.Text(locales.FilesPreviewLoading).Style(s.FontSize(12))
						})
					})
				})
			case "loading":
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Margin(s.AutoMargin)).Children(func() {
					pane.Spinner(14)
					ui.Text(locales.FilesPreviewLoading).Style(s.FontSize(12), muted)
				})
			case "markdown":
				p.editorFocused = false
				markdownPreview(theme, f, v)
			case "changes":
				p.editorFocused = false
				changesView(theme, f, v.Opacity)
			case "code":
				codeTheme := editor.DefaultTheme(theme)
				if v.Opacity < 1 {
					codeTheme.Background = theme.Background.Alpha(0)
				}
				p.Code.Theme = codeTheme
				p.Code.Refresh()
				pane.SolidEditorPopups(p.Code, theme)
				view := editor.View(p.Code).Key("code-preview").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
				view.OnFocus(func(in bool) { p.editorFocused = in })
				ui.Watch(pane.Live(rev, func() bool { return p.focusEditor }), func(want, _ bool) {
					if want {
						view.Focus()
						p.focusEditor = false
					}
				})
			default:
				ui.Text("This file cannot be previewed.").Style(s.FontSize(12), muted, s.Margin(s.AutoMargin))
			}
		})
	})
}

// markdownPreview renders the previewed Markdown, the buffer's text so
// edits show once saved or not, in a readable column.
func markdownPreview(theme *ui.Theme, f *State, v PreviewViewOptions) {
	p := &f.Preview
	var md *markdown.ViewElement
	if p.MD == nil {
		root, file := f.Root, p.Path
		p.MD = &markdown.Options{LoadImage: RootImages(root, file)}
	}
	root, file := f.Root, p.Path
	p.MD.OnLink = func(dest string) bool {
		if kind, anchor := ResolveLink(root, file, dest); kind == LinkAnchor {
			if md != nil {
				md.ScrollToAnchor(anchor)
			}
			return true
		}
		if v.OpenLink != nil {
			v.OpenLink(dest)
		}
		return true
	}
	if version := p.Code.Buffer.Version(); p.mdText == "" || version != p.mdVersion {
		p.mdText, p.mdVersion = p.Code.Buffer.String(), version
	}
	ui.ScrollView().Key("markdown-preview").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Label("Markdown preview " + filepath.Base(p.Path)).Children(func() {
		ui.Column().Style(s.Padding(18, 24, 28, 24), s.Width(s.Percent(100)), s.MaxWidth(780), s.AlignSelf(s.Center)).Children(func() {
			if p.mdText == "" {
				ui.Text("This Markdown file is empty.").Style(s.FontSize(12), s.TextColor(theme.TextMuted))
				return
			}
			md = markdown.View(p.mdText, p.MD)
			md.Key("markdown-" + p.Path)
		})
	})
}

// ShortcutLabel names the Command or Control shortcut of key.
func ShortcutLabel(key string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + key
	}
	return "Ctrl+" + key
}

func SizeLabel(size int64) string {
	if size < 1024 {
		return fmt.Sprintf("%d B", size)
	}
	if size < 1<<20 {
		return fmt.Sprintf("%.1f KB", float64(size)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
}

func RevealLabel() string {
	if runtime.GOOS == "darwin" {
		return "Show in Finder"
	}
	return "Show in file manager"
}

// changesView shows the edits against the text last read or saved, the
// edits' side the buffer itself, so typing there edits the file.
func changesView(theme *ui.Theme, f *State, opacity float32) {
	p := &f.Preview
	if p.Diff == nil || p.Diff.New != p.Code.Buffer {
		old := editor.NewBuffer(p.Text)
		old.SetLanguage(p.Code.Buffer.Language())
		p.Diff = &editor.DiffState{Old: old, New: p.Code.Buffer, Editable: true, HunkActions: true, Layout: editor.DiffUnified}
	} else if p.Diff.Old.String() != p.Text {
		// Saved since: the text on disk is what the edits are against.
		p.Diff.Old.Set(p.Text)
	}
	codeTheme := editor.DefaultTheme(theme)
	if opacity < 1 {
		codeTheme.Background = theme.Background.Alpha(0)
	}
	p.Diff.Theme, p.Diff.Wrap = codeTheme, f.Wrap
	p.Diff.Refresh()
	editor.DiffView(p.Diff).Key("file-changes-view").Label(locales.FilesChanges).Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0))
}

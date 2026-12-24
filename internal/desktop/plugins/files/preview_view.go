package files

import (
	"fmt"
	"path/filepath"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"larik/internal/desktop/pane"
)

type PreviewViewOptions struct {
	State        *State
	Opacity      float32
	BackIcon     *ui.SVG
	WrapIcon     *ui.SVG
	ExternalIcon *ui.SVG
	FolderIcon   *ui.SVG
	EditIcon     *ui.SVG
	SaveIcon     *ui.SVG
	DiscardIcon  *ui.SVG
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

func PreviewView(theme *ui.Theme, v PreviewViewOptions) {
	c := ui.Current()
	f := v.State
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
		// TODO(mygo 1.0): .BorderColor(theme.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Row().Style(s.Height(48), s.Gap(7), s.Padding(0, 9, 0, 12), s.Align(s.Center), s.BorderColor(theme.Border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			if f.Narrow {
				v.IconButton("back-to-files", v.BackIcon, "Back to Files", false, func() { f.PreviewOnly = false })
			}
			name := "Preview"
			if f.Selected != "" {
				name = filepath.Base(f.Selected)
			}
			ui.Column().Style(s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Row().Style(s.Gap(6), s.Align(s.Center), s.MinWidth(0)).Children(func() {
					ui.Text(name).Style(s.FontSize(13), s.FontWeight(s.Bold), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(f.Selected)
					if f.Dirty() {
						// TODO(mygo 1.0): .Background(theme.Text.Alpha(0.7)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(theme.Text.Alpha(0.7))).Label("Unsaved changes").Tooltip("Unsaved changes")
					}
				})
				if f.Selected != "" {
					parent, _ := filepath.Rel(f.Root, filepath.Dir(f.Selected))
					if parent == "." {
						parent = "Project root"
					}
					meta := parent
					if f.Preview.Path != "" && !f.Preview.Loading {
						meta += " · " + SizeLabel(f.Preview.Size)
					}
					switch f.Preview.Disk {
					case DiskChanged:
						meta += " · Changed on disk"
					case DiskDeleted:
						meta += " · Deleted on disk"
					}
					switch {
					case f.Preview.Saving:
						meta += " · Saving…"
					case f.Preview.Editing:
						meta += " · Editing"
					}
					// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(meta).Style(s.FontSize(10), s.TextColor(theme.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Tooltip(meta)
				}
			})
			if f.Preview.Path != "" {
				if f.Dirty() && v.Discard != nil {
					v.IconButton("discard-file", v.DiscardIcon, "Discard changes", false, v.Discard)
				}
				if f.Dirty() && v.Save != nil {
					v.IconButton("save-file", v.SaveIcon, "Save ("+ShortcutLabel("S")+")", false, v.Save)
				}
				if f.CanEdit() && v.ToggleEdit != nil {
					tip := "Edit (" + ShortcutLabel("E") + ")"
					if f.Preview.Editing {
						tip = "Done editing (" + ShortcutLabel("E") + ")"
					}
					v.IconButton("edit-file", v.EditIcon, tip, f.Preview.Editing, v.ToggleEdit)
				}
				if f.Preview.Markdown && f.Preview.Code != nil && !f.Preview.Editing {
					graphic, tip := v.SourceIcon, "Show source"
					if f.MarkdownSource {
						graphic, tip = v.RenderIcon, "Show rendered"
					}
					v.IconButton("markdown-source", graphic, tip, false, func() { f.MarkdownSource = !f.MarkdownSource })
				}
				if f.Preview.Code != nil && !f.ShowsRendered() {
					v.IconButton("wrap-lines", v.WrapIcon, "Wrap lines", f.Wrap, func() {
						f.Wrap = !f.Wrap
						f.Preview.Code.SoftWrap = f.Wrap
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
			}
		})
		if f.Selected == "" {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(7)).Children(func() {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(v.FolderIcon).Style(s.FontSize(28), s.TextColor(theme.TextMuted))
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Select a file to preview").Style(s.FontSize(13), s.TextColor(theme.TextMuted))
			})
			return
		}
		p := f.Preview
		switch {
		case p.Path == "":
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Choose a file in this folder to preview it.").Style(s.FontSize(12), s.TextColor(theme.TextMuted), s.Margin(s.AutoMargin))
		case p.Note != "":
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(p.Note).Style(s.FontSize(12), s.TextColor(theme.TextMuted), s.Padding(14))
		case p.Image != nil:
			ui.Image(p.Image).Fit(ui.Contain).Style(s.Grow(1), s.MinHeight(0), s.Padding(12))
		case p.Web != nil:
			ui.WebView(p.Web).Key("pdf-preview").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				if p.Loading {
					// TODO(mygo 1.0): .Background(theme.Background) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Loading preview…").Style(s.FontSize(12), s.Padding(6, 10), s.Radius(6), s.Background(theme.Background), s.Position(s.Absolute), s.Top(12), s.Left(12))
				}
			})
		case p.Loading:
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Loading preview…").Style(s.FontSize(12), s.TextColor(theme.TextMuted), s.Margin(s.AutoMargin))
		case p.Code != nil && f.ShowsRendered():
			f.Preview.editorFocused = false
			markdownPreview(theme, f, v)
		case p.Code != nil:
			codeTheme := editor.DefaultTheme(theme)
			if v.Opacity < 1 {
				codeTheme.Background = theme.Background.Alpha(0)
			}
			p.Code.Theme = codeTheme
			pane.SolidEditorPopups(p.Code, theme)
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			view := editor.View(c.Key("code-preview"), p.Code).Grow(1).MinWidth(0).MinHeight(0)
			f.Preview.editorFocused = view.FocusWithin()
			if p.focusEditor {
				view.Focus()
				f.Preview.focusEditor = false
			}
		default:
			// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("This file cannot be previewed.").Style(s.FontSize(12), s.TextColor(theme.TextMuted), s.Margin(s.AutoMargin))
		}
	})
}

// markdownPreview renders the previewed Markdown, the buffer's text so
// edits show once saved or not, in a readable column.
func markdownPreview(theme *ui.Theme, f *State, v PreviewViewOptions) {
	c := ui.Current()
	p := &f.Preview
	if p.MD == nil {
		root, file := f.Root, p.Path
		p.MD = &markdown.Options{LoadImage: RootImages(root, file)}
		p.MD.OnLink = func(dest string) {
			if kind, anchor := ResolveLink(root, file, dest); kind == LinkAnchor && f.Preview.MD != nil {
				f.Preview.MD.Anchor = anchor
				f.Preview.MD.AnchorVersion++
				return
			}
			if v.OpenLink != nil {
				v.OpenLink(dest)
			}
		}
	}
	if version := p.Code.Buffer.Version(); p.mdText == "" || version != p.mdVersion {
		p.mdText, p.mdVersion = p.Code.Buffer.String(), version
	}
	ui.ScrollView().Key("markdown-preview").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Label("Markdown preview " + filepath.Base(p.Path)).Children(func() {
		ui.Column().Style(s.Padding(18, 24, 28, 24), s.Width(s.Percent(100)), s.MaxWidth(780), s.AlignSelf(s.Center)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.mdText == "" {
				// TODO(mygo 1.0): .TextColor(theme.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("This Markdown file is empty.").Style(s.FontSize(12), s.TextColor(theme.TextMuted))
				return
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			markdown.View(c.Key("markdown-"+p.Path), p.mdText, p.MD)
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

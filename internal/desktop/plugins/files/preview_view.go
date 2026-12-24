package files

import (
	"fmt"
	"path/filepath"
	"runtime"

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

func PreviewView(c *ui.Context, theme *ui.Theme, v PreviewViewOptions) {
	f := v.State
	ui.Column(c).Fill().MinWidth(0).Children(func() {
		ui.Row(c).Height(48).Gap(7).Padding(0, 9, 0, 12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(theme.Border).Children(func() {
			if f.Narrow {
				v.IconButton("back-to-files", v.BackIcon, "Back to Files", false, func() { f.PreviewOnly = false })
			}
			name := "Preview"
			if f.Selected != "" {
				name = filepath.Base(f.Selected)
			}
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(1).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).MinWidth(0).Children(func() {
					ui.Text(c, name).FontSize(13).Bold().SingleLine().Shrink(1).MinWidth(0).Tooltip(f.Selected)
					if f.Dirty() {
						ui.Box(c).Size(7, 7).Radius(4).Background(theme.Text.Alpha(0.7)).Label("Unsaved changes").Tooltip("Unsaved changes")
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
					ui.Text(c, meta).FontSize(10).TextColor(theme.TextMuted).SingleLine().Shrink(1).MinWidth(0).Tooltip(meta)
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
			ui.Column(c).Grow(1).Center().Gap(7).Children(func() {
				ui.Icon(c, v.FolderIcon).FontSize(28).TextColor(theme.TextMuted)
				ui.Text(c, "Select a file to preview").FontSize(13).TextColor(theme.TextMuted)
			})
			return
		}
		p := f.Preview
		switch {
		case p.Path == "":
			ui.Text(c, "Choose a file in this folder to preview it.").FontSize(12).TextColor(theme.TextMuted).Margin(ui.Auto)
		case p.Note != "":
			ui.Text(c, p.Note).FontSize(12).TextColor(theme.TextMuted).Padding(14)
		case p.Image != nil:
			ui.Image(c, p.Image).Grow(1).MinHeight(0).Fit(ui.Contain).Padding(12)
		case p.Web != nil:
			ui.WebView(c.Key("pdf-preview"), p.Web).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
				if p.Loading {
					ui.Text(c, "Loading preview…").FontSize(12).Padding(6, 10).Radius(6).Background(theme.Background).Absolute().Top(12).Left(12)
				}
			})
		case p.Loading:
			ui.Text(c, "Loading preview…").FontSize(12).TextColor(theme.TextMuted).Margin(ui.Auto)
		case p.Code != nil && f.ShowsRendered():
			f.Preview.editorFocused = false
			markdownPreview(c, theme, f, v)
		case p.Code != nil:
			codeTheme := editor.DefaultTheme(theme)
			if v.Opacity < 1 {
				codeTheme.Background = theme.Background.Alpha(0)
			}
			p.Code.Theme = codeTheme
			pane.SolidEditorPopups(p.Code, theme)
			view := editor.View(c.Key("code-preview"), p.Code).Grow(1).MinWidth(0).MinHeight(0)
			f.Preview.editorFocused = view.FocusWithin()
			if p.focusEditor {
				view.Focus()
				f.Preview.focusEditor = false
			}
		default:
			ui.Text(c, "This file cannot be previewed.").FontSize(12).TextColor(theme.TextMuted).Margin(ui.Auto)
		}
	})
}

// markdownPreview renders the previewed Markdown, the buffer's text so
// edits show once saved or not, in a readable column.
func markdownPreview(c *ui.Context, theme *ui.Theme, f *State, v PreviewViewOptions) {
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
	ui.Scroll(c.Key("markdown-preview")).Grow(1).MinWidth(0).MinHeight(0).Label("Markdown preview " + filepath.Base(p.Path)).Children(func() {
		ui.Column(c).Padding(18, 24, 28, 24).WidthPercent(100).MaxWidth(780).AlignSelf(ui.Center).Children(func() {
			if p.mdText == "" {
				ui.Text(c, "This Markdown file is empty.").FontSize(12).TextColor(theme.TextMuted)
				return
			}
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

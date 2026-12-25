package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// ErrChangedOnDisk reports that a file changed, or went away, after the
// Files pane read it, so saving would overwrite someone else's change.
var ErrChangedOnDisk = errors.New("the file changed on disk since it was opened")

// IsMarkdown reports whether path names a Markdown file by its extension.
func IsMarkdown(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mdx":
		return true
	}
	return false
}

// CanEdit reports whether the preview shows text that edit mode can change.
func (f *State) CanEdit() bool {
	p := f.Preview
	return p.Code != nil && p.Path != "" && !p.Loading && p.Note == ""
}

// Dirty reports whether the previewed file has edits that are not saved.
func (f *State) Dirty() bool {
	p := f.Preview
	return p.Editing && p.Code != nil && p.Code.Buffer != nil && p.Code.Buffer.Modified()
}

// ShowsChanges reports whether the preview shows the edits as a diff:
// once nothing differs from the saved text, the editor shows again.
func (f *State) ShowsChanges() bool {
	return f.Preview.ShowChanges && f.Dirty()
}

// ShowsRendered reports whether the preview renders Markdown rather than
// showing its source.
func (f *State) ShowsRendered() bool {
	return f.Preview.Markdown && f.Preview.Code != nil && !f.Preview.Editing && !f.MarkdownSource
}

// SetEditing turns edit mode on or off. Turning it off keeps the buffer:
// callers discard or save edits first.
func (f *State) SetEditing(on bool) {
	p := &f.Preview
	if p.Code == nil || on && !f.CanEdit() {
		return
	}
	p.Editing = on
	p.Code.ReadOnly = !on
	p.Code.NoActiveLine = !on
	p.focusEditor = on
}

// DiscardEdits puts the buffer back to the text last read or saved, as
// one step that Undo takes back, so discarded edits can be brought back.
func (f *State) DiscardEdits() {
	p := &f.Preview
	if p.Code != nil && p.Code.Buffer != nil && p.Code.Buffer.Modified() {
		p.Code.Buffer.Set(p.Text)
	}
}

// SavedText records a successful save of text, which the buffer held.
func (f *State) SavedText(text string, modTime time.Time, size int64) {
	p := &f.Preview
	p.Text, p.ModTime, p.Size, p.Saving, p.Disk = text, modTime, size, false, DiskSame
}

// ReloadText replaces the unedited buffer with text read anew from disk,
// keeping the editor's scroll and selections where the text is alike.
func (f *State) ReloadText(text string, modTime time.Time, size int64) {
	p := &f.Preview
	if p.Code == nil || f.Dirty() {
		return
	}
	if text != p.Text {
		p.Code.Buffer.Reset(text)
	}
	p.Text, p.ModTime, p.Size, p.Disk, p.Reloading = text, modTime, size, DiskSame, false
}

// EditorFocused reports whether the code preview had the keyboard focus
// when the pane last built, so its own Find takes Cmd+F.
func (f *State) EditorFocused() bool { return f.Preview.Code != nil && f.Preview.editorFocused }

// SaveText writes text over path through a temporary file in the same
// folder and a rename, so a failed write never leaves half a file. It
// keeps the file's permissions and writes through a symbolic link to its
// target. Unless force is set, it refuses with ErrChangedOnDisk when the
// file's modification time or size differs from modTime and size, as when
// another program wrote it after the Files pane read it. It returns the
// new modification time and size.
func SaveText(path string, text io.WriterTo, modTime time.Time, size int64, force bool) (time.Time, int64, error) {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return time.Time{}, 0, err
		}
		if !force {
			return time.Time{}, 0, ErrChangedOnDisk
		}
		target = path
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		if !info.Mode().IsRegular() {
			return time.Time{}, 0, fmt.Errorf("%s is not a regular file", filepath.Base(path))
		}
		if !force && (!info.ModTime().Equal(modTime) || info.Size() != size) {
			return time.Time{}, 0, ErrChangedOnDisk
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return time.Time{}, 0, err
	} else if !force {
		return time.Time{}, 0, ErrChangedOnDisk
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".larik-*")
	if err != nil {
		return time.Time{}, 0, err
	}
	done := false
	defer func() {
		if !done {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		return time.Time{}, 0, err
	}
	if _, err := text.WriteTo(tmp); err != nil {
		return time.Time{}, 0, err
	}
	if err := tmp.Sync(); err != nil {
		return time.Time{}, 0, err
	}
	if err := tmp.Close(); err != nil {
		return time.Time{}, 0, err
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return time.Time{}, 0, err
	}
	done = true
	info, err := os.Stat(target)
	if err != nil {
		return time.Time{}, 0, err
	}
	return info.ModTime(), info.Size(), nil
}

// LinkKind says what following a link in a Markdown preview does.
type LinkKind int

const (
	LinkNone     LinkKind = iota
	LinkExternal          // open the URL in the system's browser or mail app
	LinkAnchor            // scroll to a heading of the same document
	LinkFile              // select a file or folder inside the pane's root
)

// ResolveLink says where a link in the Markdown file at file goes: web
// and mail addresses open outside, #headings scroll, and relative paths
// select what they name when it exists inside root. Other links do
// nothing, so a document can't reach files outside the pane's folder.
func ResolveLink(root, file, dest string) (LinkKind, string) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return LinkNone, ""
	}
	if anchor, ok := strings.CutPrefix(dest, "#"); ok {
		return LinkAnchor, anchor
	}
	u, err := url.Parse(dest)
	if err != nil {
		return LinkNone, ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return LinkExternal, dest
	case "":
	default:
		return LinkNone, ""
	}
	if u.Path == "" {
		if u.Fragment != "" {
			return LinkAnchor, u.Fragment
		}
		return LinkNone, ""
	}
	path := filepath.FromSlash(u.Path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(file), path)
	}
	path = filepath.Clean(path)
	if !WithinRoot(root, path) {
		return LinkNone, ""
	}
	if _, err := os.Stat(path); err != nil {
		return LinkNone, ""
	}
	return LinkFile, path
}

// RootImages loads the images of a Markdown file at file from paths
// relative to it, as markdown.FileImages does, but only from inside
// root and no larger than MaxImagePreview.
func RootImages(root, file string) func(url string) (ui.ImageSource, error) {
	return func(dest string) (ui.ImageSource, error) {
		if strings.Contains(dest, "://") || strings.HasPrefix(dest, "data:") {
			return nil, fs.ErrNotExist
		}
		path := filepath.FromSlash(strings.TrimPrefix(dest, "file:"))
		if u, err := url.Parse(dest); err == nil && u.Scheme == "" {
			path = filepath.FromSlash(u.Path)
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(file), path)
		}
		path = filepath.Clean(path)
		if !WithinRoot(root, path) || !IsPreviewImage(path) {
			return nil, fs.ErrPermission
		}
		if resolved, err := filepath.EvalSymlinks(path); err != nil || !WithinRoot(root, resolved) && !withinResolvedRoot(root, resolved) {
			return nil, fs.ErrPermission
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.Size() > MaxImagePreview {
			return nil, fmt.Errorf("image is too large")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if strings.EqualFold(filepath.Ext(path), ".svg") {
			return ui.ParseSVG(data)
		}
		return ui.DecodeBitmap(data)
	}
}

func withinResolvedRoot(root, path string) bool {
	resolved, err := filepath.EvalSymlinks(root)
	return err == nil && WithinRoot(resolved, path)
}

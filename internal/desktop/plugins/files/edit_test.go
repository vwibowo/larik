package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestIsMarkdown(t *testing.T) {
	for path, want := range map[string]bool{
		"README.md": true, "notes.MARKDOWN": true, "page.mdx": true,
		"main.go": false, "md": false, "doc.txt": false,
	} {
		if got := IsMarkdown(path); got != want {
			t.Errorf("IsMarkdown(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestReadPreviewMarksMarkdownAndEmptyFiles(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "README.md")
	empty := filepath.Join(dir, "empty.txt")
	os.WriteFile(md, []byte("# Hi\n"), 0o644)
	os.WriteFile(empty, nil, 0o644)

	p := ReadPreview(md)
	if !p.Markdown || p.Text != "# Hi\n" || p.ModTime.IsZero() || p.Note != "" {
		t.Fatalf("markdown preview = %+v", p)
	}
	// An empty text file has no note, so it can be opened for editing.
	if p := ReadPreview(empty); p.Note != "" || p.Markdown {
		t.Fatalf("empty preview = %+v", p)
	}
}

func TestSaveTextKeepsModeAndLineEndings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(path, []byte("one\r\ntwo\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := ReadPreview(path)
	buf := editor.NewBuffer(p.Text)
	buf.Edit(editor.Edit{Start: buf.Len(), End: buf.Len(), Text: "three\n"})
	var out strings.Builder
	buf.Snapshot().WriteTo(&out)

	mod, size, err := SaveText(path, strings.NewReader(out.String()), p.ModTime, p.Size, false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "one\r\ntwo\r\nthree\r\n" {
		t.Fatalf("saved %q", data)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 || size != info.Size() || !mod.Equal(info.ModTime()) {
		t.Fatalf("mode %v size %d/%d", info.Mode().Perm(), size, info.Size())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestSaveTextRefusesExternalChanges(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	os.WriteFile(path, []byte("old"), 0o644)
	p := ReadPreview(path)
	os.WriteFile(path, []byte("someone else"), 0o644)
	os.Chtimes(path, time.Now(), p.ModTime.Add(time.Second))

	if _, _, err := SaveText(path, strings.NewReader("mine"), p.ModTime, p.Size, false); !errors.Is(err, ErrChangedOnDisk) {
		t.Fatalf("err = %v, want ErrChangedOnDisk", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "someone else" {
		t.Fatalf("refused save wrote %q", data)
	}
	if _, _, err := SaveText(path, strings.NewReader("mine"), p.ModTime, p.Size, true); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(path); string(data) != "mine" {
		t.Fatalf("forced save wrote %q", data)
	}

	// A file deleted since it was read counts as changed.
	os.Remove(path)
	if _, _, err := SaveText(path, strings.NewReader("x"), p.ModTime, p.Size, false); !errors.Is(err, ErrChangedOnDisk) {
		t.Fatalf("deleted file: err = %v", err)
	}
}

func TestSaveTextWritesThroughSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	link := filepath.Join(dir, "link.txt")
	os.WriteFile(target, []byte("a"), 0o644)
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	p := ReadPreview(link)
	if _, _, err := SaveText(link, strings.NewReader("b"), p.ModTime, p.Size, false); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Lstat(link); info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("saving replaced the symbolic link")
	}
	if data, _ := os.ReadFile(target); string(data) != "b" {
		t.Fatalf("target holds %q", data)
	}
}

func TestResolveLink(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	file := filepath.Join(root, "docs", "guide.md")
	other := filepath.Join(root, "README.md")
	os.WriteFile(file, nil, 0o644)
	os.WriteFile(other, nil, 0o644)
	outside := filepath.Join(filepath.Dir(root), "secret.md")

	cases := []struct {
		dest   string
		kind   LinkKind
		target string
	}{
		{"https://example.com", LinkExternal, "https://example.com"},
		{"mailto:a@example.com", LinkExternal, "mailto:a@example.com"},
		{"#install", LinkAnchor, "install"},
		{"../README.md", LinkFile, other},
		{"../README.md#usage", LinkFile, other},
		{"missing.md", LinkNone, ""},
		{"../../secret.md", LinkNone, ""},
		{outside, LinkNone, ""},
		{"javascript:alert(1)", LinkNone, ""},
		{"file:///etc/passwd", LinkNone, ""},
	}
	for _, c := range cases {
		kind, target := ResolveLink(root, file, c.dest)
		if kind != c.kind || target != c.target {
			t.Errorf("ResolveLink(%q) = %v %q, want %v %q", c.dest, kind, target, c.kind, c.target)
		}
	}
}

func TestRootImagesStaysInRoot(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "root")
	os.MkdirAll(root, 0o755)
	os.WriteFile(filepath.Join(parent, "outside.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), 0o644)
	os.WriteFile(filepath.Join(root, "in.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="1" height="1"/>`), 0o644)
	load := RootImages(root, filepath.Join(root, "README.md"))

	if _, err := load("../outside.svg"); err == nil {
		t.Fatal("loaded an image outside the root")
	}
	if _, err := load(filepath.Join(parent, "outside.svg")); err == nil {
		t.Fatal("loaded an absolute path outside the root")
	}
	if _, err := load("https://example.com/a.png"); err == nil {
		t.Fatal("loaded a remote image")
	}
	if err := os.Symlink(filepath.Join(parent, "outside.svg"), filepath.Join(root, "link.svg")); err == nil {
		if _, err := load("link.svg"); err == nil {
			t.Fatal("followed a symbolic link out of the root")
		}
	}
	if _, err := load("in.svg"); err != nil {
		t.Fatalf("image inside the root: %v", err)
	}
}

func TestEditStateAndDiscard(t *testing.T) {
	f := NewState(t.TempDir())
	f.Preview = Preview{Path: filepath.Join(f.Root, "a.md"), Text: "x", Markdown: true,
		Code: &editor.State{Buffer: editor.NewBuffer("x"), ReadOnly: true}}
	if !f.CanEdit() || f.Dirty() || !f.ShowsRendered() {
		t.Fatalf("read-only: canEdit %v dirty %v rendered %v", f.CanEdit(), f.Dirty(), f.ShowsRendered())
	}
	f.SetEditing(true)
	if f.Preview.Code.ReadOnly || f.ShowsRendered() {
		t.Fatal("edit mode left the editor read-only or rendered")
	}
	f.Preview.Code.Buffer.Set("y")
	if !f.Dirty() {
		t.Fatal("edited buffer is not dirty")
	}
	f.DiscardEdits()
	if f.Dirty() || f.Preview.Code.Buffer.String() != "x" {
		t.Fatalf("discard left %q", f.Preview.Code.Buffer.String())
	}
	f.SetEditing(false)
	if !f.Preview.Code.ReadOnly {
		t.Fatal("leaving edit mode kept the editor writable")
	}
}

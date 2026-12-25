package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	filespane "larik/internal/desktop/plugins/files"
)

// stubFilesChoice answers every Files question with choice and keeps the
// questions asked.
func stubFilesChoice(t *testing.T, choice int) *[]filesQuestion {
	t.Helper()
	var asked []filesQuestion
	old := askFilesChoice
	askFilesChoice = func(_ *App, q filesQuestion, then func(int)) {
		asked = append(asked, q)
		then(choice)
	}
	t.Cleanup(func() { askFilesChoice = old })
	return &asked
}

// editingFilesPane opens a Files pane on a folder of a.txt and b.txt,
// previewing a.txt in edit mode with "edited" typed over it.
func editingFilesPane(t *testing.T) (*App, *Pane, string, string) {
	t.Helper()
	root := t.TempDir()
	a, b := filepath.Join(root, "a.txt"), filepath.Join(root, "b.txt")
	os.WriteFile(a, []byte("alpha\n"), 0o644)
	os.WriteFile(b, []byte("beta\n"), 0o644)
	app := &App{}
	p := app.newTab(root).Focus
	app.startFiles(p)
	app.selectFile(p, a, false)
	f := p.filesState()
	if f.Preview.Code == nil {
		t.Fatalf("no text preview: %+v", f.Preview)
	}
	app.toggleFilesEdit(p)
	if !f.Preview.Editing || f.Preview.Code.ReadOnly {
		t.Fatal("Edit did not make the preview writable")
	}
	f.Preview.Code.Buffer.Set("edited\n")
	if !f.Dirty() {
		t.Fatal("typing did not mark the file dirty")
	}
	return app, p, a, b
}

func TestFilesEditSaves(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	app.saveFilesEdits(p, false, nil, nil)
	if data, _ := os.ReadFile(a); string(data) != "edited\n" {
		t.Fatalf("saved %q", data)
	}
	f := p.filesState()
	if f.Dirty() || f.Preview.Saving || f.Preview.Text != "edited\n" || app.err != "" {
		t.Fatalf("after save: dirty %v saving %v text %q err %q", f.Dirty(), f.Preview.Saving, f.Preview.Text, app.err)
	}
	// Leaving edit mode with nothing unsaved asks nothing.
	asked := stubFilesChoice(t, 2)
	app.toggleFilesEdit(p)
	if f.Preview.Editing || len(*asked) != 0 {
		t.Fatalf("Done: editing %v asked %d", f.Preview.Editing, len(*asked))
	}
}

func TestFilesSelectingAnotherFileAsksAboutEdits(t *testing.T) {
	app, p, a, b := editingFilesPane(t)
	f := p.filesState()

	// Cancel keeps the edits and the selection.
	asked := stubFilesChoice(t, 2)
	app.selectFile(p, b, false)
	if len(*asked) != 1 || !strings.Contains((*asked)[0].message, "a.txt") || f.Selected != a || !f.Dirty() {
		t.Fatalf("cancel: asked %v selected %q dirty %v", *asked, f.Selected, f.Dirty())
	}
	// Selecting the edited file again keeps its edits without asking.
	app.selectFile(p, a, false)
	if len(*asked) != 1 || !f.Dirty() {
		t.Fatal("reselecting the edited file asked or dropped its edits")
	}
	// Don't Save discards them and moves on.
	stubFilesChoice(t, 1)
	app.selectFile(p, b, false)
	if f.Selected != b || f.Preview.Editing {
		t.Fatalf("discard: selected %q editing %v", f.Selected, f.Preview.Editing)
	}
	if data, _ := os.ReadFile(a); string(data) != "alpha\n" {
		t.Fatalf("discarded edits were written: %q", data)
	}
}

func TestFilesSaveChoiceWritesBeforeMoving(t *testing.T) {
	app, p, a, b := editingFilesPane(t)
	stubFilesChoice(t, 0)
	app.selectFile(p, b, false)
	if data, _ := os.ReadFile(a); string(data) != "edited\n" || p.filesState().Selected != b {
		t.Fatalf("save and move: file %q selected %q", data, p.filesState().Selected)
	}
}

func TestFilesSaveAsksWhenFileChangedOnDisk(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	os.WriteFile(a, []byte("someone else\n"), 0o644)
	os.Chtimes(a, time.Now(), time.Now().Add(time.Minute))

	asked := stubFilesChoice(t, 2)
	app.saveFilesEdits(p, false, nil, nil)
	if len(*asked) != 1 || !strings.Contains((*asked)[0].message, "changed on disk") || !p.filesState().Dirty() {
		t.Fatalf("conflict: asked %v dirty %v", *asked, p.filesState().Dirty())
	}
	if data, _ := os.ReadFile(a); string(data) != "someone else\n" {
		t.Fatalf("cancelled save wrote %q", data)
	}
	stubFilesChoice(t, 0)
	app.saveFilesEdits(p, false, nil, nil)
	if data, _ := os.ReadFile(a); string(data) != "edited\n" || p.filesState().Dirty() {
		t.Fatalf("overwrite wrote %q", data)
	}
}

func TestFilesReloadAfterConflictKeepsEditMode(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	os.WriteFile(a, []byte("someone else\n"), 0o644)
	os.Chtimes(a, time.Now(), time.Now().Add(time.Minute))
	stubFilesChoice(t, 1)
	app.saveFilesEdits(p, false, nil, nil)
	f := p.filesState()
	if f.Dirty() || !f.Preview.Editing || f.Preview.Code.Buffer.String() != "someone else\n" {
		t.Fatalf("reload: dirty %v editing %v text %q", f.Dirty(), f.Preview.Editing, f.Preview.Code.Buffer.String())
	}
}

func TestFilesRefreshKeepsUnsavedEdits(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	app.refreshFiles(p)
	f := p.filesState()
	if f.Selected != a || !f.Dirty() || f.Preview.Code.Buffer.String() != "edited\n" {
		t.Fatalf("refresh: selected %q dirty %v", f.Selected, f.Dirty())
	}
}

func TestClosingFilesPaneAsksAboutEdits(t *testing.T) {
	app, p, _, _ := editingFilesPane(t)
	asked := stubAskClose(t, false, false)
	app.requestClosePane(p)
	if p.closed || len(*asked) != 1 || !strings.Contains((*asked)[0].detail, "a.txt") || !(*asked)[0].noDontAsk {
		t.Fatalf("close: closed %v asked %+v", p.closed, *asked)
	}
	if app.guardUnsavedEdits("Discard and Quit", func() {}, func() {}) {
		t.Fatal("quit went ahead with unsaved file edits")
	}
}

func TestFilesPaneRendersMarkdownAndEditMode(t *testing.T) {
	root := t.TempDir()
	md := filepath.Join(root, "README.md")
	os.WriteFile(md, []byte("# Title\n\nSome **bold** text and a [link](https://example.com).\n\n- one\n- two\n\n```go\nfunc main() {}\n```\n"), 0o644)
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: md}}}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	a.selectFile(p, md, false)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	tt.Frame()
	dump := func(name string) {
		if dir := os.Getenv("LARIK_FILES_PNG"); dir != "" {
			out, _ := os.Create(filepath.Join(dir, name))
			png.Encode(out, tt.Image())
			out.Close()
		}
	}
	dump("rendered.png")
	if tt.HasText(shortDir(root)) {
		t.Fatal("the sidebar still shows the folder label")
	}
	if !tt.HasText("Title") || tt.HasText("# Title") {
		t.Fatalf("Markdown did not render: %v", tt.Texts())
	}
	if err := tt.Click("Show source"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !f.MarkdownSource {
		t.Fatal("Show source did not switch to the source")
	}
	if err := tt.Click("Edit (" + filespane.ShortcutLabel("E") + ")"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	f.Preview.Code.Buffer.Set("# Changed\n")
	tt.Frame()
	dump("editing.png")
	if !f.Preview.Editing || !f.Dirty() || !tt.HasText("Unsaved changes") {
		t.Fatalf("edit mode: editing %v dirty %v", f.Preview.Editing, f.Dirty())
	}
	if err := tt.Click("Save (" + filespane.ShortcutLabel("S") + ")"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(md); string(data) != "# Changed\n" || f.Dirty() {
		t.Fatalf("Save button wrote %q", data)
	}
}

func TestFilesSidebarMoreMenu(t *testing.T) {
	root := t.TempDir()
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	tt.Frame()
	if dir := os.Getenv("LARIK_FILES_PNG"); dir != "" {
		out, _ := os.Create(filepath.Join(dir, "sidebar.png"))
		png.Encode(out, tt.Image())
		out.Close()
	}
	if err := tt.Click("More"); err != nil {
		t.Fatal(err)
	}
	menu := strings.Join(tt.Menu(), "|")
	for _, item := range []string{"Refresh", "Show hidden files", "Show ignored files"} {
		if !strings.Contains(menu, item) {
			t.Fatalf("More menu %q lacks %q", menu, item)
		}
	}
	if err := tt.ChooseMenuItem("Show hidden files"); err != nil {
		t.Fatal(err)
	}
	if !f.ShowHidden && !p.filesState().ShowHidden {
		t.Fatal("Show hidden files did not toggle")
	}
}

func TestFilesFailedSaveKeepsSelection(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into read-only folders")
	}
	app, p, a, b := editingFilesPane(t)
	f := p.filesState()
	// Clicking b picks it before the question; a failed save puts the
	// highlight back on the edited file.
	f.Picked, f.Anchor = []string{b}, b
	os.Chmod(filepath.Dir(a), 0o500)
	t.Cleanup(func() { os.Chmod(filepath.Dir(a), 0o755) })
	stubFilesChoice(t, 0)
	app.selectFile(p, b, false)
	if f.Selected != a || !f.Dirty() || len(f.Picked) != 0 || f.Anchor != a || app.err == "" {
		t.Fatalf("failed save: selected %q picked %v anchor %q dirty %v err %q", f.Selected, f.Picked, f.Anchor, f.Dirty(), app.err)
	}
}

func TestFilesDiskChangesReloadOrMark(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	f := p.filesState()
	code := f.Preview.Code
	write := func(text string) os.FileInfo {
		os.WriteFile(a, []byte(text), 0o644)
		os.Chtimes(a, time.Now(), time.Now().Add(time.Hour))
		info, _ := os.Stat(a)
		return info
	}

	// Edited: marked as changed, edits kept.
	info := write("outside\n")
	if !app.checkFilesDisk(p, code, info, nil) || f.Preview.Disk != filespane.DiskChanged || code.Buffer.String() != "edited\n" {
		t.Fatalf("dirty: disk %v text %q", f.Preview.Disk, code.Buffer.String())
	}
	// Deleted: marked as deleted.
	os.Remove(a)
	_, err := os.Stat(a)
	app.checkFilesDisk(p, code, nil, err)
	if f.Preview.Disk != filespane.DiskDeleted {
		t.Fatalf("deleted: disk %v", f.Preview.Disk)
	}
	// Unedited: reloads in place, still editing.
	f.DiscardEdits()
	info = write("reloaded\n")
	app.checkFilesDisk(p, code, info, nil)
	if f.Preview.Code != code || code.Buffer.String() != "reloaded\n" || f.Preview.Disk != filespane.DiskSame || !f.Preview.Editing || f.Dirty() {
		t.Fatalf("clean: text %q disk %v editing %v", code.Buffer.String(), f.Preview.Disk, f.Preview.Editing)
	}
	// Unchanged: nothing happens. Another preview: the watcher stops.
	info, _ = os.Stat(a)
	if !app.checkFilesDisk(p, code, info, nil) || code.Buffer.String() != "reloaded\n" {
		t.Fatal("an unchanged file reloaded")
	}
	app.selectFile(p, "", false)
	if app.checkFilesDisk(p, code, info, nil) {
		t.Fatal("the watcher of a closed preview kept going")
	}
}

func TestFilesCmdFFindsInEditor(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	os.WriteFile(path, []byte("hello\n"), 0o644)
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: path}}}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	a.selectFile(p, path, false)
	tt := ui.NewTester(func() { a.filesView(p, 1); a.filesShortcuts() }, 900, 550)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !tt.Focused("Search files and folders") {
		t.Fatal("Cmd+F in the tree did not focus the file search")
	}
	a.toggleFilesEdit(p)
	tt.Frame()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if tt.Focused("Search files and folders") {
		t.Fatal("Cmd+F in the editor jumped to the file search")
	}
	if !tt.HasText("Match case") {
		t.Fatalf("Cmd+F did not open the editor's find bar: %v", tt.Texts())
	}
}

func TestFilesDiscardButtonRevertsAndUndoRestores(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	os.WriteFile(path, []byte("one\r\ntwo\r\n"), 0o644)
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: path}}}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	a.selectFile(p, path, false)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	a.toggleFilesEdit(p)
	tt.Frame()
	if tt.HasText("Discard changes") {
		t.Fatal("Discard shows without edits")
	}
	f.Preview.Code.Buffer.Set("changed\n")
	tt.Frame()
	if err := tt.Click("Discard changes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if f.Dirty() || !f.Preview.Editing || tt.HasText("Discard changes") {
		t.Fatalf("discard: dirty %v editing %v", f.Dirty(), f.Preview.Editing)
	}
	if data, _ := os.ReadFile(path); string(data) != "one\r\ntwo\r\n" {
		t.Fatalf("discard touched the file: %q", data)
	}
	f.Preview.Code.Buffer.Undo()
	if !f.Dirty() || f.Preview.Code.Buffer.String() != "changed\n" {
		t.Fatalf("undo after discard: %q", f.Preview.Code.Buffer.String())
	}
}

func TestFilesShowChangesDiffsAgainstSavedText(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a.txt")
	os.WriteFile(path, []byte("one\ntwo\n"), 0o644)
	f := filespane.NewState(root)
	defer f.Close()
	f.Dirs[root] = &filespane.Directory{Loaded: true, Entries: []filespane.Entry{{Path: path}}}
	p := &Pane{instance: f}
	a, _ := focusTestApp(p)
	a.selectFile(p, path, false)
	tt := ui.NewTester(func() { a.filesView(p, 1) }, 900, 550)
	a.toggleFilesEdit(p)
	tt.Frame()
	if tt.HasText("Show changes") {
		t.Fatal("Show changes shows without edits")
	}
	f.Preview.Code.Buffer.Set("one\nthree\n")
	tt.Frame()
	if err := tt.Click("Show changes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed("Changes"); !ok || f.Preview.Diff == nil {
		t.Fatalf("no diff of the edits: %q", tt.Texts())
	}
	if added, deleted := f.Preview.Diff.Stats(); added != 1 || deleted != 1 {
		t.Fatalf("diff has %d added and %d deleted lines, want one of each", added, deleted)
	}
	// Discarding leaves nothing to compare: the editor shows again.
	if err := tt.Click("Discard changes"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, ok := tt.AccessNamed("Changes"); ok || f.Dirty() {
		t.Fatal("the diff stayed after discarding")
	}
}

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
	app.saveFilesEdits(p, false, nil)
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
	app.saveFilesEdits(p, false, nil)
	if len(*asked) != 1 || !strings.Contains((*asked)[0].message, "changed on disk") || !p.filesState().Dirty() {
		t.Fatalf("conflict: asked %v dirty %v", *asked, p.filesState().Dirty())
	}
	if data, _ := os.ReadFile(a); string(data) != "someone else\n" {
		t.Fatalf("cancelled save wrote %q", data)
	}
	stubFilesChoice(t, 0)
	app.saveFilesEdits(p, false, nil)
	if data, _ := os.ReadFile(a); string(data) != "edited\n" || p.filesState().Dirty() {
		t.Fatalf("overwrite wrote %q", data)
	}
}

func TestFilesReloadAfterConflictKeepsEditMode(t *testing.T) {
	app, p, a, _ := editingFilesPane(t)
	os.WriteFile(a, []byte("someone else\n"), 0o644)
	os.Chtimes(a, time.Now(), time.Now().Add(time.Minute))
	stubFilesChoice(t, 1)
	app.saveFilesEdits(p, false, nil)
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
	tt := ui.NewTester(func(c *ui.Context) { a.filesView(c, p, 1) }, 900, 550)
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
	tt := ui.NewTester(func(c *ui.Context) { a.filesView(c, p, 1) }, 900, 550)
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

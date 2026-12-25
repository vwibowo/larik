package desktop

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"

	filespane "larik/internal/desktop/plugins/files"
)

// filesQuestion is a choice about edits in a Files pane.
type filesQuestion struct {
	message, detail string
	buttons         []string
	cancel          int
	destructive     []int
}

// askFilesChoice shows q and calls then on the main thread with the index
// of the button chosen, or q.cancel when the dialog fails or there is no
// window; tests replace it.
var askFilesChoice = func(a *App, q filesQuestion, then func(int)) {
	win := a.win
	if win == nil {
		then(q.cancel)
		return
	}
	go func() {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: win, Type: mygo.MessageWarning, Title: q.message,
			Message: q.message, Detail: q.detail, Buttons: q.buttons, DefaultButton: 0, CancelButton: q.cancel,
			DestructiveButtons: q.destructive})
		win.Update(a.bumped(func() {
			if a.win != win {
				return
			}
			choice := q.cancel
			if err == nil && res.Button >= 0 && res.Button < len(q.buttons) {
				choice = res.Button
			}
			then(choice)
		}))
	}()
}

// guardFilesEdits runs proceed at once when the pane's file has no
// unsaved edits, and otherwise asks to save them, discard them or cancel,
// running cancel then.
func (a *App) guardFilesEdits(p *Pane, proceed, cancel func()) {
	f := p.filesState()
	if f == nil || !f.Dirty() {
		proceed()
		return
	}
	code, name := f.Preview.Code, filepath.Base(f.Preview.Path)
	askFilesChoice(a, filesQuestion{
		message: "Save changes to “" + name + "”?",
		detail:  "Your changes will be lost if you don't save them.",
		buttons: []string{"Save", "Don't Save", "Cancel"}, cancel: 2, destructive: []int{1},
	}, func(choice int) {
		cur := p.filesState()
		if p.closed || cur == nil || cur.Preview.Code != code {
			return
		}
		switch choice {
		case 0:
			a.saveFilesEdits(p, false, proceed, cancel)
		case 1:
			cur.DiscardEdits()
			proceed()
		default:
			if cancel != nil {
				cancel()
			}
		}
		a.changed()
	})
}

// toggleFilesEdit enters edit mode for the previewed file, or leaves it
// after asking about unsaved edits.
func (a *App) toggleFilesEdit(p *Pane) {
	f := p.filesState()
	if f == nil || f.Preview.Saving {
		return
	}
	if !f.Preview.Editing {
		f.SetEditing(true)
		a.changed()
		return
	}
	code := f.Preview.Code
	a.guardFilesEdits(p, func() {
		if cur := p.filesState(); cur != nil && cur.Preview.Code == code {
			cur.SetEditing(false)
			a.changed()
		}
	}, nil)
}

// discardFilesEdits puts the previewed file back to its saved text and
// stays in edit mode; Undo brings the edits back.
func (a *App) discardFilesEdits(p *Pane) {
	f := p.filesState()
	if f == nil || !f.Dirty() || f.Preview.Saving {
		return
	}
	f.DiscardEdits()
	a.changed()
}

// saveFilesEdits writes the previewed file's edits, then runs then, or
// failed when they stay unsaved. When the file changed on disk since it
// was read, it asks whether to overwrite it or reload it, unless force is
// set.
func (a *App) saveFilesEdits(p *Pane, force bool, then, failed func()) {
	f := p.filesState()
	if f == nil || f.Preview.Saving {
		return
	}
	if !f.Dirty() {
		if then != nil {
			then()
		}
		return
	}
	code, path := f.Preview.Code, f.Preview.Path
	snap, version := code.Buffer.Snapshot(), code.Buffer.Version()
	modTime, size := f.Preview.ModTime, f.Preview.Size
	f.Preview.Saving = true
	a.filesWork(func() {
		var buf bytes.Buffer
		_, err := snap.WriteTo(&buf)
		text := buf.String()
		if err == nil {
			modTime, size, err = filespane.SaveText(path, strings.NewReader(text), modTime, size, force)
		}
		a.filesResult(func() {
			cur := p.filesState()
			if p.closed || cur == nil || cur.Preview.Code != code {
				return
			}
			cur.Preview.Saving = false
			switch {
			case errors.Is(err, filespane.ErrChangedOnDisk):
				a.askFilesConflict(p, then, failed)
			case err != nil:
				a.err = "Can't save " + filepath.Base(path) + ": " + err.Error()
				if failed != nil {
					failed()
				}
			default:
				cur.SavedText(text, modTime, size)
				if code.Buffer.Version() == version {
					code.Buffer.MarkSaved()
				}
				if then != nil {
					then()
				}
			}
			a.changed()
		})
	})
}

// askFilesConflict asks what to do when the file being saved changed on
// disk: overwrite it with the edits, or reload it and lose them.
func (a *App) askFilesConflict(p *Pane, then, failed func()) {
	f := p.filesState()
	if f == nil {
		return
	}
	code, path := f.Preview.Code, f.Preview.Path
	detail := "Another program changed it after it was opened. Overwrite it with your edits, or reload it and discard them."
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		detail = "It was moved or deleted after it was opened. Save it again with your edits, or discard them."
	}
	askFilesChoice(a, filesQuestion{
		message: "“" + filepath.Base(path) + "” changed on disk",
		detail:  detail,
		buttons: []string{"Overwrite", "Reload", "Cancel"}, cancel: 2, destructive: []int{0, 1},
	}, func(choice int) {
		cur := p.filesState()
		if p.closed || cur == nil || cur.Preview.Code != code {
			return
		}
		switch choice {
		case 0:
			a.saveFilesEdits(p, true, then, failed)
			return
		case 1:
			cur.DiscardEdits()
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				a.loadFile(p, path, false, true)
			} else {
				cur.SetEditing(false)
			}
		}
		// Reloading or cancelling leaves the edits unsaved: whatever
		// waited on the save doesn't go ahead.
		if failed != nil {
			failed()
		}
		a.changed()
	})
}

// openFilesLink follows a link in a Markdown preview: web and mail
// addresses open outside, and files inside the pane's folder are selected
// in its tree.
func (a *App) openFilesLink(p *Pane, dest string) {
	f := p.filesState()
	if f == nil || f.Preview.Path == "" {
		return
	}
	kind, target := filespane.ResolveLink(f.Root, f.Preview.Path, dest)
	switch kind {
	case filespane.LinkExternal:
		_ = mygo.Shell.OpenExternal(target)
	case filespane.LinkFile:
		for dir := filepath.Dir(target); filesPathInside(f.Root, dir) && dir != f.Root; dir = filepath.Dir(dir) {
			open := true
			f.Open[dir] = &open
			a.loadFilesDir(p, dir)
		}
		a.selectFilesResult(p, target)
	}
}

// unsavedFileEdits names the files with unsaved edits in panes.
func unsavedFileEdits(panes []*Pane) []string {
	var names []string
	for _, p := range panes {
		if f := p.filesState(); f != nil && !p.closed && f.Dirty() {
			names = append(names, filepath.Base(f.Preview.Path))
		}
	}
	return names
}

// filesWatchEvery is how often an open text preview looks at its file.
const filesWatchEvery = time.Second

// watchFilesPreview looks at the previewed text file every second until
// the preview closes, reloading it when it changes on disk.
func (a *App) watchFilesPreview(p *Pane) {
	f := p.filesState()
	if a.win == nil || f == nil || f.Preview.Code == nil || f.Preview.Unwatch != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.Preview.Unwatch = cancel
	win, code, path := a.win, f.Preview.Code, f.Preview.Path
	go func() {
		tick := time.NewTicker(filesWatchEvery)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			info, err := os.Stat(path)
			win.Update(a.bumped(func() {
				if ctx.Err() == nil && !a.checkFilesDisk(p, code, info, err) {
					cancel()
				}
			}))
		}
	}()
}

// checkFilesDisk compares what os.Stat found with the file the preview
// holds in code: an unedited file reloads, and an edited one is marked as
// changed on disk, for the save to ask about. It reports false once the
// preview no longer shows code.
func (a *App) checkFilesDisk(p *Pane, code *editor.State, info os.FileInfo, err error) bool {
	f := p.filesState()
	if p.closed || f == nil || f.Preview.Code != code {
		return false
	}
	pv := &f.Preview
	if pv.Saving || pv.Reloading {
		return true
	}
	disk := filespane.DiskSame
	switch {
	case errors.Is(err, fs.ErrNotExist):
		disk = filespane.DiskDeleted
	case err != nil:
		return true
	case !info.ModTime().Equal(pv.ModTime) || info.Size() != pv.Size:
		disk = filespane.DiskChanged
	}
	if disk == filespane.DiskChanged && !f.Dirty() {
		a.reloadFilesPreview(p)
		return true
	}
	if pv.Disk != disk {
		pv.Disk = disk
		a.changed()
	}
	return true
}

// reloadFilesPreview reads the previewed file again into its unedited
// buffer, or previews it anew when it is no longer text.
func (a *App) reloadFilesPreview(p *Pane) {
	f := p.filesState()
	if f == nil || f.Preview.Code == nil || f.Dirty() {
		return
	}
	code, path := f.Preview.Code, f.Preview.Path
	f.Preview.Reloading = true
	a.filesWork(func() {
		next := filespane.ReadPreview(path)
		a.filesResult(func() {
			cur := p.filesState()
			if p.closed || cur == nil || cur.Preview.Code != code {
				return
			}
			cur.Preview.Reloading = false
			if cur.Dirty() {
				return
			}
			if next.Note != "" || next.Image != nil || next.Pdf {
				a.loadFile(p, path, false, false)
			} else {
				cur.ReloadText(next.Text, next.ModTime, next.Size)
			}
			a.changed()
		})
	})
}

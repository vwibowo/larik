package desktop

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"

	filespane "larik/internal/desktop/plugins/files"
)

// filesWatchEvery is how often a watch looks at a file or folder where
// the system can't tell of changes, as on a network share.
const filesWatchEvery = time.Second

// watchFilesPreview follows the previewed text file until the preview
// closes, reloading it when it changes on disk: through the system's file
// events, or by looking every second where it has none.
func (a *App) watchFilesPreview(p *Pane) {
	f := p.filesState()
	if a.win == nil || f == nil || f.Preview.Code == nil || f.Preview.Unwatch != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.Preview.Unwatch = cancel
	win, code, file := a.win, f.Preview.Code, f.Preview.Path
	check := func() {
		info, err := os.Stat(file)
		win.Update(a.bumped(func() {
			if ctx.Err() == nil && !a.checkFilesDisk(p, code, info, err) {
				cancel()
			}
		}))
	}
	go func() {
		w, err := mygo.WatchFiles(ctx, file, mygo.FileWatchOptions{PollInterval: filesWatchEvery})
		if err != nil {
			pollFilesPreview(ctx, check)
			return
		}
		for {
			_, err := w.Next(ctx)
			if ctx.Err() != nil {
				return
			}
			check()
			if err != nil {
				// The file's folder went (io.EOF), which check told.
				return
			}
		}
	}()
}

// pollFilesPreview checks the previewed file every second until ctx ends,
// where a watch could not start.
func pollFilesPreview(ctx context.Context, check func()) {
	tick := time.NewTicker(filesWatchEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			check()
		}
	}
}

// watchFilesTree follows the pane's folder while its state lives, reading
// again the folders the tree shows when files come, go or are renamed in
// them. Version control's and dependencies' folders are not watched.
func (a *App) watchFilesTree(p *Pane) {
	f := p.filesState()
	if a.win == nil || f == nil {
		return
	}
	win, root, ctx := a.win, f.Root, f.Ctx
	go func() {
		w, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Ignore: filesUnwatched})
		if err != nil {
			return // no file events here: Refresh reads the folder again
		}
		for {
			events, err := w.Next(ctx)
			if len(events) > 0 {
				hints := make([]string, len(events))
				for i, ev := range events {
					hints[i] = ev.Path
				}
				win.Update(a.bumped(func() {
					if p.closed || p.filesState() != f {
						return
					}
					for _, dir := range filesDirsHinted(root, f.Dirs, hints) {
						a.reloadFilesDir(p, dir)
					}
				}))
			}
			if err != nil {
				return
			}
		}
	}()
}

// filesUnwatched tells the folders a tree's watch leaves out.
func filesUnwatched(rel string, isDir bool) bool {
	name := path.Base(rel)
	return isDir && (name == ".git" || name == "node_modules")
}

// filesDirsHinted lists the loaded folders at or under the folders the
// watch hinted at, by their paths relative to root ("." for all).
func filesDirsHinted(root string, dirs map[string]*filespane.Directory, hints []string) []string {
	var out []string
	for dir, d := range dirs {
		if d == nil || !d.Loaded {
			continue
		}
		for _, hint := range hints {
			if filesPathInside(filepath.Join(root, filepath.FromSlash(hint)), dir) {
				out = append(out, dir)
				break
			}
		}
	}
	return out
}

// reloadFilesDir reads a loaded folder again, keeping its rows until the
// new ones come.
func (a *App) reloadFilesDir(p *Pane, dir string) {
	f := p.filesState()
	if f == nil {
		return
	}
	d := f.Dirs[dir]
	if d == nil || !d.Loaded || d.Loading {
		return
	}
	d.Loading = true
	a.filesWork(func() {
		entries, err := filespane.ReadDir(f.Ctx, f.Root, dir, f.ShowHidden, f.ShowIgnored)
		a.filesResult(func() {
			if p.closed || p.filesState() != f || f.Ctx.Err() != nil {
				return
			}
			d.Loading = false
			if err != nil {
				d.Err = err.Error()
				return
			}
			d.Entries, d.Err = entries, ""
		})
	})
}

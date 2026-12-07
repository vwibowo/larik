// Larik Desktop is a terminal of tabs and split panes, after Superlogical's Rex,
// in MyGo's native UI. Its shells run in a session server of their own,
// so that they outlive the app: quit it, open it again, and every tab and
// pane is back as it was, its programs still running.
//
// Embedded in the larik binary as `larik desktop`.
package rexapp

import (
	"encoding/json"
	"log"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/rexapp/internal/rex"
)

func Serve() error { return rex.Serve() }

func Run() error {
	mygo.App.DisablePressAndHold()
	// The state of the sessions lives in the app's data directory, which
	// the server it starts takes from LARIK_DESKTOP_DIR.
	if os.Getenv("LARIK_DESKTOP_DIR") == "" {
		os.Setenv("LARIK_DESKTOP_DIR", rex.Dir())
	}
	importError := migrateClassicDatabase(databaseStorePath(), classicDatabasePath(), classicMigrationMarker())
	registerFonts()
	loadSettings()
	a := &App{}
	if importError != nil {
		a.err = "Could not import classic database connections: " + importError.Error()
	}
	mygo.App.OnWindowCreated(func(w *mygo.Window) {
		if page := w.Page(); page != nil {
			a.configureBrowserPage(nil, nil, page)
		}
	})
	mygo.App.SetMenu(a.menu())
	mygo.App.WhenReady(a.open)
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && a.win == nil {
			a.open()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		if runtime.GOOS != "darwin" {
			mygo.App.Quit()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		a.saveNow()
		if !a.sidebarWidthDue.IsZero() {
			a.savePreferences()
			a.sidebarWidthDue = time.Time{}
		}
	})
	return mygo.App.Run()
}

// open opens the window, with the tabs the server kept.
func (a *App) open() {
	client, err := rex.Connect()
	if err != nil {
		log.Print(err)
		mygo.Dialog.Error("Larik Desktop could not start its session server", err.Error())
		mygo.App.Quit()
		return
	}
	a.client = client
	a.hello, err = client.Hello()
	if err == nil && mygo.IsDev() && staleServer(a.hello) {
		// A server a build before this one started runs that build's
		// code: start one of this build's, ending its sessions.
		if client, err = client.Restart(a.hello.PID); err == nil {
			a.client = client
			a.hello, err = client.Hello()
		} else {
			log.Print(err)
			mygo.Dialog.Error("Larik Desktop could not restart its session server", err.Error())
			mygo.App.Quit()
			return
		}
	}
	if err == nil && a.hello.Version != rex.ProtocolVersion {
		a.err = "The session server is of another version of Larik Desktop: quit and end all sessions to restart it."
	}
	a.reset()
	opts := mygo.WindowOptions{
		Title:                "Larik Desktop",
		Width:                1000,
		Height:               620,
		MinWidth:             560,
		MinHeight:            340,
		StateKey:             "main",
		TitleBarStyle:        mygo.TitleBarHiddenInset,
		TitleBarHeight:       titleH,
		TrafficLightPosition: &mygo.Point{X: 16, Y: 15},
		Transparent:          true,
		Vibrancy:             desktopWindowVibrancy(),
		Content:              ui.View(a.view),
	}
	if ownControls {
		// The title bar draws the window's controls (windowControls).
		opts.TitleBarStyle, opts.Frameless = mygo.TitleBarDefault, true
	}
	win := mygo.NewWindow(opts)
	a.win = win
	if !a.restore() {
		cwd, _ := os.Getwd()
		a.newTab(cwd)
	}
	a.changed()
	closeControl := a.startControl(win)
	go a.poll(win, client)
	a.debugHook()
	win.OnClosed(func() {
		closeControl()
		a.saveNow()
		if !a.sidebarWidthDue.IsZero() {
			a.savePreferences()
			a.sidebarWidthDue = time.Time{}
		}
		a.quitting = true
		for _, t := range a.tabs {
			for _, p := range t.panes() {
				p.closed = true
				a.closeFiles(p)
				a.closeDatabase(p)
				if p.term != nil {
					p.term.Close() // detaches: the session goes on
				}
				if p.browser != nil {
					for _, tab := range p.browser.tabs {
						if tab.view != nil {
							tab.view.Destroy()
							tab.view = nil
						}
					}
				}
			}
		}
		a.client.Close()
		a.win = nil
	})
}

// saveNow sends the layout to the server and waits for it to be kept.
func (a *App) saveNow() {
	if a.client == nil || len(a.tabs) == 0 && !a.quitting {
		return
	}
	b, err := json.Marshal(a.snapshot())
	if err != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		a.client.SetLayout(b)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}

// reset forgets the state of a window that closed, keeping the server's
// connection, for the next window.
func (a *App) reset() {
	a.tabs, a.active, a.focusReq = nil, 0, nil
	a.sidebarOpen = nil
	a.sidebarWidthDue = time.Time{}
	a.sidebarSearch = ""
	a.paletteOpen, a.hostOpen, a.renaming = false, false, nil
	a.saveDue, a.quitting, a.lastSnapshot, a.title = false, false, "", ""
}

// staleServer reports whether the server runs another build of the app
// than this one, as after mygo dev rebuilt it.
func staleServer(h rex.Hello) bool {
	exe, at := rex.Executable()
	return h.Exe != exe || !h.ExeTime.Equal(at)
}

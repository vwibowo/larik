// Larik Desktop is a terminal of tabs and split panes, after Superlogical's Rex,
// in MyGo's native UI. Its shells run in a session server of their own,
// so that they outlive the app: quit it, open it again, and every tab and
// pane is back as it was, its programs still running.
//
// Embedded in the larik binary as `larik desktop`.
package desktop

import (
	"encoding/json"
	"log"
	"os"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"larik/internal/desktop/rex"
)

func Serve() error { return rex.Serve() }

// EnsureServer starts the session server of this machine when none runs.
func EnsureServer() error {
	if os.Getenv("LARIK_DESKTOP_DIR") == "" {
		os.Setenv("LARIK_DESKTOP_DIR", rex.Dir())
	}
	return rex.EnsureServer()
}

// EnsureInfo says where this machine's session server listens, for
// another machine's Desktop to forward.
func EnsureInfo(version string) rex.EnsureInfo {
	return rex.EnsureInfo{Protocol: rex.ProtocolVersion, Socket: rex.SocketPath(), Version: version}
}

func Run() error {
	disablePressAndHold()
	// The state of the sessions lives in the app's data directory, which
	// the server it starts takes from LARIK_DESKTOP_DIR.
	if os.Getenv("LARIK_DESKTOP_DIR") == "" {
		os.Setenv("LARIK_DESKTOP_DIR", rex.Dir())
	}
	registerFonts()
	loadSettings()
	a := &App{}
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
	hello, err := client.Hello()
	if err == nil {
		client, hello, err = transitionLegacyDesktop(client, hello)
	}
	if err != nil {
		log.Print(err)
		mygo.Dialog.Error("Larik Desktop could not prepare its state", err.Error())
		mygo.App.Quit()
		return
	}
	a.client, a.hello = client, hello
	a.adoptLocal(client, hello)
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
		Opacity:              prefs.DesktopOpacity,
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
	a.startPoll(win, client)
	a.debugHook()
	win.OnClosed(func() {
		closeControl()
		a.saveNow()
		if !a.sidebarWidthDue.IsZero() {
			a.savePreferences()
			a.sidebarWidthDue = time.Time{}
		}
		a.quitting = true
		a.endAllClosed()
		a.detachPanes()
		if a.pollStop != nil {
			close(a.pollStop)
			a.pollStop = nil
		}
		a.client.Close()
		a.closeHosts()
		a.win = nil
	})
}

// detachPanes releases pane views while leaving terminal sessions in rex.
func (a *App) detachPanes() {
	for _, t := range a.tabs {
		for _, p := range t.panes() {
			p.closed = true
			if p.instance != nil {
				p.instance.Close()
			}
		}
	}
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

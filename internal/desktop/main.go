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
	_, settingsErr := os.Stat(settingsPath())
	firstLaunch := os.IsNotExist(settingsErr)
	loadSettings()
	a := &App{}
	a.startTeam()
	mygo.App.OnWindowCreated(func(w *mygo.Window) {
		if page := w.Page(); page != nil {
			a.configureBrowserPage(nil, nil, page)
		}
	})
	mygo.App.SetMenu(a.menu())
	// Open Recent, the Dock and the file manager hand files to Desktop,
	// also the ones it was launched with, before its window opens.
	mygo.App.OnOpenFile(func(path string) {
		mygo.App.WhenReady(func() {
			if a.win == nil {
				a.open()
			}
			a.do(func() { a.openFileFromSystem(path) })
		})
	})
	mygo.App.WhenReady(func() {
		if a.win == nil {
			a.open()
		}
		a.startTray()
		a.startPhone()
		if firstLaunch && a.win != nil && runtime.GOOS == "linux" {
			checks := DoctorChecks()
			title, detail := doctorOnboardingMessage(checks)
			if _, err := mygo.Dialog.Message(mygo.MessageOptions{Parent: a.win, Title: title,
				Message: "Larik Desktop checked its Linux runtime libraries.", Detail: detail,
				Buttons: []string{"Continue"}}); err != nil {
				log.Printf("Desktop doctor onboarding: %v", err)
			}
			if err := saveSettings(); err != nil {
				log.Printf("save Desktop doctor onboarding state: %v", err)
			}
		}
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows && a.win == nil {
			a.open()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		// With the tray, Desktop lives on in it; Quit ends it.
		if runtime.GOOS != "darwin" && !(trayOn() && a.tray != nil) {
			mygo.App.Quit()
		}
	})
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if !a.confirmQuit(e) {
			return
		}
		if !e.SessionEnding && !a.quitting && !a.guardUnsavedEdits("Discard and Quit", e.PreventDefault, mygo.App.Quit) {
			return
		}
		a.saveNow()
		if !a.sidebarWidthDue.IsZero() {
			a.savePreferences()
			a.sidebarWidthDue = time.Time{}
		}
	})
	mygo.App.OnQuit(func() {
		// ssh forwarding would outlive the app; the sessions run on.
		a.quitting = true
		a.closeHosts()
		a.stopTray()
		stopTraceServers()
	})
	appRunning = true
	return mygo.App.Run()
}

// open opens the window, with the tabs the server kept: on the machine
// it showed last while that one is still connected, else on this one.
func (a *App) open() {
	if a.win != nil {
		a.win.Show()
		a.win.Focus()
		return
	}
	h := a.hosts[a.current]
	if !h.ready() {
		h = a.hosts[localMachine]
	}
	if !h.ready() {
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
		a.adoptLocal(client, hello)
		h = a.hosts[localMachine]
	}
	a.client, a.hello, a.current = h.client, h.hello, h.m.ID
	remoteHome = ""
	if h.m.remote() {
		remoteHome = h.hello.Host.Home
	}
	a.reset()
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	}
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
	win := mygo.NewWindow(opts)
	a.win = win
	if !a.restore() {
		dir := homeDir()
		if !h.m.remote() {
			dir, _ = os.Getwd()
		}
		a.newTab(dir)
	}
	a.handOff(h)
	a.jumpPending()
	a.changed()
	closeControl := a.startControl(win)
	a.startPoll(win, h.client)
	a.debugHook()
	win.OnClose(func(e *mygo.CloseEvent) {
		if !a.quitting {
			a.guardUnsavedEdits("Discard and Close", e.PreventDefault, func() { win.Close() })
		}
	})
	win.OnClosed(func() {
		closeControl()
		a.editsDiscardOK = false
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
		// A bump waiting on the window's context would wait for ever.
		a.win, a.ctx, a.bumpDue = nil, nil, false
		a.postMu.Lock()
		a.postTo = nil
		a.postMu.Unlock()
		if !trayOn() || a.tray == nil {
			a.closeHosts()
			return
		}
		// Desktop lives on in the tray, still connected to every machine,
		// watching their sessions.
		a.tabs, a.active, a.quitting = nil, 0, false
		a.badge = 0
		mygo.App.SetBadgeCount(0)
		if runtime.GOOS == "darwin" {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		}
		a.syncTray()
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
	client := a.client
	go func() {
		client.SetLayout(b)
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
	a.paletteOpen, a.hostOpen, a.cheatOpen, a.renaming = false, false, false, nil
	a.saveDue, a.quitting, a.lastSnapshot, a.title = false, false, "", ""
}

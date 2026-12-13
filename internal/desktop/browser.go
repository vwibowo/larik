package desktop

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	browserplugin "larik/internal/desktop/plugins/browser"
)

// savedBrowser is part of the existing layout, not the terminal server's
// session. State can include form text, so it stays in the user's app data.
type savedBrowser = browserplugin.Saved
type savedBrowserTab = browserplugin.SavedTab
type browserPane = browserplugin.State
type browserTab = browserplugin.Tab

func (p *Pane) browserState() *browserPane {
	if p == nil {
		return nil
	}
	b, _ := p.instance.(*browserPane)
	return b
}

func downloadPath(folder, suggested string) (string, error) {
	return browserplugin.DownloadPath(folder, suggested)
}

func releaseDownloadPath(path string) { browserplugin.ReleaseDownloadPath(path) }

func browserDownloadDestination(ask bool, folder, suggested string, choose func(string) (string, error)) (string, bool, error) {
	return browserplugin.DownloadDestination(ask, folder, suggested, choose)
}

func (p *Pane) browserSnapshot() *savedBrowser {
	if p.browserState() == nil {
		return nil
	}
	return p.browserState().Snapshot()
}

func (a *App) startBrowser(p *Pane) { a.startBrowserSaved(p, nil) }

func (a *App) startBrowserSaved(p *Pane, saved *savedBrowser) {
	if p == nil || p.closed || !p.empty {
		return
	}
	b := &browserPane{}
	states := []savedBrowserTab{{Zoom: prefs.BrowserZoom, DownloadFolder: prefs.DownloadFolder}}
	if saved != nil {
		states = saved.Tabs
		if len(states) == 0 {
			states = []savedBrowserTab{{URL: saved.URL, State: saved.State, Zoom: saved.Zoom, DownloadFolder: saved.DownloadFolder}}
		}
		if runtime.GOOS != "darwin" {
			states = []savedBrowserTab{states[min(max(saved.Selected, 0), len(states)-1)]}
		}
	}
	p.empty, p.instance = false, b
	for _, state := range states {
		a.addBrowserTab(p, state, false)
	}
	if saved != nil && runtime.GOOS == "darwin" {
		b.SelectTab(min(max(saved.Selected, 0), len(b.Tabs)-1))
	}
	if b.URL == "" {
		b.AddrFocus = true
	} else {
		a.focusReq = p
	}
	a.changed()
}

func (a *App) addBrowserTab(p *Pane, saved savedBrowserTab, selectNew bool) *browserTab {
	b := p.browserState()
	zoom := saved.Zoom
	if zoom <= 0 {
		zoom = 1
	}
	tab := &browserTab{URL: saved.URL, Address: saved.URL, Zoom: zoom, DownloadFolder: saved.DownloadFolder}
	b.Tabs = append(b.Tabs, tab)
	if len(b.Tabs) == 1 || selectNew {
		b.SelectTab(len(b.Tabs) - 1)
	}
	if a.win == nil || !mygo.WebViewAvailable() {
		tab.ErrorText = "The system webview is unavailable. Install WebKitGTK (Linux) or WebView2 (Windows), then restart Larik."
		return tab
	}
	opts := mygo.WebViewOptions{URL: saved.URL, Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled, SessionState: saved.State}}
	v, err := a.win.NewWebView(opts)
	if err != nil {
		tab.ErrorText = err.Error()
		return tab
	}
	a.bindBrowserView(p, tab, v)
	return tab
}

func (a *App) bindBrowserView(p *Pane, tab *browserTab, v *mygo.WebView) {
	tab.View = v
	page := v.Page()
	page.SetZoomFactor(tab.Zoom)
	a.configureBrowserPage(p, tab, page)
	page.OnWillDownload(func(e *mygo.DownloadEvent) {
		path, canceled, err := browserDownloadDestination(prefs.AskDownloadLocation, tab.DownloadFolder, e.SuggestedName, func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: "Save download", DefaultPath: name})
		})
		if canceled {
			e.PreventDefault()
			return
		}
		if err == nil && path != "" {
			e.Path = path
		} else if err != nil {
			tab.DownloadText = "Download folder unavailable; using Downloads"
			a.win.Invalidate()
		}
	})
	page.OnDidNavigate(func(u string) {
		if p.closed || tab.View == nil {
			return
		}
		tab.URL, tab.ErrorText, tab.ControlRefs = u, "", false
		if !tab.AddrActive {
			tab.Address = u
		}
		a.changed()
		a.win.Invalidate()
	})
	page.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		tab.Title = e.Title
		a.win.Invalidate()
	})
	page.OnDidFailLoad(func(err *mygo.LoadError) {
		tab.ErrorText = err.Description
		a.win.Invalidate()
	})
	page.OnDidFinishLoad(func() { a.win.Invalidate() })
	page.OnDownloadDone(func(d *mygo.Download) {
		releaseDownloadPath(d.Path)
		if p.closed || a.win == nil {
			return
		}
		tab.DownloadPath = ""
		if d.Err != nil {
			tab.DownloadText = "Download failed: " + d.Err.Error()
		} else {
			tab.DownloadText, tab.DownloadPath = "Downloaded "+filepath.Base(d.Path), d.Path
		}
		a.win.Invalidate()
	})
	page.OnClosedByPage(func() {
		a.laterService(func() {
			if p.browserState() != nil && slices.Contains(p.browserState().Tabs, tab) {
				a.closeBrowserTab(p, tab)
			}
		})
	})
}

func (a *App) closeBrowser(p *Pane) {
	if p.browserState() == nil {
		return
	}
	a.closedBrowser = p.browserSnapshot()
}

func (a *App) reopenBrowser() {
	if runtime.GOOS == "darwin" {
		if p := a.focusedBrowser(); p != nil && len(p.browserState().Closed) > 0 {
			b := p.browserState()
			last := len(b.Closed) - 1
			state := b.Closed[last]
			b.Closed = b.Closed[:last]
			a.addBrowserTab(p, state, true)
			a.focusReq = p
			a.changed()
			return
		}
	}
	if a.closedBrowser == nil {
		return
	}
	s := *a.closedBrowser
	a.closedBrowser = nil
	t := a.newTab(a.currentDir())
	a.startBrowserSaved(t.Focus, &s)
}

func (a *App) closeBrowserTab(p *Pane, tab *browserTab) {
	if p == nil || p.browserState() == nil {
		return
	}
	b := p.browserState()
	i := slices.Index(b.Tabs, tab)
	if i < 0 {
		return
	}
	if len(b.Tabs) == 1 {
		a.closePane(p)
		return
	}
	b.Closed = append(b.Closed, tab.Snapshot())
	b.Tabs = slices.Delete(b.Tabs, i, i+1)
	if tab.View != nil {
		tab.View.Destroy()
		tab.View = nil
	}
	selected := b.Selected
	if i < selected {
		selected--
	} else if i == selected {
		selected = min(i, len(b.Tabs)-1)
	}
	b.SelectTab(selected)
	a.focusReq = p
	a.changed()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) selectBrowserTab(p *Pane, i int) {
	if p == nil || p.browserState() == nil || i == p.browserState().Selected {
		return
	}
	p.browserState().SelectTab(i)
	a.focusReq = p
	a.changed()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *App) openBrowserTab(p *Pane) {
	if p == nil || p.browserState() == nil || p.closed {
		return
	}
	tab := a.addBrowserTab(p, savedBrowserTab{Zoom: prefs.BrowserZoom, DownloadFolder: prefs.DownloadFolder}, true)
	tab.AddrFocus = true
	a.changed()
	if a.win != nil {
		a.win.Invalidate()
	}
}

func browserURL(input string) string { return browserplugin.NormalizeURL(input, prefs.SearchEngine) }

func (a *App) browserNavigate(p *Pane) {
	b := p.browserState()
	if b == nil || b.View == nil {
		return
	}
	u := browserURL(b.Address)
	if u == "" {
		b.ErrorText = "Enter a web address or search terms."
		return
	}
	b.ErrorText = ""
	b.AddrActive = false
	if err := b.View.Page().LoadURL(u); err != nil {
		b.ErrorText = err.Error()
		return
	}
	b.URL = u
	b.Address = u
	a.changed()
}

func browserAllowed(u string) bool { return browserplugin.AllowedURL(u) }

func (a *App) configureBrowserPage(p *Pane, tab *browserTab, page *mygo.Page) {
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if browserAllowed(e.URL) {
			return
		}
		e.PreventDefault()
		if e.UserInitiated {
			_ = mygo.Shell.OpenExternal(e.URL)
		}
	})
	page.OnWillDownload(func(*mygo.DownloadEvent) {}) // enables trusted user downloads
	page.OnDownloadDone(func(d *mygo.Download) {
		message := "Downloaded " + filepath.Base(d.Path)
		if d.Err != nil {
			message = "Download failed: " + d.Err.Error()
		}
		mygo.NewNotification(mygo.NotificationOptions{Title: "Larik Browser", Body: message}).Show()
	})
	page.SetPermissionHandler(func(req mygo.PermissionRequest) bool {
		res, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent: a.win, Title: "Website permission",
			Message: req.Origin + " requests " + strings.Join(permissionNames(req.Permissions), ", ") + ".",
			Buttons: []string{"Don't Allow", "Allow"}, DefaultButton: 0, CancelButton: 0,
		})
		return err == nil && res.Button == 1
	})
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if (req.URL != "" && !browserAllowed(req.URL)) || !req.UserInitiated {
			return nil
		}
		return &mygo.WindowOptions{Title: "Larik Browser", Width: max(req.Width, 680), Height: max(req.Height, 500), Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled}}
	})
	if runtime.GOOS == "darwin" && p != nil && tab != nil {
		page.SetWebViewOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WebViewOpenOptions {
			if req.URL != "" && !browserAllowed(req.URL) {
				if req.UserInitiated {
					_ = mygo.Shell.OpenExternal(req.URL)
				}
				return nil
			}
			if !req.UserInitiated {
				origin := tab.URL
				if origin == "" {
					origin = "This site"
				}
				res, err := mygo.Dialog.Message(mygo.MessageOptions{
					Parent: a.win, Title: "Open browser tab?",
					Message: origin + " wants to open a new tab.",
					Buttons: []string{"Don't Allow", "Allow"}, DefaultButton: 0, CancelButton: 0,
				})
				if err != nil || res.Button != 1 {
					return nil
				}
			}
			child := &browserTab{URL: req.URL, Address: req.URL, Zoom: tab.Zoom, DownloadFolder: tab.DownloadFolder, Popup: true}
			return &mygo.WebViewOpenOptions{
				WebView: mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled}},
				Opened: func(v *mygo.WebView) {
					if p.closed || p.browserState() == nil {
						v.Destroy()
						return
					}
					p.browserState().Tabs = append(p.browserState().Tabs, child)
					p.browserState().SelectTab(len(p.browserState().Tabs) - 1)
					a.bindBrowserView(p, child, v)
					a.focusReq = p
					a.changed()
					a.win.Invalidate()
				},
			}
		})
	}
}

func permissionNames(ps []mygo.Permission) []string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = string(p)
	}
	return names
}

func (a *App) browserView(c *ui.Context, k *colors, t *Tab, p *Pane) {
	browserplugin.View(c, browserplugin.ViewOptions{
		State:       p.browserState(),
		Colors:      browserplugin.ViewColors{Hover: k.hover, Attention: k.attention, TextFaint: k.textFaint, TextMuted: k.textMuted, Text: k.text, TabActive: k.tabActive},
		ShouldFocus: func() bool { return a.focusReq == p && a.tab() == t },
		IsFocused:   func() bool { return t.Focus == p },
		ClearFocus:  func() { a.focusReq = nil },
		OnWebFocus:  func() { t.setFocus(p); a.changed() },
		Navigate:    func() { a.browserNavigate(p) },
		Zoom:        a.browserZoom,
		CanNewTab:   prefs.browserOn(),
		SelectTab:   func(i int) { a.selectBrowserTab(p, i) },
		CloseTab:    func(tab *browserTab) { a.closeBrowserTab(p, tab) },
		NewTab:      func() { a.openBrowserTab(p) },
		Later:       func(fn func()) { a.later(c, fn) },
	})
}

func (a *App) browserZoom(delta float64) {
	if p := a.focusedBrowser(); p != nil {
		b := p.browserState()
		if delta == 0 {
			b.Zoom = 1
		} else {
			b.Zoom = min(max(b.Zoom+delta, 0.25), 5)
		}
		if b.View != nil {
			b.View.Page().SetZoomFactor(b.Zoom)
		}
		a.changed()
	}
}

func (a *App) focusedBrowser() *Pane {
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.browserState() != nil {
		return t.Focus
	}
	return nil
}

func (a *App) browserShortcuts(c *ui.Context) {
	p := a.focusedBrowser()
	if p == nil {
		return
	}
	p.browserState().Shortcuts(c, browserplugin.ShortcutOptions{
		ReloadIgnoringCache: prefs.Shortcuts[cmdRenameTab.Title] == "",
		GoBack:              prefs.Shortcuts[cmdFocusLeft.Title] == "",
		GoForward:           prefs.Shortcuts[cmdFocusRight.Title] == "",
		NewTab:              prefs.browserOn() && prefs.Shortcuts[cmdNewTab.Title] == "",
		Bigger:              prefs.Shortcuts[cmdBigger.Title] == "",
		Smaller:             prefs.Shortcuts[cmdSmaller.Title] == "",
		ActualSize:          prefs.Shortcuts[cmdActualSize.Title] == "",
		Reopen:              a.reopenBrowser,
		OpenTab:             a.newBrowserTab,
		ClosePane:           func() { a.closePane(p) },
		Zoom:                a.browserZoom,
		Later:               func(fn func()) { a.later(c, fn) },
	})
}

func (a *App) newBrowserTab() {
	if !prefs.browserOn() {
		return
	}
	if runtime.GOOS == "darwin" {
		if p := a.focusedBrowser(); p != nil {
			a.openBrowserTab(p)
			return
		}
	}
	t := a.newTab(a.currentDir())
	a.startBrowser(t.Focus)
}

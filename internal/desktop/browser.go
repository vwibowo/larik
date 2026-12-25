package desktop

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	browserplugin "larik/internal/desktop/plugins/browser"
	"larik/internal/desktop/rex"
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
		tab.ErrorText = webViewUnavailableText("Browser")
		return tab
	}
	opts := mygo.WebViewOptions{URL: a.pageURL(saved.URL), Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled, SessionState: saved.State}}
	if a.browserProxied() {
		h := a.hosts[a.current]
		if h == nil || h.tunnel == nil || h.tunnel.ProxyPort == 0 {
			tab.ErrorText = "The browser proxy for this machine is unavailable. Reconnect to the machine."
			return tab
		}
		session, err := remoteBrowserSession(h.m.Target)
		if err != nil {
			tab.ErrorText = "Cannot route this Browser pane through " + h.m.Name + ": " + err.Error()
			return tab
		}
		opts.Page.Session = session
	}
	v, err := a.win.NewWebView(opts)
	if err != nil {
		tab.ErrorText = err.Error()
		return tab
	}
	a.bindBrowserView(p, tab, v)
	return tab
}

// browserProxied reports whether Browser panes load through the current
// machine's HTTP proxy: on macOS, while the window shows another machine.
func (a *App) browserProxied() bool { return runtime.GOOS == "darwin" && a.isRemote() }

// pageURL is the address a proxied page loads for u: macOS bypasses the
// proxy for loopback hosts, so those load through aliases the proxy maps
// back to the other machine's loopback. The pane shows u.
func (a *App) pageURL(u string) string {
	if a.browserProxied() {
		return rex.RemoteBrowserURL(u)
	}
	return u
}

// shownURL undoes pageURL for the address bar and saved layout.
func (a *App) shownURL(u string) string {
	if a.browserProxied() {
		return rex.LocalBrowserURL(u)
	}
	return u
}

// remoteBrowserSession is the persistent session of target's Browser
// panes, proxied through target's HTTP proxy front, whose port lasts the
// run: MyGo fixes a session's proxy when it is made.
func remoteBrowserSession(target string) (*mygo.Session, error) {
	port, err := rex.BrowserProxyPort(target)
	if err != nil {
		return nil, err
	}
	return mygo.NewSessionWithOptions(mygo.SessionOptions{
		Name:  remoteBrowserSessionName(target),
		Proxy: &mygo.SessionProxyConfig{HTTPProxy: "http://127.0.0.1:" + strconv.Itoa(port)},
	})
}

func remoteBrowserSessionName(target string) string {
	return fmt.Sprintf("larik-remote-%x", sha256.Sum256([]byte(target)))
}

func webViewUnavailableText(feature string) string {
	switch runtime.GOOS {
	case "linux":
		return feature + " needs the WebKitGTK 4.1 API (libwebkit2gtk-4.1.so.0; 4.0 is also supported). On Arch/Omarchy, install it with: sudo pacman -S webkit2gtk-4.1. WebKitGTK 6.0 does not provide this library. Restart Larik after installing."
	case "windows":
		return feature + " needs the Microsoft Edge WebView2 Runtime. Install it, then restart Larik."
	default:
		return "The system webview is unavailable. Restart Larik."
	}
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
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			a.win.Invalidate()
		}
	})
	page.OnDidNavigate(func(u string) {
		if p.closed || tab.View == nil {
			return
		}
		u = a.shownURL(u)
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
		if browserLoadCanceled(err) {
			return
		}
		tab.ErrorText = fmt.Sprintf("%s (error %d)", err.Description, err.Code)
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
}

// reopenBrowserPage reopens the page tab closed last in the focused
// Browser pane, where Browser panes have page tabs (macOS), and reports
// whether there was one.
func (a *App) reopenBrowserPage() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	p := a.focusedBrowser()
	if p == nil || len(p.browserState().Closed) == 0 {
		return false
	}
	b := p.browserState()
	last := len(b.Closed) - 1
	state := b.Closed[last]
	b.Closed = b.Closed[:last]
	a.addBrowserTab(p, state, true)
	a.focusReq = p
	a.changed()
	return true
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
		a.closePane(p, closeUser)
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
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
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
	if err := b.View.Page().LoadURL(a.pageURL(u)); err != nil {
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
			// A link or redirect to the other machine's loopback goes
			// through its alias instead of reaching this Mac.
			if alias := a.pageURL(e.URL); alias != e.URL {
				e.PreventDefault()
				a.onMain(func() {
					if !p.closed && tab.View != nil {
						_ = tab.View.Page().LoadURL(alias)
					}
				})
			}
			return
		}
		e.PreventDefault()
		if e.UserInitiated {
			_ = mygo.Shell.OpenExternal(e.URL)
		}
	})
	page.OnWillDownload(func(*mygo.DownloadEvent) {}) // enables trusted user downloads
	page.OnContextMenu(func(e *mygo.ContextMenuEvent) {
		// Both link items load the link here, in the pane: the web view's
		// own would open a native window or do nothing in this page.
		if e.LinkURL == "" || !browserAllowed(e.LinkURL) {
			return
		}
		link := e.LinkURL
		if item := e.Menu.ItemByID(mygo.ContextMenuOpenLink); item != nil {
			item.Click = func(*mygo.MenuItem, *mygo.Window) {
				a.onMain(func() {
					if !p.closed && tab.View != nil {
						_ = tab.View.Page().LoadURL(a.pageURL(link))
					}
				})
			}
		}
		if item := e.Menu.ItemByID(mygo.ContextMenuOpenLinkInNewWindow); item != nil {
			if runtime.GOOS == "darwin" {
				item.SetLabel("Open Link in New Tab")
			}
			item.Click = func(*mygo.MenuItem, *mygo.Window) {
				a.onMain(func() { a.openBrowserLink(p, tab, link) })
			}
		}
	})
	page.OnRenderProcessGone(func(reason string) {
		// A crashed page stays blank until it loads again.
		tab.ErrorText = "The page stopped working (" + reason + "). Reloading it."
		a.onMain(func() {
			if !p.closed && tab.View != nil {
				tab.View.Page().Reload()
			}
		})
		if a.win != nil {
			// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
			a.win.Invalidate()
		}
	})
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
		if req.URL != "" {
			// A link to a new window opens as a page tab on macOS and in
			// this page elsewhere: a separate native window has none of
			// this page's navigation, download and permission handling.
			a.onMain(func() { a.openBrowserLink(p, tab, req.URL) })
			return nil
		}
		opts := &mygo.WindowOptions{Title: "Larik Browser", Width: max(req.Width, 680), Height: max(req.Height, 500), Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled}}
		if a.browserProxied() {
			// Keep pages a remote page opens on the same proxied session.
			session, err := remoteBrowserSession(a.currentMachine().Target)
			if err != nil {
				return nil
			}
			opts.Page.Session = session
		}
		return opts
	})
}

// browserLoadCanceled reports a load that something else interrupted, as
// another link clicked or Stop: the page is fine, so no error shows.
func browserLoadCanceled(err *mygo.LoadError) bool {
	return err.Code == -999 || strings.Contains(strings.ToLower(err.Description), "cancel")
}

// openBrowserLink opens a link that asked for a new window: in a new page
// tab where Browser panes have them (macOS), otherwise in the page itself.
func (a *App) openBrowserLink(p *Pane, from *browserTab, u string) {
	b := p.browserState()
	if p.closed || b == nil {
		return
	}
	if runtime.GOOS == "darwin" {
		a.addBrowserTab(p, savedBrowserTab{URL: a.shownURL(u), Zoom: from.Zoom, DownloadFolder: from.DownloadFolder}, true)
		a.focusReq = p
		a.changed()
	} else if from.View != nil {
		_ = from.View.Page().LoadURL(a.pageURL(u))
	}
	if a.win != nil {
		// TODO(mygo 1.0): w.Invalidate() only repaints in 1.0, and runs no view again: keep what the view shows in signals, and set them (from a goroutine, in c.Post or w.Update)
		a.win.Invalidate()
	}
}

func permissionNames(ps []mygo.Permission) []string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = string(p)
	}
	return names
}

func (a *App) browserView(k *colors, t *Tab, p *Pane) {
	browserplugin.View(browserplugin.ViewOptions{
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
		Later:       func(fn func()) { a.later(fn) },
		ShownURL:    a.shownURL,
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

// browserShortcuts registers the Browser's window shortcuts once, for the
// Browser pane focused as they are pressed.
func (a *App) browserShortcuts() {
	browserplugin.Shortcuts(a.revision(), func() (*browserPane, browserplugin.ShortcutOptions) {
		p := a.focusedBrowser()
		if p == nil || a.paletteOpen || a.cheatOpen {
			return nil, browserplugin.ShortcutOptions{}
		}
		return p.browserState(), browserplugin.ShortcutOptions{
			ReloadIgnoringCache: prefs.Shortcuts[cmdRenameTab.Title] == "",
			GoBack:              prefs.Shortcuts[cmdFocusLeft.Title] == "",
			GoForward:           prefs.Shortcuts[cmdFocusRight.Title] == "",
			NewTab:              prefs.browserOn() && prefs.Shortcuts[cmdNewTab.Title] == "",
			Bigger:              prefs.Shortcuts[cmdBigger.Title] == "",
			Smaller:             prefs.Shortcuts[cmdSmaller.Title] == "",
			ActualSize:          prefs.Shortcuts[cmdActualSize.Title] == "",
			Reopen:              a.reopenClosed,
			OpenTab:             a.newBrowserTab,
			ClosePane:           func() { a.closePane(p, closeUser) },
			Zoom:                a.browserZoom,
			Later:               func(fn func()) { a.later(fn) },
		}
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

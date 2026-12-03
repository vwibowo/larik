package rexapp

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// savedBrowser is part of the existing layout, not the terminal server's
// session. State can include form text, so it stays in the user's app data.
type savedBrowser struct {
	URL            string  `json:"url,omitempty"`
	State          []byte  `json:"state,omitempty"`
	Zoom           float64 `json:"zoom,omitempty"`
	DownloadFolder string  `json:"downloadFolder,omitempty"`
}

type browserPane struct {
	view           *mygo.WebView
	controlRefs    bool // element refs are valid only after a control snapshot
	url            string
	address        string
	title          string
	find           string
	findOpen       bool
	findFocus      bool
	findResult     mygo.FindResult
	addrFocus      bool
	addrActive     bool
	zoom           float64
	downloadFolder string
	errorText      string
	downloadText   string
	downloadPath   string
}

// downloadPath avoids MyGo's replacement behavior for a custom destination.
// An empty folder leaves MyGo's numbered system Downloads path untouched.
var downloadNames = struct {
	sync.Mutex
	active map[string]bool
}{active: map[string]bool{}}

func downloadPath(folder, suggested string) (string, error) {
	if folder == "" {
		return "", nil
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", folder)
	}
	name := filepath.Base(filepath.Clean("/" + strings.ReplaceAll(suggested, `\`, "/")))
	if name == "/" || name == "." || name == "" {
		name = "download"
	}
	path := filepath.Join(folder, name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	downloadNames.Lock()
	defer downloadNames.Unlock()
	for i := 1; ; i++ {
		candidate := path
		if i > 1 {
			candidate = filepath.Join(folder, base+" ("+strconv.Itoa(i)+")"+ext)
		}
		if downloadNames.active[candidate] {
			continue
		}
		if _, err := os.Lstat(candidate); os.IsNotExist(err) {
			downloadNames.active[candidate] = true
			return candidate, nil
		} else if err != nil {
			return "", err
		}
	}
}

func releaseDownloadPath(path string) {
	downloadNames.Lock()
	delete(downloadNames.active, path)
	downloadNames.Unlock()
}

func (p *Pane) browserSnapshot() *savedBrowser {
	if p.browser == nil {
		return nil
	}
	b := p.browser
	s := &savedBrowser{URL: b.url, Zoom: b.zoom, DownloadFolder: b.downloadFolder}
	if b.view != nil {
		if u := b.view.Page().URL(); u != "" {
			s.URL = u
		}
		if state, err := b.view.Page().SessionState(); err == nil {
			s.State = state
		}
	}
	return s
}

func (a *App) startBrowser(p *Pane) { a.startBrowserSaved(p, nil) }

func (a *App) startBrowserSaved(p *Pane, saved *savedBrowser) {
	if p == nil || p.closed || !p.empty {
		return
	}
	b := &browserPane{zoom: prefs.BrowserZoom, downloadFolder: prefs.DownloadFolder}
	if saved != nil {
		b.zoom = 1 // older layouts without zoom retain their original 100% value
		b.downloadFolder = saved.DownloadFolder
		b.url, b.address = saved.URL, saved.URL
		if saved.Zoom > 0 {
			b.zoom = saved.Zoom
		}
	}
	p.empty, p.browser = false, b
	if a.win == nil || !mygo.WebViewAvailable() {
		b.errorText = "The system webview is unavailable. Install WebKitGTK (Linux) or WebView2 (Windows), then restart Larik."
	} else {
		opts := mygo.WebViewOptions{URL: b.url, Page: mygo.PageOptions{Untrusted: true, DevTools: mygo.DevToolsEnabled}}
		if saved != nil {
			opts.Page.SessionState = saved.State
		}
		v, err := a.win.NewWebView(opts)
		if err != nil {
			b.errorText = err.Error()
		} else {
			b.view = v
			page := v.Page()
			page.SetZoomFactor(b.zoom)
			a.configureBrowserPage(page)
			page.OnWillDownload(func(e *mygo.DownloadEvent) {
				if path, err := downloadPath(b.downloadFolder, e.SuggestedName); err == nil && path != "" {
					e.Path = path
				} else if err != nil {
					b.downloadText = "Download folder unavailable; using Downloads"
					a.win.Invalidate()
				}
			})
			page.OnDidNavigate(func(u string) {
				if p.closed {
					return
				}
				b.url, b.errorText, b.controlRefs = u, "", false
				if !b.addrActive {
					b.address = u
				}
				a.changed()
				a.win.Invalidate()
			})
			page.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
				b.title = e.Title
				a.win.Invalidate()
			})
			page.OnDidFailLoad(func(err *mygo.LoadError) {
				b.errorText = err.Description
				a.win.Invalidate()
			})
			page.OnDidFinishLoad(func() { a.win.Invalidate() })
			page.OnDownloadDone(func(d *mygo.Download) {
				releaseDownloadPath(d.Path)
				if p.closed || a.win == nil {
					return
				}
				b.downloadPath = ""
				if d.Err != nil {
					b.downloadText = "Download failed: " + d.Err.Error()
				} else {
					b.downloadText, b.downloadPath = "Downloaded "+filepath.Base(d.Path), d.Path
				}
				a.win.Invalidate()
			})
		}
	}
	if saved == nil || saved.URL == "" {
		b.addrFocus = true
	} else {
		a.focusReq = p
	}
	a.changed()
}

func (a *App) closeBrowser(p *Pane) {
	if p.browser == nil {
		return
	}
	a.closedBrowser = p.browserSnapshot()
	if p.browser.view != nil {
		p.browser.view.Destroy()
		p.browser.view = nil
	}
}

func (a *App) reopenBrowser() {
	if a.closedBrowser == nil {
		return
	}
	s := *a.closedBrowser
	t := a.newTab(a.currentDir())
	a.startBrowserSaved(t.Focus, &s)
}

func browserURL(input string) string {
	input = strings.TrimSpace(input)
	if input == "" {
		return ""
	}
	if strings.Contains(input, "://") || input == "about:blank" {
		u, err := url.Parse(input)
		if err != nil {
			return ""
		}
		if u.Scheme == "http" || u.Scheme == "https" || u.Scheme == "file" || input == "about:blank" {
			return input
		}
		return ""
	}
	if !strings.ContainsAny(input, " \t\r\n") && (strings.Contains(input, ".") || strings.HasPrefix(input, "localhost") || strings.Contains(input, ":")) {
		scheme := "https://"
		if strings.HasPrefix(input, "localhost") || strings.HasPrefix(input, "127.") || strings.HasPrefix(input, "[::1]") {
			scheme = "http://"
		}
		return scheme + input
	}
	return "https://duckduckgo.com/?q=" + url.QueryEscape(input)
}

func (a *App) browserNavigate(p *Pane) {
	b := p.browser
	if b == nil || b.view == nil {
		return
	}
	u := browserURL(b.address)
	if u == "" {
		b.errorText = "Enter a web address or search terms."
		return
	}
	b.errorText = ""
	b.addrActive = false
	if err := b.view.Page().LoadURL(u); err != nil {
		b.errorText = err.Error()
		return
	}
	b.url = u
	b.address = u
	a.changed()
}

func browserAllowed(u string) bool {
	p, err := url.Parse(u)
	if err != nil {
		return false
	}
	return p.Scheme == "http" || p.Scheme == "https" || p.Scheme == "file" || p.Scheme == "blob" || p.Scheme == "data" || u == "about:blank"
}

func (a *App) configureBrowserPage(page *mygo.Page) {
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
}

func permissionNames(ps []mygo.Permission) []string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = string(p)
	}
	return names
}

func (a *App) browserView(c *ui.Context, k *colors, t *Tab, p *Pane) {
	b := p.browser
	var addressInput, findInput ui.Element
	if a.focusReq == p && a.tab() == t && (b.url == "" || b.view == nil) {
		b.addrFocus = true
	}
	// Hiding a focused system webview for one frame returns the native
	// keyboard to the UI surface on macOS, Linux and Windows. A UI Focus
	// request alone changes virtual focus but leaves the webview as the
	// platform's first responder.
	takeFocus := b.addrFocus || (b.findOpen && b.findFocus)
	page := (*mygo.Page)(nil)
	if b.view != nil {
		page = b.view.Page()
	}
	ui.Column(c).Fill().MinWidth(0).MinHeight(0).Children(func() {
		ui.Row(c).Height(39).Padding(3, 5).Gap(4).AlignItems(ui.Center).Children(func() {
			if browserButton(c, k, "‹", "Back", page == nil || !page.CanGoBack()).Clicked() {
				page.GoBack()
			}
			if browserButton(c, k, "›", "Forward", page == nil || !page.CanGoForward()).Clicked() {
				page.GoForward()
			}
			glyph := "↻"
			if page != nil && page.IsLoading() {
				glyph = "×"
			}
			if browserButton(c, k, glyph, "Reload or Stop", page == nil).Clicked() {
				if page.IsLoading() {
					page.Stop()
				} else {
					page.Reload()
				}
			}
			in := ui.TextInput(c, &b.address).Grow(1).MinWidth(0).Height(28).FontSize(12.5).Placeholder("Search or enter address").
				Padding(4, 9).Radius(6).Background(k.hover)
			addressInput = in
			b.addrActive = in.Focused()
			if in.Submitted() {
				a.browserNavigate(p)
				if page != nil {
					b.view.Focus()
				}
			}
			if browserButton(c, k, "⌕", "Find in page", page == nil).Clicked() {
				b.findOpen, b.findFocus = true, true
			}
			if page != nil {
				browserButton(c, k, "⋯", "Browser actions", false).PopoverMenuButton(func(m *ui.Menu) {
					if m.Item("Print…").Chosen() {
						page.Print()
					}
					if m.Item("Zoom In").Chosen() {
						a.browserZoom(0.1)
					}
					if m.Item("Zoom Out").Chosen() {
						a.browserZoom(-0.1)
					}
					if m.Item("Actual Size").Chosen() {
						a.browserZoom(0)
					}
					m.Separator()
					if m.Item("Developer Tools").Chosen() {
						page.OpenDevTools()
					}
				})
			}
		})
		if b.findOpen {
			ui.Row(c).Height(35).Padding(2, 8).Gap(5).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c, &b.find).Grow(1).MinWidth(0).Height(27).FontSize(12).Placeholder("Find in page")
				findInput = in
				if in.Changed() {
					b.findPage(false, false)
				}
				if in.Shortcut(ui.Shift, ui.KeyEnter) {
					b.findPage(true, true)
				}
				if in.Submitted() {
					b.findPage(true, false)
				}
				if in.Shortcut(0, ui.KeyEscape) {
					b.closeFind()
				}
				ui.Text(c, fmt.Sprintf("%d/%d", b.findResult.Active, b.findResult.Matches)).FontSize(11).TextColor(k.textFaint)
				if browserButton(c, k, "↑", "Previous match", false).Clicked() {
					b.findPage(true, true)
				}
				if browserButton(c, k, "↓", "Next match", false).Clicked() {
					b.findPage(true, false)
				}
				if browserButton(c, k, "×", "Close find", false).Clicked() {
					b.closeFind()
				}
			})
		}
		if b.errorText != "" && b.view != nil {
			ui.Text(c, b.errorText).FontSize(12).TextColor(k.attention).Padding(5, 10)
		}
		if b.downloadText != "" {
			ui.Row(c).Height(29).Padding(2, 9).Gap(7).AlignItems(ui.Center).Children(func() {
				ui.Text(c, b.downloadText).Grow(1).MinWidth(0).FontSize(11).TextColor(k.textMuted).SingleLine().Ellipsis("…")
				if b.downloadPath != "" && browserButton(c, k, "↗", "Show downloaded file", false).Clicked() {
					mygo.Shell.ShowItemInFolder(b.downloadPath)
				}
				if browserButton(c, k, "×", "Dismiss download status", false).Clicked() {
					b.downloadText = ""
					b.downloadPath = ""
				}
			})
		}
		if b.view == nil {
			ui.Text(c, b.errorText).Grow(1).Padding(20).TextColor(k.textMuted)
		} else if b.url == "" {
			ui.Column(c).Grow(1).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "Browser").FontSize(18).FontWeight(650).TextColor(k.text)
				ui.Text(c, "Enter an address or search above").FontSize(12).TextColor(k.textFaint)
			})
		} else if takeFocus {
			ui.Box(c).Grow(1)
		} else {
			web := ui.WebView(c, b.view).Grow(1).MinHeight(0)
			if a.focusReq == p && a.tab() == t {
				b.view.Focus()
				a.focusReq = nil
			}
			if web.Focused() && t.Focus != p {
				t.setFocus(p)
				a.changed()
			}
		}
	})
	if b.addrFocus {
		addressInput.Focus()
		addressInput.SetTextSelection(0, utf8.RuneCountInString(b.address))
		b.addrFocus = false
		if a.focusReq == p {
			a.focusReq = nil
		}
		c.Invalidate()
	} else if b.findFocus && b.findOpen {
		findInput.Focus()
		findInput.SetTextSelection(0, utf8.RuneCountInString(b.find))
		b.findFocus = false
		if a.focusReq == p {
			a.focusReq = nil
		}
		c.Invalidate()
	}
}

func browserButton(c *ui.Context, k *colors, glyph, label string, disabled bool) ui.Element {
	e := ui.ButtonBase(c).Size(27, 27).Radius(6).Role(ui.RoleButton).Label(label).Disabled(disabled)
	if !disabled {
		e.Cursor(ui.CursorPointer)
		if e.Hovered() {
			e.Background(k.hover)
		}
	}
	e.Children(func() { ui.Text(c, glyph).FontSize(18).TextColor(k.textMuted).TextAlign(ui.Center).FillWidth() })
	return e
}

func (b *browserPane) findPage(next, backward bool) {
	if b.view == nil || b.find == "" {
		b.findResult = mygo.FindResult{}
		return
	}
	if r, err := b.view.Page().FindInPage(b.find, mygo.FindOptions{FindNext: next, Backward: backward}); err == nil {
		b.findResult = r
	}
}

func (b *browserPane) closeFind() {
	b.findOpen = false
	if b.view != nil {
		b.view.Page().StopFindInPage()
		b.view.Focus()
	}
}

func (a *App) browserZoom(delta float64) {
	if p := a.focusedBrowser(); p != nil {
		b := p.browser
		if delta == 0 {
			b.zoom = 1
		} else {
			b.zoom = min(max(b.zoom+delta, 0.25), 5)
		}
		if b.view != nil {
			b.view.Page().SetZoomFactor(b.zoom)
		}
		a.changed()
	}
}

func (a *App) focusedBrowser() *Pane {
	if t := a.tab(); t != nil && t.Focus != nil && t.Focus.browser != nil {
		return t.Focus
	}
	return nil
}

func (a *App) browserShortcuts(c *ui.Context) {
	p := a.focusedBrowser()
	if p == nil || p.browser.view == nil {
		return
	}
	b, page := p.browser, p.browser.view.Page()
	cmd := ui.Cmd
	if c.Shortcut(cmd, ui.KeyL) {
		b.addrFocus = true
	}
	if c.Shortcut(cmd, ui.KeyR) {
		page.Reload()
	}
	if c.Shortcut(0, ui.KeyEscape) && page.IsLoading() {
		page.Stop()
	}
	if c.Shortcut(cmd|ui.Shift, ui.KeyR) {
		page.ReloadIgnoringCache()
	}
	if c.Shortcut(cmd, ui.KeyF) {
		b.findOpen, b.findFocus = true, true
	}
	if c.Shortcut(cmd|ui.Shift, ui.KeyT) {
		a.later(c, a.reopenBrowser)
	}
	if c.Shortcut(cmd|ui.Alt, ui.KeyI) || c.Shortcut(cmd|ui.Shift, ui.KeyI) {
		page.OpenDevTools()
	}
	if runtime.GOOS == "darwin" {
		if c.Shortcut(cmd, ui.KeyBracketLeft) {
			page.GoBack()
		}
		if c.Shortcut(cmd, ui.KeyBracketRight) {
			page.GoForward()
		}
	} else {
		if c.Shortcut(ui.Alt, ui.KeyLeft) {
			page.GoBack()
		}
		if c.Shortcut(ui.Alt, ui.KeyRight) {
			page.GoForward()
		}
	}
	if runtime.GOOS == "windows" {
		if c.Shortcut(cmd, ui.KeyT) {
			a.later(c, func() { a.newBrowserTab() })
		}
		if c.Shortcut(cmd, ui.KeyW) {
			a.later(c, func() { a.closePane(p) })
		}
		if c.Shortcut(cmd, ui.KeyP) {
			page.Print()
		}
		if c.Shortcut(cmd, ui.KeyEqual) {
			a.browserZoom(0.1)
		}
		if c.Shortcut(cmd, ui.KeyMinus) {
			a.browserZoom(-0.1)
		}
		if c.Shortcut(cmd, ui.Key0) {
			a.browserZoom(0)
		}
	}
}

func (a *App) newBrowserTab() {
	t := a.newTab(a.currentDir())
	a.startBrowser(t.Focus)
}

package desktop

import (
	"errors"
	"time"

	"github.com/egoist/mygo"
	browserplugin "larik/internal/desktop/plugins/browser"
)

func (a *App) handleControlBrowser(request controlRequest, win *mygo.Window) controlResponse {
	type target struct {
		page  *mygo.Page
		pane  *Pane
		tab   *browserTab
		refs  bool
		token string
		err   error
	}
	done := make(chan target, 1)
	win.Update(func() {
		item := target{}
		item.token, item.err = a.authorizeControl(request)
		if item.err == nil {
			item.pane, item.err = a.controlPane(request.Pane)
			if item.err == nil {
				if item.pane.browserState() == nil || item.pane.browserState().View == nil {
					item.err = errors.New("browser pane is unavailable")
				} else {
					item.page = item.pane.browserState().View.Page()
					item.tab = item.pane.browserState().Current
					item.refs = item.tab.ControlRefs
					if request.Op == "browser.navigate" {
						item.tab.ControlRefs = false
					}
				}
			}
		}
		done <- item
	})
	var item target
	select {
	case item = <-done:
	case <-time.After(5 * time.Minute):
		return controlResponse{Error: "Larik Desktop window is not responding"}
	}
	if item.err != nil {
		return controlError(item.err)
	}
	if (request.Op == "browser.click" || request.Op == "browser.type") && !item.refs {
		return controlResponse{Error: "take a fresh browser snapshot before using element refs"}
	}
	response := controlBrowserPage(item.page, request)
	if request.Op == "browser.snapshot" && response.Error == "" {
		win.Update(func() {
			if !item.pane.closed && item.pane.browserState() != nil && item.pane.browserState().Current == item.tab && item.tab.View != nil && item.tab.View.Page() == item.page {
				item.tab.ControlRefs = true
			}
		})
	}
	if request.Op == "browser.navigate" && response.Error == "" {
		win.Update(func() {
			if !item.pane.closed && item.pane.browserState() != nil && item.tab.View != nil {
				item.tab.URL, item.tab.Address = browserURL(request.URL), browserURL(request.URL)
				a.changed()
			}
		})
	}
	response.Token = item.token
	return response
}

func controlBrowserPage(page *mygo.Page, request controlRequest) controlResponse {
	result := browserplugin.ControlPage(page, browserplugin.ControlRequest{Op: request.Op, URL: request.URL, Ref: request.Ref, Text: request.Text, Enter: request.Enter, SearchEngine: prefs.SearchEngine})
	return controlResponse{Error: result.Error, Data: result.Data}
}

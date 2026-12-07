package rexapp

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

const browserSnapshotScript = `return (function() {
  const nodes = Array.from(document.querySelectorAll('a,button,input,textarea,select,[role="button"],[contenteditable="true"]')).slice(0,200);
  window.__larikAgentRefs = Object.create(null);
  window.__larikAgentRefsURL = location.href;
  const elements = nodes.map((node, index) => {
    const ref = 'e' + (index + 1);
    window.__larikAgentRefs[ref] = node;
    return {ref, tag: node.tagName.toLowerCase(), role: node.getAttribute('role') || '',
      text: (node.innerText || node.value || node.getAttribute('aria-label') || '').slice(0,300),
      href: node.getAttribute('href') || ''};
  });
  return {url: location.href, title: document.title, text: (document.body?.innerText || '').slice(0,20000), elements};
})()`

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
				if item.pane.browser == nil || item.pane.browser.view == nil {
					item.err = errors.New("browser pane is unavailable")
				} else {
					item.page = item.pane.browser.view.Page()
					item.tab = item.pane.browser.browserTab
					item.refs = item.tab.controlRefs
					if request.Op == "browser.navigate" {
						item.tab.controlRefs = false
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
			if !item.pane.closed && item.pane.browser != nil && item.pane.browser.browserTab == item.tab && item.tab.view != nil && item.tab.view.Page() == item.page {
				item.tab.controlRefs = true
			}
		})
	}
	if request.Op == "browser.navigate" && response.Error == "" {
		win.Update(func() {
			if !item.pane.closed && item.pane.browser != nil && item.tab.view != nil {
				item.tab.url, item.tab.address = browserURL(request.URL), browserURL(request.URL)
				a.changed()
			}
		})
	}
	response.Token = item.token
	return response
}

func controlBrowserPage(page *mygo.Page, request controlRequest) controlResponse {
	switch request.Op {
	case "browser.navigate":
		url := browserURL(request.URL)
		if url == "" || !browserAllowed(url) {
			return controlResponse{Error: "invalid browser URL"}
		}
		if err := page.LoadURL(url); err != nil {
			return controlError(err)
		}
		return controlResponse{Data: map[string]string{"url": url}}
	case "browser.snapshot":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := page.EvalContext(ctx, browserSnapshotScript)
		if err != nil {
			return controlError(err)
		}
		return controlResponse{Data: result}
	case "browser.click", "browser.type":
		if !strings.HasPrefix(request.Ref, "e") || len(request.Ref) > 6 {
			return controlResponse{Error: "element ref must come from a fresh browser snapshot"}
		}
		var script string
		if request.Op == "browser.click" {
			script = `return (function(){if(window.__larikAgentRefsURL!==location.href)return {error:'stale element ref'};const e=window.__larikAgentRefs?.[` + marshalJS(request.Ref) + `];if(!e||!e.isConnected)return {error:'stale element ref'};e.click();return {clicked:true}})()`
		} else {
			if len(request.Text) > 64<<10 {
				return controlResponse{Error: "browser input exceeds 64 KiB"}
			}
			script = `return (function(){if(window.__larikAgentRefsURL!==location.href)return {error:'stale element ref'};const e=window.__larikAgentRefs?.[` + marshalJS(request.Ref) + `];if(!e||!e.isConnected)return {error:'stale element ref'};e.focus();if(!('value' in e)&&!e.isContentEditable)return {error:'element is not editable'};if('value' in e)e.value=` + marshalJS(request.Text) + `;else e.textContent=` + marshalJS(request.Text) + `;e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));` + browserSubmitJS(request.Enter) + `return {typed:true}})()`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := page.EvalContext(ctx, script)
		if err != nil {
			return controlError(err)
		}
		if m, ok := result.(map[string]any); ok {
			if message, ok := m["error"].(string); ok {
				return controlError(errors.New(message))
			}
		}
		return controlResponse{Data: result}
	default:
		return controlResponse{Error: "unknown browser operation"}
	}
}

func browserSubmitJS(enter bool) string {
	if enter {
		return `if(e.form)e.form.requestSubmit();else e.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));`
	}
	return ""
}

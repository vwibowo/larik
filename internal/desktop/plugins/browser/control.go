package browser

import (
	"context"
	"encoding/json"
	"github.com/egoist/mygo"
	"strings"
	"time"
)

type ControlRequest struct {
	Op, URL, Ref, Text, SearchEngine string
	Enter                            bool
}

type Response struct {
	Error string
	Data  any
}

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

func ControlPage(page *mygo.Page, request ControlRequest) Response {
	switch request.Op {
	case "browser.navigate":
		url := NormalizeURL(request.URL, request.SearchEngine)
		if url == "" || !AllowedURL(url) {
			return Response{Error: "invalid browser URL"}
		}
		if err := page.LoadURL(url); err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Data: map[string]string{"url": url}}
	case "browser.snapshot":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := page.EvalContext(ctx, browserSnapshotScript)
		if err != nil {
			return Response{Error: err.Error()}
		}
		return Response{Data: result}
	case "browser.click", "browser.type":
		if !strings.HasPrefix(request.Ref, "e") || len(request.Ref) > 6 {
			return Response{Error: "element ref must come from a fresh browser snapshot"}
		}
		var script string
		if request.Op == "browser.click" {
			script = `return (function(){if(window.__larikAgentRefsURL!==location.href)return {error:'stale element ref'};const e=window.__larikAgentRefs?.[` + marshalJS(request.Ref) + `];if(!e||!e.isConnected)return {error:'stale element ref'};e.click();return {clicked:true}})()`
		} else {
			if len(request.Text) > 64<<10 {
				return Response{Error: "browser input exceeds 64 KiB"}
			}
			script = `return (function(){if(window.__larikAgentRefsURL!==location.href)return {error:'stale element ref'};const e=window.__larikAgentRefs?.[` + marshalJS(request.Ref) + `];if(!e||!e.isConnected)return {error:'stale element ref'};e.focus();if(!('value' in e)&&!e.isContentEditable)return {error:'element is not editable'};if('value' in e)e.value=` + marshalJS(request.Text) + `;else e.textContent=` + marshalJS(request.Text) + `;e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));` + browserSubmitJS(request.Enter) + `return {typed:true}})()`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, err := page.EvalContext(ctx, script)
		if err != nil {
			return Response{Error: err.Error()}
		}
		if m, ok := result.(map[string]any); ok {
			if message, ok := m["error"].(string); ok {
				return Response{Error: message}
			}
		}
		return Response{Data: result}
	default:
		return Response{Error: "unknown browser operation"}
	}
}

func browserSubmitJS(enter bool) string {
	if enter {
		return `if(e.form)e.form.requestSubmit();else e.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true}));`
	}
	return ""
}

func marshalJS(value string) string { b, _ := json.Marshal(value); return string(b) }

//go:build !js

package e2e

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestEmbeddedWebViewHTTPRedirects(t *testing.T) {
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "<title>Redirected</title><body>final %s</body>", r.URL.Query().Get("code"))
	}))
	defer final.Close()
	var redirects *httptest.Server
	redirects = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/loop" {
			http.Redirect(w, r, redirects.URL+"/loop", http.StatusFound)
			return
		}
		var code int
		fmt.Sscanf(r.URL.Query().Get("code"), "%d", &code)
		http.Redirect(w, r, final.URL+"/final?code="+r.URL.Query().Get("code"), code)
	}))
	defer redirects.Close()

	var view *mygo.WebView
	w := newWindow(t, mygo.WindowOptions{Title: "Redirects", Width: 420, Height: 300, Content: ui.View(func(c *ui.Context) {
		if view != nil {
			ui.WebView(c, view).Fill()
		}
	})})
	var err error
	view, err = w.NewWebView(mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}})
	if err != nil {
		t.Fatal(err)
	}
	w.Invalidate()
	view.Page().OnWillNavigate(func(e *mygo.NavigateEvent) {
		if e.URL == "" {
			e.PreventDefault()
		}
	})
	for _, code := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			if err := view.Page().LoadURL(fmt.Sprintf("%s/start?code=%d", redirects.URL, code)); err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("%s/final?code=%d", final.URL, code)
			waitForPage(t, view.Page(), fmt.Sprintf("location.href === %q && document.body.textContent.includes(%q)", want, fmt.Sprintf("final %d", code)))
			if got := view.Page().URL(); got != want {
				t.Errorf("committed URL = %q, want %q", got, want)
			}
		})
	}
	failed := make(chan *mygo.LoadError, 1)
	view.Page().OnDidFailLoad(func(err *mygo.LoadError) { failed <- err })
	if err := view.Page().LoadURL(redirects.URL + "/loop"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-failed:
		if err.Description == "" {
			t.Error("redirect loop failed without a useful error")
		}
	case <-time.After(8 * time.Second):
		t.Error("redirect loop did not report a load failure")
	}
}

func TestEmbeddedWebViewPopupOpenerAndClose(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("embedded popup opener is implemented on macOS")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/child" {
			fmt.Fprint(w, `<script>window.opener.postMessage('child-ready', '*')</script><body>child</body>`)
			return
		}
		fmt.Fprint(w, `<script>addEventListener('message', e => window.childMessage = e.data)</script><a href="/child" target="_blank" rel="opener" id="open">Open</a>`)
	}))
	defer server.Close()
	var shown *mygo.WebView
	var child atomic.Pointer[mygo.WebView]
	var requested atomic.Value
	w := newWindow(t, mygo.WindowOptions{Title: "Popup", Width: 420, Height: 300, Content: ui.View(func(c *ui.Context) {
		if shown != nil {
			ui.WebView(c, shown).Fill()
		}
	})})
	var err error
	shown, err = w.NewWebView(mygo.WebViewOptions{URL: server.URL, Page: mygo.PageOptions{Untrusted: true}})
	if err != nil {
		t.Fatal(err)
	}
	parent := shown
	w.Invalidate()
	parent.Page().SetWebViewOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WebViewOpenOptions {
		requested.Store(req.URL)
		return &mygo.WebViewOpenOptions{WebView: mygo.WebViewOptions{Page: mygo.PageOptions{Untrusted: true}}, Opened: func(v *mygo.WebView) {
			child.Store(v)
			shown = v
			w.Invalidate()
		}}
	})
	waitForPage(t, parent.Page(), "document.getElementById('open') !== null")
	if _, err := parent.Page().Eval("document.getElementById('open').click()"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "embedded popup", func() bool { return child.Load() != nil })
	if got, _ := requested.Load().(string); got == "" {
		t.Fatal("WebKit opened a blank child without a requested URL")
	}
	deadline := time.Now().Add(5 * time.Second)
	for child.Load().Page().URL() != server.URL+"/child" && time.Now().Before(deadline) {
		time.Sleep(25 * time.Millisecond)
	}
	if got := child.Load().Page().URL(); got != server.URL+"/child" {
		requestedURL, _ := requested.Load().(string)
		t.Fatalf("popup URL = %q, requested %q, loading %v", got, requestedURL, child.Load().Page().IsLoading())
	}
	waitForPage(t, child.Load().Page(), "document.body.textContent.includes('child')")
	if hasOpener, err := mygo.EvalAs[bool](child.Load().Page(), "window.opener !== null"); err != nil || !hasOpener {
		t.Fatalf("embedded popup lost window.opener: %v, %v", hasOpener, err)
	}
	waitForPage(t, parent.Page(), "window.childMessage === 'child-ready'")
	var closed atomic.Bool
	child.Load().Page().OnClosedByPage(func() { closed.Store(true) })
	if _, err := child.Load().Page().Eval("window.close()"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "popup close", closed.Load)
}

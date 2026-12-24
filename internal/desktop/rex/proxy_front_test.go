package rex

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

func TestBrowserURLLoopbackAliases(t *testing.T) {
	for _, tc := range []struct{ local, page string }{
		{"http://localhost:3000/a?b=c#d", "http://192.0.2.1:3000/a?b=c#d"},
		{"http://127.0.0.1:8080/", "http://192.0.2.4:8080/"},
		{"http://[::1]:5173/", "http://192.0.2.6:5173/"},
		{"https://localhost/", "https://192.0.2.1/"},
		{"ws://localhost:24678/", "ws://192.0.2.1:24678/"},
		{"http://[::1]/", "http://192.0.2.6/"},
		{"http://127.0.0.2:8000/", "http://198.51.100.2:8000/"},
		{"http://127.0.1.1:8000/", "http://203.0.113.1:8000/"},
	} {
		if got := RemoteBrowserURL(tc.local); got != tc.page {
			t.Errorf("RemoteBrowserURL(%q) = %q, want %q", tc.local, got, tc.page)
		}
		if got := LocalBrowserURL(tc.page); got != tc.local {
			t.Errorf("LocalBrowserURL(%q) = %q, want %q", tc.page, got, tc.local)
		}
	}
	// Other spellings of the same loopback load through the same alias and
	// show as its usual spelling.
	for _, tc := range []struct{ typed, page, shown string }{
		{"http://LOCALHOST:3000/", "http://192.0.2.1:3000/", "http://localhost:3000/"},
		{"http://localhost.:3000/", "http://192.0.2.1:3000/", "http://localhost:3000/"},
		{"http://0.0.0.0:8000/", "http://192.0.2.4:8000/", "http://127.0.0.1:8000/"},
		{"http://[::ffff:127.0.0.1]:8000/", "http://192.0.2.4:8000/", "http://127.0.0.1:8000/"},
		{"http://[::ffff:7f00:1]:8000/", "http://192.0.2.4:8000/", "http://127.0.0.1:8000/"},
		{"http://[::]:8000/", "http://192.0.2.6:8000/", "http://[::1]:8000/"},
	} {
		page := RemoteBrowserURL(tc.typed)
		if page != tc.page {
			t.Errorf("RemoteBrowserURL(%q) = %q, want %q", tc.typed, page, tc.page)
		}
		if shown := LocalBrowserURL(page); shown != tc.shown {
			t.Errorf("LocalBrowserURL(%q) = %q, want %q", page, shown, tc.shown)
		}
	}
	// .localhost names need no alias: macOS proxies them and the other
	// machine resolves them. Other loopback addresses are left alone.
	for _, u := range []string{"https://example.com/", "http://localhost.example.com/", "file:///tmp/x", "about:blank", "http://10.0.0.1:3000/", "http://app.localhost:3000/", "http://127.1.2.3:3000/"} {
		if got := RemoteBrowserURL(u); got != u {
			t.Errorf("RemoteBrowserURL(%q) = %q, want unchanged", u, got)
		}
	}
}

// fakeSSHSOCKS is a SOCKS5 server like ssh -D: it records each CONNECT
// target and connects it to dest, or refuses when dest is empty.
func fakeSSHSOCKS(t *testing.T, dest string, targets chan<- string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				var g [3]byte
				io.ReadFull(r, g[:])
				c.Write([]byte{5, 0})
				var h [4]byte
				io.ReadFull(r, h[:])
				var host string
				switch h[3] {
				case 1:
					b := make([]byte, 4)
					io.ReadFull(r, b)
					host = net.IP(b).String()
				case 4:
					b := make([]byte, 16)
					io.ReadFull(r, b)
					host = net.IP(b).String()
				case 3:
					n, _ := r.ReadByte()
					b := make([]byte, n)
					io.ReadFull(r, b)
					host = string(b)
				}
				var p [2]byte
				io.ReadFull(r, p[:])
				targets <- net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(p[:]))))
				if dest == "" {
					c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0}) // connection refused
					return
				}
				d, err := net.Dial("tcp", dest)
				if err != nil {
					return
				}
				defer d.Close()
				c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
				go io.Copy(d, r)
				io.Copy(c, d)
			}(c)
		}
	}()
	return ln.Addr().String()
}

// proxyConnect sends CONNECT hostport to the front and returns the
// connection and the status code.
func proxyConnect(t *testing.T, front int, hostport string) (net.Conn, int) {
	t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(front)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", hostport, hostport)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
	}
	return c, resp.StatusCode
}

func echoServer(t *testing.T) string {
	t.Helper()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	return echo.Addr().String()
}

func newFront(t *testing.T) *proxyFront {
	t.Helper()
	f, err := startProxyFront()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func TestProxyFrontConnectMapsLoopbackAliases(t *testing.T) {
	targets := make(chan string, 8)
	front := newFront(t)
	front.setUpstream(fakeSSHSOCKS(t, echoServer(t), targets))
	for _, tc := range []struct{ connect, want string }{
		{"192.0.2.1:3000", "localhost:3000"},
		{"192.0.2.4:3000", "127.0.0.1:3000"},
		{"192.0.2.6:3000", "[::1]:3000"},
		{"198.51.100.7:3000", "127.0.0.7:3000"},
		{"203.0.113.1:3000", "127.0.1.1:3000"},
		{"example.com:443", "example.com:443"},
		{"10.1.2.3:3000", "10.1.2.3:3000"},
	} {
		c, code := proxyConnect(t, front.Port(), tc.connect)
		if code != http.StatusOK {
			t.Fatalf("%s: status %d", tc.connect, code)
		}
		if got := <-targets; got != tc.want {
			t.Errorf("upstream asked for %s, want %s", got, tc.want)
		}
		c.Write([]byte("ping"))
		var b [4]byte
		if _, err := io.ReadFull(c, b[:]); err != nil || string(b[:]) != "ping" {
			t.Fatalf("%s: echo %q %v", tc.connect, b, err)
		}
	}
}

func TestProxyFrontForwardsAbsoluteURIRequests(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s %s host=%s", r.Method, r.URL.RequestURI(), r.Host)
	}))
	defer site.Close()
	targets := make(chan string, 1)
	front := newFront(t)
	front.setUpstream(fakeSSHSOCKS(t, site.Listener.Addr().String(), targets))
	proxyURL, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(front.Port()))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	resp, err := client.Get("http://192.0.2.1:5173/a?b=c")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if got := <-targets; got != "localhost:5173" {
		t.Errorf("upstream asked for %s, want localhost:5173", got)
	}
	if want := "GET /a?b=c host=192.0.2.1:5173"; string(body) != want {
		t.Errorf("site saw %q, want %q", body, want)
	}
}

func TestProxyFrontWithoutTunnelIsBadGateway(t *testing.T) {
	front := newFront(t)
	if _, code := proxyConnect(t, front.Port(), "192.0.2.1:3000"); code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", code)
	}
}

func TestProxyFrontPassesUpstreamRefusal(t *testing.T) {
	targets := make(chan string, 1)
	front := newFront(t)
	front.setUpstream(fakeSSHSOCKS(t, "", targets))
	if _, code := proxyConnect(t, front.Port(), "192.0.2.1:9"); code != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", code)
	}
}

func TestProxyFrontKeepsPortAcrossReconnects(t *testing.T) {
	target := "reconnect-test-" + t.Name()
	first, err := BrowserProxyPort(target)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := frontFor(target)
	defer func() {
		proxyFronts.Lock()
		delete(proxyFronts.byTarget, target)
		proxyFronts.Unlock()
		f.Close()
	}()
	targets := make(chan string, 2)
	old := fakeSSHSOCKS(t, "", targets)
	f.setUpstream(old)
	newer := fakeSSHSOCKS(t, echoServer(t), targets)
	f.setUpstream(newer)
	f.clearUpstream(old) // the old tunnel's ssh exits after the new one is up
	if got := f.currentUpstream(); got != newer {
		t.Fatalf("upstream %q, want the newer tunnel %q", got, newer)
	}
	if again, _ := BrowserProxyPort(target); again != first {
		t.Fatalf("port %d, then %d", first, again)
	}
	if _, code := proxyConnect(t, first, "192.0.2.4:3000"); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
}

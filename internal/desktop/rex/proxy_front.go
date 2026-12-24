package rex

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// macOS's networking never hands loopback destinations to a proxy, so a
// Browser pane on another machine would load "localhost" from this Mac.
// Such pages load from documentation addresses instead (RFC 5737, never
// routed), which the proxy front below turns back into the other
// machine's loopback before ssh forwards them. Addresses rather than names
// keep dev servers' Host checks happy: they accept any IP address.
//
//	localhost                             192.0.2.1
//	127.0.0.1, 0.0.0.0, ::ffff:127.0.0.1  192.0.2.4
//	::1, ::                               192.0.2.6
//	127.0.0.x (other x)                   198.51.100.x
//	127.0.1.x                             203.0.113.x
//
// Names under .localhost need none: macOS proxies them, and the other
// machine resolves them. Other 127.0.0.0/8 addresses are left alone.
var (
	aliasLocalhost = net.IPv4(192, 0, 2, 1).To4()
	aliasIPv4      = net.IPv4(192, 0, 2, 4).To4()
	aliasIPv6      = net.IPv4(192, 0, 2, 6).To4()
	alias127_0_0   = net.IPv4(198, 51, 100, 0).To4()
	alias127_0_1   = net.IPv4(203, 0, 113, 0).To4()
)

// loopbackAlias is the alias of host, "" when it has none.
func loopbackAlias(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" {
		return aliasLocalhost.String()
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return ""
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4.Equal(net.IPv4(127, 0, 0, 1)), v4.Equal(net.IPv4zero):
			return aliasIPv4.String()
		case v4[0] == 127 && v4[1] == 0 && v4[2] == 0:
			return net.IPv4(alias127_0_0[0], alias127_0_0[1], alias127_0_0[2], v4[3]).String()
		case v4[0] == 127 && v4[1] == 0 && v4[2] == 1:
			return net.IPv4(alias127_0_1[0], alias127_0_1[1], alias127_0_1[2], v4[3]).String()
		}
		return ""
	}
	if ip.Equal(net.IPv6loopback) || ip.Equal(net.IPv6unspecified) {
		return aliasIPv6.String()
	}
	return ""
}

// aliasTarget is the loopback host an alias stands for, "" for an address
// that is not an alias.
func aliasTarget(ip net.IP) string {
	v4 := ip.To4()
	switch {
	case v4 == nil:
		return ""
	case v4.Equal(aliasLocalhost):
		return "localhost"
	case v4.Equal(aliasIPv4):
		return "127.0.0.1"
	case v4.Equal(aliasIPv6):
		return "::1"
	case v4[0] == alias127_0_0[0] && v4[1] == alias127_0_0[1] && v4[2] == alias127_0_0[2]:
		return net.IPv4(127, 0, 0, v4[3]).String()
	case v4[0] == alias127_0_1[0] && v4[1] == alias127_0_1[1] && v4[2] == alias127_0_1[2]:
		return net.IPv4(127, 0, 1, v4[3]).String()
	}
	return ""
}

// RemoteBrowserURL is u with a loopback host replaced by its alias, for a
// page loaded through a remote machine's proxy. Other URLs are unchanged.
func RemoteBrowserURL(u string) string { return swapURLHost(u, loopbackAlias) }

// LocalBrowserURL undoes RemoteBrowserURL, for showing the page's address.
// A spelling the alias stands for in common shows as one: 0.0.0.0 as
// 127.0.0.1, for one.
func LocalBrowserURL(u string) string {
	return swapURLHost(u, func(host string) string {
		if ip := net.ParseIP(host); ip != nil {
			return aliasTarget(ip)
		}
		return ""
	})
}

func swapURLHost(u string, swap func(string) string) string {
	parsed, err := url.Parse(u)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https" && parsed.Scheme != "ws" && parsed.Scheme != "wss") {
		return u
	}
	to := swap(parsed.Hostname())
	if to == "" {
		return u
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(to, port)
	} else if net.ParseIP(to) != nil && net.ParseIP(to).To4() == nil {
		parsed.Host = "[" + to + "]"
	} else {
		parsed.Host = to
	}
	return parsed.String()
}

// A proxyFront is an HTTP proxy on this machine's loopback for the Browser
// panes of one other machine. MyGo fixes a session's proxy when the session
// is made, so the front keeps its port for the whole run and dials
// whichever ssh SOCKS forward the machine's current tunnel has; with no
// tunnel up it answers 502. It takes CONNECT (https, and http on macOS)
// and absolute-URI requests (plain http on Linux), with loopback aliases
// turned back into the other machine's loopback.
type proxyFront struct {
	ln  net.Listener
	srv *http.Server

	mu       sync.Mutex
	upstream string
}

var proxyFronts struct {
	sync.Mutex
	byTarget map[string]*proxyFront
}

// BrowserProxyPort is the loopback port of target's browser proxy, which
// it starts on first use and keeps for the run.
func BrowserProxyPort(target string) (int, error) {
	f, err := frontFor(target)
	if err != nil {
		return 0, err
	}
	return f.Port(), nil
}

func frontFor(target string) (*proxyFront, error) {
	proxyFronts.Lock()
	defer proxyFronts.Unlock()
	if f := proxyFronts.byTarget[target]; f != nil {
		return f, nil
	}
	f, err := startProxyFront()
	if err != nil {
		return nil, err
	}
	if proxyFronts.byTarget == nil {
		proxyFronts.byTarget = map[string]*proxyFront{}
	}
	proxyFronts.byTarget[target] = f
	return f, nil
}

func startProxyFront() (*proxyFront, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &proxyFront{ln: ln}
	f.srv = &http.Server{Handler: f, ReadHeaderTimeout: 30 * time.Second}
	go f.srv.Serve(ln)
	return f, nil
}

func (f *proxyFront) Port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *proxyFront) Close() error { return f.srv.Close() }

// setUpstream points the front at ssh's SOCKS forward; "" takes it away.
func (f *proxyFront) setUpstream(addr string) {
	f.mu.Lock()
	f.upstream = addr
	f.mu.Unlock()
}

// clearUpstream takes addr away unless a newer tunnel replaced it.
func (f *proxyFront) clearUpstream(addr string) {
	f.mu.Lock()
	if f.upstream == addr {
		f.upstream = ""
	}
	f.mu.Unlock()
}

func (f *proxyFront) currentUpstream() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.upstream
}

// dial reaches hostport on the other machine through ssh's SOCKS forward.
func (f *proxyFront) dial(ctx context.Context, hostport string) (net.Conn, error) {
	upstream := f.currentUpstream()
	if upstream == "" {
		return nil, errNoTunnel
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, err
	}
	if target := aliasTarget(net.ParseIP(host)); target != "" {
		host = target
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("port %q", port)
	}
	var d net.Dialer
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	up, err := d.DialContext(dctx, "tcp", upstream)
	if err != nil {
		return nil, err
	}
	up.SetDeadline(time.Now().Add(30 * time.Second))
	if err := socksConnect(up, host, uint16(p)); err != nil {
		up.Close()
		return nil, err
	}
	up.SetDeadline(time.Time{})
	return up, nil
}

var errNoTunnel = errors.New("the machine is not connected")

func (f *proxyFront) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		f.serveConnect(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "not a proxy request", http.StatusBadRequest)
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = pr.In.URL
			pr.Out.Host = pr.In.Host
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return f.dial(ctx, addr)
			},
			DisableCompression: true,
			MaxIdleConns:       -1,
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, err.Error(), http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

func (f *proxyFront) serveConnect(w http.ResponseWriter, r *http.Request) {
	hostport := r.Host
	if _, _, err := net.SplitHostPort(hostport); err != nil {
		http.Error(w, "CONNECT needs host:port", http.StatusBadRequest)
		return
	}
	up, err := f.dial(r.Context(), hostport)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer up.Close()
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "cannot take over the connection", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		return
	}
	defer client.Close()
	client.SetDeadline(time.Time{})
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}
	// Bytes the client sent after the request, as a TLS hello, are in buf.
	if n := buf.Reader.Buffered(); n > 0 {
		pending, _ := buf.Reader.Peek(n)
		if _, err := up.Write(pending); err != nil {
			return
		}
	}
	done := make(chan struct{}, 2)
	pipe := func(dst, src net.Conn) {
		io.Copy(dst, src)
		if c, ok := dst.(*net.TCPConn); ok {
			c.CloseWrite()
		}
		done <- struct{}{}
	}
	go pipe(up, client)
	go pipe(client, up)
	<-done
	<-done
}

const (
	socksVersion = 5
	socksIPv4    = 1
	socksDomain  = 3
	socksIPv6    = 4
)

// socksConnect asks the SOCKS5 server on c, without authentication, to
// connect to host:port.
func socksConnect(c net.Conn, host string, port uint16) error {
	if _, err := c.Write([]byte{socksVersion, 1, 0}); err != nil {
		return err
	}
	var choice [2]byte
	if _, err := io.ReadFull(c, choice[:]); err != nil {
		return err
	}
	if choice != [2]byte{socksVersion, 0} {
		return errors.New("the ssh proxy refused the greeting")
	}
	req := []byte{socksVersion, 1, 0}
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		req = append(append(req, socksIPv4), ip.To4()...)
	} else if ip != nil {
		req = append(append(req, socksIPv6), ip.To16()...)
	} else {
		if len(host) > 255 {
			return fmt.Errorf("host name too long")
		}
		req = append(append(req, socksDomain, byte(len(host))), host...)
	}
	req = append(req, byte(port>>8), byte(port))
	if _, err := c.Write(req); err != nil {
		return err
	}
	reply, err := readSOCKSReply(c)
	if err != nil {
		return err
	}
	if reply[1] != 0 {
		return fmt.Errorf("%s refused by the other machine (SOCKS reply %d)", net.JoinHostPort(host, strconv.Itoa(int(port))), reply[1])
	}
	return nil
}

func readSOCKSReply(r io.Reader) ([]byte, error) {
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	var n int
	switch head[3] {
	case socksIPv4:
		n = 4
	case socksIPv6:
		n = 16
	case socksDomain:
		var l [1]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return nil, err
		}
		head = append(head, l[0])
		n = int(l[0])
	default:
		return nil, fmt.Errorf("SOCKS reply address type %d", head[3])
	}
	rest := make([]byte, n+2)
	if _, err := io.ReadFull(r, rest); err != nil {
		return nil, err
	}
	return append(head, rest...), nil
}

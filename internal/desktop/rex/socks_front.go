package rex

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"
)

// macOS's networking never hands loopback destinations to a proxy, so a
// Browser pane on another machine would load "localhost" from this Mac.
// Such pages load from documentation addresses instead (RFC 5737, never
// routed), which the SOCKS front below turns back into the other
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

// socksFront is a SOCKS5 server on this Mac's loopback that passes each
// connection on to upstream, ssh's own SOCKS5 forward, with loopback
// aliases turned back into the other machine's loopback.
type socksFront struct {
	ln       net.Listener
	upstream string
	wg       sync.WaitGroup
}

func startSOCKSFront(upstream string) (*socksFront, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &socksFront{ln: ln, upstream: upstream}
	f.wg.Add(1)
	go f.serve()
	return f, nil
}

func (f *socksFront) Port() int { return f.ln.Addr().(*net.TCPAddr).Port }

func (f *socksFront) Close() error {
	err := f.ln.Close()
	f.wg.Wait()
	return err
}

func (f *socksFront) serve() {
	defer f.wg.Done()
	for {
		conn, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.handle(conn)
	}
}

const (
	socksVersion   = 5
	socksConnect   = 1
	socksIPv4      = 1
	socksDomain    = 3
	socksIPv6      = 4
	socksFailure   = 1
	socksNoCommand = 7
)

func (f *socksFront) handle(client net.Conn) {
	defer client.Close()
	client.SetDeadline(time.Now().Add(30 * time.Second))
	req, err := readSOCKSRequest(client)
	if err != nil {
		if errors.Is(err, errSOCKSCommand) {
			client.Write([]byte{socksVersion, socksNoCommand, 0, socksIPv4, 0, 0, 0, 0, 0, 0})
		}
		return
	}
	up, err := net.DialTimeout("tcp", f.upstream, 10*time.Second)
	if err != nil {
		client.Write([]byte{socksVersion, socksFailure, 0, socksIPv4, 0, 0, 0, 0, 0, 0})
		return
	}
	defer up.Close()
	up.SetDeadline(time.Now().Add(30 * time.Second))
	if _, err := up.Write([]byte{socksVersion, 1, 0}); err != nil {
		return
	}
	var choice [2]byte
	if _, err := io.ReadFull(up, choice[:]); err != nil || choice != [2]byte{socksVersion, 0} {
		client.Write([]byte{socksVersion, socksFailure, 0, socksIPv4, 0, 0, 0, 0, 0, 0})
		return
	}
	if _, err := up.Write(req); err != nil {
		return
	}
	// The reply, success or not, goes back to the page as ssh gave it.
	reply, err := readSOCKSReply(up)
	if err != nil {
		return
	}
	if _, err := client.Write(reply); err != nil || reply[1] != 0 {
		return
	}
	client.SetDeadline(time.Time{})
	up.SetDeadline(time.Time{})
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

var errSOCKSCommand = errors.New("unsupported SOCKS command")

// readSOCKSRequest answers the client's greeting and returns its CONNECT
// request, rewritten for upstream when it names a loopback alias.
func readSOCKSRequest(c io.ReadWriter) ([]byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(c, head[:]); err != nil {
		return nil, err
	}
	if head[0] != socksVersion {
		return nil, fmt.Errorf("SOCKS version %d", head[0])
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return nil, err
	}
	noAuth := false
	for _, m := range methods {
		noAuth = noAuth || m == 0
	}
	if !noAuth {
		c.Write([]byte{socksVersion, 0xff})
		return nil, errors.New("SOCKS client offers no supported method")
	}
	if _, err := c.Write([]byte{socksVersion, 0}); err != nil {
		return nil, err
	}
	var req [4]byte
	if _, err := io.ReadFull(c, req[:]); err != nil {
		return nil, err
	}
	if req[0] != socksVersion {
		return nil, fmt.Errorf("SOCKS version %d", req[0])
	}
	var addr []byte
	switch req[3] {
	case socksIPv4:
		addr = make([]byte, 4)
	case socksIPv6:
		addr = make([]byte, 16)
	case socksDomain:
		var n [1]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return nil, err
		}
		addr = append(n[:], make([]byte, n[0])...)
		if _, err := io.ReadFull(c, addr[1:]); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("SOCKS address type %d", req[3])
	}
	if req[3] != socksDomain {
		if _, err := io.ReadFull(c, addr); err != nil {
			return nil, err
		}
	}
	var port [2]byte
	if _, err := io.ReadFull(c, port[:]); err != nil {
		return nil, err
	}
	if req[1] != socksConnect {
		return nil, errSOCKSCommand
	}
	atyp := req[3]
	var ip net.IP
	switch atyp {
	case socksIPv4, socksIPv6:
		ip = net.IP(addr)
	case socksDomain:
		ip = net.ParseIP(string(addr[1:]))
	}
	if target := aliasTarget(ip); target != "" {
		if t := net.ParseIP(target); t != nil && t.To4() != nil {
			atyp, addr = socksIPv4, t.To4()
		} else if t != nil {
			atyp, addr = socksIPv6, t.To16()
		} else {
			atyp, addr = socksDomain, append([]byte{byte(len(target))}, target...)
		}
	}
	out := []byte{socksVersion, socksConnect, 0, atyp}
	out = append(out, addr...)
	return append(out, port[:]...), nil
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

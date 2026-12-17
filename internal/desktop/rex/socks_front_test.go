package rex

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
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

// socksDial speaks SOCKS5 to the front and returns the reply code.
func socksDial(t *testing.T, front int, atyp byte, addr []byte, port uint16) (net.Conn, byte) {
	t.Helper()
	c, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(front)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.Write([]byte{5, 1, 0})
	var choice [2]byte
	if _, err := io.ReadFull(c, choice[:]); err != nil || choice != [2]byte{5, 0} {
		t.Fatalf("greeting: %v %v", choice, err)
	}
	req := append([]byte{5, 1, 0, atyp}, addr...)
	req = binary.BigEndian.AppendUint16(req, port)
	c.Write(req)
	reply, err := readSOCKSReply(c)
	if err != nil {
		t.Fatal(err)
	}
	return c, reply[1]
}

func TestSOCKSFrontMapsLoopbackAliases(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); io.Copy(c, c) }()
		}
	}()
	targets := make(chan string, 8)
	front, err := startSOCKSFront(fakeSSHSOCKS(t, echo.Addr().String(), targets))
	if err != nil {
		t.Fatal(err)
	}
	defer front.Close()

	for _, tc := range []struct {
		atyp byte
		addr []byte
		want string
	}{
		{1, net.ParseIP("192.0.2.1").To4(), "localhost:3000"},
		{1, net.ParseIP("192.0.2.4").To4(), "127.0.0.1:3000"},
		{1, net.ParseIP("192.0.2.6").To4(), "[::1]:3000"},
		{1, net.ParseIP("198.51.100.7").To4(), "127.0.0.7:3000"},
		{1, net.ParseIP("203.0.113.1").To4(), "127.0.1.1:3000"},
		{3, append([]byte{9}, "192.0.2.1"...), "localhost:3000"},
		{3, append([]byte{11}, "example.com"...), "example.com:3000"},
		{1, net.ParseIP("10.1.2.3").To4(), "10.1.2.3:3000"},
	} {
		c, code := socksDial(t, front.Port(), tc.atyp, tc.addr, 3000)
		if code != 0 {
			t.Fatalf("%s: reply %d", tc.want, code)
		}
		if got := <-targets; got != tc.want {
			t.Errorf("upstream asked for %s, want %s", got, tc.want)
		}
		c.Write([]byte("ping"))
		var b [4]byte
		if _, err := io.ReadFull(c, b[:]); err != nil || string(b[:]) != "ping" {
			t.Fatalf("%s: echo %q %v", tc.want, b, err)
		}
	}
}

func TestSOCKSFrontPassesUpstreamRefusal(t *testing.T) {
	targets := make(chan string, 1)
	front, err := startSOCKSFront(fakeSSHSOCKS(t, "", targets))
	if err != nil {
		t.Fatal(err)
	}
	defer front.Close()
	if _, code := socksDial(t, front.Port(), 1, net.ParseIP("192.0.2.1").To4(), 9); code != 5 {
		t.Fatalf("reply %d, want 5 (refused)", code)
	}
}

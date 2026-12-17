package desktop

import (
	"bufio"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"larik/internal/desktop/rex"
)

// The phone server speaks HTTPS with a certificate from Larik's own
// certificate authority, which Desktop makes once and a phone installs once
// (from the setup page, over plain HTTP on the same port). The CA is
// limited by name constraints to private addresses and .local names, so
// even its key could not vouch for any site on the internet. The server's
// own certificate names this computer's addresses on the local network, and
// is made again when they change.

const (
	phoneCALife   = 10 * 365 * 24 * time.Hour
	phoneLeafLife = 397 * 24 * time.Hour
	// phoneLeafRenew is how long before it ends a certificate is made anew.
	phoneLeafRenew = 30 * 24 * time.Hour
)

// phoneCAPermitted are the only addresses the CA may vouch for.
var phoneCAPermitted = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"fc00::/7", "fe80::/10", "::1/128",
}

func phoneCAPaths() (cert, key string) {
	return filepath.Join(rex.Dir(), "phone-ca.pem"), filepath.Join(rex.Dir(), "phone-ca-key.pem")
}

// phoneTLS holds the CA and the server's certificate.
type phoneTLS struct {
	mu    sync.Mutex
	ca    *x509.Certificate
	caKey crypto.Signer
	leaf  *tls.Certificate
	ips   []string // the addresses leaf names, sorted
}

// loadPhoneTLS reads the CA, making it the first time.
func loadPhoneTLS() (*phoneTLS, error) {
	certPath, keyPath := phoneCAPaths()
	ca, key, err := readPhoneCA(certPath, keyPath)
	if errors.Is(err, os.ErrNotExist) {
		ca, key, err = newPhoneCA()
		if err == nil {
			err = writePhoneCA(certPath, keyPath, ca, key)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("phone certificate authority: %w", err)
	}
	return &phoneTLS{ca: ca, caKey: key}, nil
}

func newPhoneCA() (*x509.Certificate, crypto.Signer, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	var ranges []*net.IPNet
	for _, c := range phoneCAPermitted {
		_, n, _ := net.ParseCIDR(c)
		ranges = append(ranges, n)
	}
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:                serial(),
		Subject:                     pkix.Name{CommonName: "Larik Desktop on " + host, Organization: []string{"Larik"}},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.Add(phoneCALife),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{"local", "localhost"},
		PermittedIPRanges:           ranges,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	ca, err := x509.ParseCertificate(der)
	return ca, key, err
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n
}

func readPhoneCA(certPath, keyPath string) (*x509.Certificate, crypto.Signer, error) {
	cb, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	kb, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cp, _ := pem.Decode(cb)
	kp, _ := pem.Decode(kb)
	if cp == nil || kp == nil {
		return nil, nil, errors.New("unreadable certificate files")
	}
	ca, err := x509.ParseCertificate(cp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, err := x509.ParseECPrivateKey(kp.Bytes)
	if err != nil {
		return nil, nil, err
	}
	return ca, key, nil
}

func writePhoneCA(certPath, keyPath string, ca *x509.Certificate, key crypto.Signer) error {
	kd, err := x509.MarshalECPrivateKey(key.(*ecdsa.PrivateKey))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(certPath), 0o700); err != nil {
		return err
	}
	if err := writeFileAtomic(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kd}), 0o600); err != nil {
		return err
	}
	return writeFileAtomic(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw}), 0o644)
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// phoneIPs are the addresses a phone may reach this computer at: its
// private and link-local ones, and loopback.
func phoneIPs() []string {
	ips := []string{"127.0.0.1", "::1"}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && (n.IP.IsPrivate() || n.IP.IsLinkLocalUnicast() || inCGNAT(n.IP)) {
			ips = append(ips, n.IP.String())
		}
	}
	slices.Sort(ips)
	return slices.Compact(ips)
}

// inCGNAT tells an address of 100.64.0.0/10, which Tailscale uses.
func inCGNAT(ip net.IP) bool {
	ip4 := ip.To4()
	return ip4 != nil && ip4[0] == 100 && ip4[1]&0xc0 == 64
}

// certificate is the server's certificate for ips, made anew when it names
// other addresses or nears its end.
func (t *phoneTLS) certificate(ips []string) (*tls.Certificate, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.leaf != nil && slices.Equal(t.ips, ips) && time.Until(t.leaf.Leaf.NotAfter) > phoneLeafRenew {
		return t.leaf, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	host = strings.TrimSuffix(strings.ToLower(host), ".local")
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: host + ".local"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(phoneLeafLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	if host != "" && !strings.ContainsAny(host, " _") {
		tmpl.DNSNames = append(tmpl.DNSNames, host+".local")
	}
	for _, s := range ips {
		tmpl.IPAddresses = append(tmpl.IPAddresses, net.ParseIP(s))
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, t.ca, &key.PublicKey, t.caKey)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	t.leaf = &tls.Certificate{Certificate: [][]byte{der, t.ca.Raw}, PrivateKey: key, Leaf: leaf}
	t.ips = ips
	return t.leaf, nil
}

// config serves the certificate for the addresses this computer has now.
func (t *phoneTLS) config() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		NextProtos: []string{"h2", "http/1.1"},
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return t.certificate(phoneIPs())
		},
	}
}

// fingerprint is the CA's SHA-256, as a phone's settings show it, in
// groups of two.
func (t *phoneTLS) fingerprint() string {
	sum := sha256.Sum256(t.ca.Raw)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, " ")
}

// sniffListener serves TLS and plain HTTP on one port: a connection that
// starts with a TLS handshake record is TLS, any other plain HTTP, which
// the server only uses for setup.
type sniffListener struct {
	net.Listener
	cfg   *tls.Config
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func newSniffListener(ln net.Listener, cfg *tls.Config) *sniffListener {
	l := &sniffListener{Listener: ln, cfg: cfg, conns: make(chan net.Conn), done: make(chan struct{})}
	go l.run()
	return l
}

func (l *sniffListener) run() {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			l.Close()
			return
		}
		// Sniff off the accept loop, so a client that sends nothing holds
		// up only itself.
		go func() {
			_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
			br := bufio.NewReader(c)
			first, err := br.Peek(1)
			_ = c.SetReadDeadline(time.Time{})
			if err != nil {
				c.Close()
				return
			}
			var conn net.Conn = &peekedConn{Conn: c, r: br}
			if first[0] == 0x16 { // a TLS handshake record
				conn = tls.Server(conn, l.cfg)
			}
			select {
			case l.conns <- conn:
			case <-l.done:
				c.Close()
			}
		}()
	}
}

func (l *sniffListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *sniffListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type peekedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *peekedConn) Read(p []byte) (int, error) { return c.r.Read(p) }

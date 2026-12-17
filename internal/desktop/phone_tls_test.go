package desktop

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The CA is made once and kept, its key private, and it can vouch only for
// local addresses: a certificate it signs for a site on the internet fails.
func TestPhoneCAIsKeptAndLimitedToLocalNames(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	first, err := loadPhoneTLS()
	if err != nil {
		t.Fatal(err)
	}
	again, err := loadPhoneTLS()
	if err != nil {
		t.Fatal(err)
	}
	if first.fingerprint() != again.fingerprint() {
		t.Fatal("the CA was made anew instead of kept")
	}
	_, keyPath := phoneCAPaths()
	if st, err := os.Stat(keyPath); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("CA key file: %v %v", st.Mode(), err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(first.ca)
	leaf, err := first.certificate([]string{"127.0.0.1", "192.168.1.20"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"192.168.1.20", "127.0.0.1", "localhost"} {
		if _, err := leaf.Leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A certificate the CA signs for a public name or address is refused.
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	for _, tmpl := range []*x509.Certificate{
		{SerialNumber: serial(), Subject: pkix.Name{CommonName: "bank"}, DNSNames: []string{"bank.example.com"}},
		{SerialNumber: serial(), Subject: pkix.Name{CommonName: "ip"}, IPAddresses: []net.IP{net.ParseIP("8.8.8.8")}},
	} {
		tmpl.NotBefore, tmpl.NotAfter = time.Now().Add(-time.Hour), time.Now().Add(time.Hour)
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, first.ca, &key.PublicKey, first.caKey)
		if err != nil {
			t.Fatal(err)
		}
		c, _ := x509.ParseCertificate(der)
		if _, err := c.Verify(x509.VerifyOptions{Roots: roots}); err == nil {
			t.Errorf("the CA vouched for %v %v", tmpl.DNSNames, tmpl.IPAddresses)
		}
	}
	// The server's certificate is made again when the addresses change.
	same, _ := first.certificate([]string{"127.0.0.1", "192.168.1.20"})
	moved, _ := first.certificate([]string{"127.0.0.1", "10.0.0.5"})
	if same != leaf || moved == leaf {
		t.Fatal("the certificate was not kept, or not made anew for new addresses")
	}
}

// One port: HTTPS serves the app; plain HTTP only the setup page and the
// CA, refuses the API and sends the rest to HTTPS.
func TestPhoneServerSpeaksHTTPSAndSetsUpOverHTTP(t *testing.T) {
	s := phoneTestServer(t)
	open, err := s.openPairing()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(open.Link, "https://") || !strings.HasPrefix(open.Setup, "http://") || !strings.HasSuffix(open.Setup, "/setup") {
		t.Fatalf("link %q, setup %q", open.Link, open.Setup)
	}
	roots := x509.NewCertPool()
	roots.AddCert(s.tls.ca)
	secure := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "127.0.0.1:" + strings.TrimPrefix(s.addr[strings.LastIndex(s.addr, ":"):], ":")

	res, err := secure.Get("https://" + base + "/api/state")
	if err != nil {
		t.Fatalf("https: %v", err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("Strict-Transport-Security") == "" {
		t.Fatalf("https /api/state: %d, HSTS %q", res.StatusCode, res.Header.Get("Strict-Transport-Security"))
	}
	// Untrusted, the same request fails: the certificate is really checked.
	if _, err := http.Get("https://" + base + "/api/ping"); err == nil {
		t.Fatal("https worked without trusting the CA")
	}

	get := func(path string) *http.Response {
		t.Helper()
		res, err := plain.Get("http://" + base + path)
		if err != nil {
			t.Fatalf("http %s: %v", path, err)
		}
		return res
	}
	if res := get("/setup"); res.StatusCode != 200 || !strings.Contains(res.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("setup page: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	res = get("/larik-ca.crt")
	der, _ := io.ReadAll(res.Body)
	if res.Header.Get("Content-Type") != "application/x-x509-ca-cert" || !bytes.Equal(der, s.tls.ca.Raw) {
		t.Fatalf("CA download: %s, %d bytes", res.Header.Get("Content-Type"), len(der))
	}
	if res := get("/api/state"); res.StatusCode != http.StatusForbidden {
		t.Fatalf("plain /api/state: %d", res.StatusCode)
	}
	if res := get("/index.html"); res.StatusCode != http.StatusFound || res.Header.Get("Location") != "https://"+base+"/index.html" {
		t.Fatalf("plain /index.html: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	if res := get("/"); res.Header.Get("Location") != "/setup" {
		t.Fatalf("plain /: %s", res.Header.Get("Location"))
	}

	// Pairing over HTTPS gives a Secure cookie.
	req, _ := http.NewRequest("POST", "https://"+base+"/api/pair", strings.NewReader(`{"code":"`+open.Code+`"}`))
	req.Header.Set("X-Larik", "1")
	res, err = secure.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if c := res.Cookies(); len(c) != 1 || !c[0].Secure || !c[0].HttpOnly {
		t.Fatalf("cookie %+v", c)
	}
}

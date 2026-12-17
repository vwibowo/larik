package desktop

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"larik/internal/desktop/rex"
)

// Web Push: a paired phone that turned notifications on gets one when a
// program waits on the user (and, if it asked, when one finishes), even with
// the app closed. Desktop sends each to the phone's push service (Apple's,
// Google's, Mozilla's, Microsoft's), encrypted end to end for the phone
// (RFC 8291) and signed with Desktop's VAPID key (RFC 8292), so the service
// carries only ciphertext. The service worker shows it (web/mobile/sw.js).

// pushSub is where a phone gets its notifications.
type pushSub struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"` // the phone's public key, base64url
	Auth     string `json:"auth"`   // its auth secret, base64url
	// Finished asks for programs that finish or fail too, not only those
	// that wait.
	Finished bool `json:"finished,omitempty"`
}

// pushNote is what a notification says, as the service worker reads it.
type pushNote struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Machine and SID name the session to open; the app makes its key.
	Machine string `json:"machine,omitempty"`
	SID     string `json:"sid,omitempty"`
	State   string `json:"state,omitempty"`
}

// pushHosts are the push services Desktop sends to: an endpoint elsewhere is
// refused, so that a phone cannot have Desktop post to other hosts.
var pushHosts = []string{".push.apple.com", "fcm.googleapis.com", ".push.services.mozilla.com", ".notify.windows.com"}

// pushSubject is the contact push services ask senders for (Apple requires
// one): the project, not the user.
const pushSubject = "https://github.com/vwibowo/larik"

func pushEndpointAllowed(endpoint string) bool {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range pushHosts {
		if host == strings.TrimPrefix(h, ".") || (strings.HasPrefix(h, ".") && strings.HasSuffix(host, h)) {
			return true
		}
	}
	return false
}

// checkPushSub tells whether sub can be used.
func checkPushSub(sub pushSub) error {
	if !pushEndpointAllowed(sub.Endpoint) {
		return errors.New("not a known push service")
	}
	pub, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(sub.P256dh, "="))
	if err != nil {
		return errors.New("invalid key")
	}
	if _, err := ecdh.P256().NewPublicKey(pub); err != nil {
		return errors.New("invalid key")
	}
	auth, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(sub.Auth, "="))
	if err != nil || len(auth) != 16 {
		return errors.New("invalid auth secret")
	}
	return nil
}

// --- encryption (RFC 8291, aes128gcm of RFC 8188) ----------------------

// pushEncrypt encrypts plaintext for the phone whose public key is uaPublic
// and auth secret auth. salt and server are random but for tests.
func pushEncrypt(plaintext, uaPublic, auth, salt []byte, server *ecdh.PrivateKey) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	if server == nil {
		if server, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		_, _ = rand.Read(salt)
	}
	secret, err := server.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := server.PublicKey().Bytes()
	keyInfo := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Key(sha256.New, secret, auth, keyInfo, 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// One record: the plaintext, then the delimiter of the last record.
	record := gcm.Seal(nil, nonce, append(bytes.Clone(plaintext), 0x02), nil)
	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(4096))
	out.WriteByte(byte(len(asPublic)))
	out.Write(asPublic)
	out.Write(record)
	return out.Bytes(), nil
}

// --- VAPID (RFC 8292) ----------------------------------------------------

func pushKeyPath() string { return filepath.Join(rex.Dir(), "phone-push-key.pem") }

// vapid is Desktop's key for signing pushes, made once.
type vapid struct {
	key *ecdsa.PrivateKey
	pub string // the uncompressed public key, base64url, for the phone
}

func loadVAPID() (*vapid, error) {
	var key *ecdsa.PrivateKey
	if b, err := os.ReadFile(pushKeyPath()); err == nil {
		if p, _ := pem.Decode(b); p != nil {
			key, err = x509.ParseECPrivateKey(p.Bytes)
			if err != nil {
				return nil, err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if key == nil {
		var err error
		if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return nil, err
		}
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(rex.Dir(), 0o700); err != nil {
			return nil, err
		}
		if err := writeFileAtomic(pushKeyPath(), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
			return nil, err
		}
	}
	pub, err := key.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	return &vapid{key: key, pub: base64.RawURLEncoding.EncodeToString(pub.Bytes())}, nil
}

// authorization is the header that signs a push to endpoint's service.
func (v *vapid) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": pushSubject})
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + enc.EncodeToString(sig) + ", k=" + v.pub, nil
}

// --- sending ---------------------------------------------------------------

// errPushGone is a subscription the push service no longer knows.
var errPushGone = errors.New("subscription gone")

var pushClient = &http.Client{Timeout: 20 * time.Second}

// sendPush delivers note to sub. topic, when set, lets the service replace
// an undelivered push of the same topic.
func (v *vapid) sendPush(sub pushSub, note pushNote, topic string) error {
	if !pushEndpointAllowed(sub.Endpoint) {
		return errors.New("not a known push service")
	}
	enc := base64.RawURLEncoding
	ua, err := enc.DecodeString(strings.TrimRight(sub.P256dh, "="))
	if err != nil {
		return err
	}
	auth, err := enc.DecodeString(strings.TrimRight(sub.Auth, "="))
	if err != nil {
		return err
	}
	plain, _ := json.Marshal(note)
	body, err := pushEncrypt(plain, ua, auth, nil, nil)
	if err != nil {
		return err
	}
	authz, err := v.authorization(sub.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", "3600")
	req.Header.Set("Urgency", "high")
	if topic != "" {
		req.Header.Set("Topic", topic)
	}
	res, err := pushClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(res.Body, 512))
	switch {
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
		return errPushGone
	case res.StatusCode >= 300:
		return fmt.Errorf("push service: %s %s", res.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}

// --- the server's side ------------------------------------------------------

// pushState is the server's VAPID key, made when first needed.
type pushState struct {
	once sync.Once
	v    *vapid
	err  error
}

func (s *phoneServer) vapid() (*vapid, error) {
	s.push.once.Do(func() { s.push.v, s.push.err = loadVAPID() })
	return s.push.v, s.push.err
}

// setPush keeps the subscription of the phone with id; a nil sub ends it.
func (s *phoneServer) setPush(id string, sub *pushSub) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.phones {
		if s.phones[i].ID == id {
			s.phones[i].Push = sub
			return s.savePhones()
		}
	}
	return errors.New("no such phone")
}

// sendPushHook delivers a push; tests replace it.
var sendPushHook = func(v *vapid, sub pushSub, note pushNote, topic string) error {
	return v.sendPush(sub, note, topic)
}

// notifyPhones pushes note to every phone that asked for notes of its
// state, off the calling thread. A subscription its service no longer knows
// is forgotten.
func (s *phoneServer) notifyPhones(note pushNote, topic string) {
	finished := note.State == "done" || note.State == "error"
	s.mu.Lock()
	type target struct {
		id  string
		sub pushSub
	}
	var targets []target
	for _, p := range s.phones {
		if p.Push != nil && (!finished || p.Push.Finished) {
			targets = append(targets, target{p.ID, *p.Push})
		}
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	v, err := s.vapid()
	if err != nil {
		log.Printf("phone push: %v", err)
		return
	}
	for _, t := range targets {
		go func() {
			err := sendPushHook(v, t.sub, note, topic)
			if errors.Is(err, errPushGone) {
				s.mu.Lock()
				for i := range s.phones {
					if s.phones[i].ID == t.id && s.phones[i].Push != nil && s.phones[i].Push.Endpoint == t.sub.Endpoint {
						s.phones[i].Push = nil
						_ = s.savePhones()
					}
				}
				s.mu.Unlock()
			} else if err != nil {
				log.Printf("phone push: %v", err)
			}
		}()
	}
}

func (s *phoneServer) handlePushGet(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	v, err := s.vapid()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	out := map[string]any{"key": v.pub, "on": p.Push != nil}
	if p.Push != nil {
		// The phone's own endpoint, so that it can tell when its browser
		// replaced the subscription.
		out["endpoint"], out["finished"] = p.Push.Endpoint, p.Push.Finished
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (s *phoneServer) handlePushSet(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	var body struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Finished bool `json:"finished"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&body); err != nil {
		jsonError(w, http.StatusBadRequest, "invalid request")
		return
	}
	sub := pushSub{Endpoint: body.Endpoint, P256dh: body.Keys.P256dh, Auth: body.Keys.Auth, Finished: body.Finished}
	if err := checkPushSub(sub); err != nil {
		jsonError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.setPush(p.ID, &sub); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *phoneServer) handlePushDelete(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	if err := s.setPush(p.ID, nil); err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePushTest sends this phone a notification now, to see that they
// arrive.
func (s *phoneServer) handlePushTest(w http.ResponseWriter, r *http.Request, p pairedPhone) {
	if p.Push == nil {
		jsonError(w, http.StatusConflict, "notifications are off on this phone")
		return
	}
	v, err := s.vapid()
	if err != nil {
		jsonError(w, http.StatusInternalServerError, err.Error())
		return
	}
	note := pushNote{Title: "Larik", Body: "Notifications work. You’ll get one when an agent needs you."}
	if err := sendPushHook(v, *p.Push, note, "test"); err != nil {
		if errors.Is(err, errPushGone) {
			_ = s.setPush(p.ID, nil)
			jsonError(w, http.StatusGone, "this phone’s subscription has ended; turn notifications on again")
			return
		}
		jsonError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// pushPane tells paired phones that a program in a session needs the user,
// or finished. machine and sid name the session as the app does.
func (a *App) pushPane(machine, sid, title, body, state string, seen bool, lastInput time.Time) {
	if a.phone == nil {
		return
	}
	// Someone looking at the pane and typing in it is at the computer.
	if seen && time.Since(lastInput) < 2*time.Minute {
		return
	}
	if state != "blocked" && !lastInput.IsZero() && time.Since(lastInput) < 8*time.Second {
		return
	}
	a.phone.notifyPhones(pushNote{Title: title, Body: body, Machine: machine, SID: sid, State: state}, pushTopic(sid))
}

// pushTopic is a session's Topic: at most 32 characters of base64url.
func pushTopic(sid string) string {
	t := base64.RawURLEncoding.EncodeToString([]byte(sid))
	if len(t) > 32 {
		t = t[:32]
	}
	return t
}

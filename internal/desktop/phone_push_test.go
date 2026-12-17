package desktop

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	ps "larik/internal/status"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example of RFC 8291, Appendix A, byte for byte.
func TestPushEncryptMatchesRFC8291(t *testing.T) {
	server, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	if got := base64.RawURLEncoding.EncodeToString(server.PublicKey().Bytes()); got != "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8" {
		t.Fatalf("server public key %s", got)
	}
	ua := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	out, err := pushEncrypt([]byte("When I grow up, I want to be a watermelon"), ua, b64(t, "BTBZMqHH6r4Tts7J_aSIgg"), b64(t, "DGv6ra1nlYgDCS1FRnbzlw"), server)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := base64.RawURLEncoding.EncodeToString(out); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// The VAPID header is a JWT for the push service's origin, signed with the
// key the phone was given.
func TestVAPIDAuthorizationIsSignedForTheService(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	v, err := loadVAPID()
	if err != nil {
		t.Fatal(err)
	}
	again, _ := loadVAPID()
	if again.pub != v.pub {
		t.Fatal("the VAPID key was made anew instead of kept")
	}
	h, err := v.authorization("https://web.push.apple.com/QGuQyavXutnMrQ", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tk, k, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || k != v.pub {
		t.Fatalf("header %q", h)
	}
	parts := strings.Split(tk, ".")
	var claims struct {
		Aud string
		Exp int64
		Sub string
	}
	_ = json.Unmarshal(b64(t, parts[1]), &claims)
	if claims.Aud != "https://web.push.apple.com" || claims.Sub != pushSubject || claims.Exp <= time.Now().Unix() || claims.Exp > time.Now().Add(24*time.Hour).Unix() {
		t.Fatalf("claims %+v", claims)
	}
	sig := b64(t, parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&v.key.PublicKey, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
}

func TestPushGoesOnlyToKnownServices(t *testing.T) {
	for endpoint, want := range map[string]bool{
		"https://web.push.apple.com/abc":                    true,
		"https://fcm.googleapis.com/fcm/send/abc":           true,
		"https://updates.push.services.mozilla.com/wpush/2": true,
		"https://wns2-par02p.notify.windows.com/w/?token=x": true,
		"http://web.push.apple.com/abc":                     false,
		"https://evil.example/abc":                          false,
		"https://web.push.apple.com.evil.example/abc":       false,
		"https://notpush.apple.com/abc":                     false,
		"https://user@web.push.apple.com/abc":               false,
		"https://192.168.1.1/abc":                           false,
	} {
		if got := pushEndpointAllowed(endpoint); got != want {
			t.Errorf("%s: %v", endpoint, got)
		}
	}
}

// A push is posted encrypted and signed; a subscription the service no
// longer knows comes back as errPushGone.
func TestSendPushPostsToTheService(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	v, _ := loadVAPID()
	phone, _ := ecdh.P256().GenerateKey(nil)
	status := http.StatusCreated
	var got *http.Request
	var body int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		n, _ := r.Body.Read(make([]byte, 4096))
		body = n
		w.WriteHeader(status)
	}))
	defer srv.Close()
	oldHosts, oldClient := pushHosts, pushClient
	pushHosts, pushClient = []string{"127.0.0.1"}, srv.Client()
	defer func() { pushHosts, pushClient = oldHosts, oldClient }()

	sub := pushSub{Endpoint: srv.URL + "/push/abc", P256dh: base64.RawURLEncoding.EncodeToString(phone.PublicKey().Bytes()), Auth: "BTBZMqHH6r4Tts7J_aSIgg"}
	if err := checkPushSub(sub); err != nil {
		t.Fatal(err)
	}
	if err := v.sendPush(sub, pushNote{Title: "Claude needs you", Body: "in larik"}, "t1"); err != nil {
		t.Fatal(err)
	}
	if got.Header.Get("Content-Encoding") != "aes128gcm" || got.Header.Get("TTL") == "" || got.Header.Get("Topic") != "t1" ||
		!strings.HasPrefix(got.Header.Get("Authorization"), "vapid t=") || body < 86+17 {
		t.Fatalf("request %v, %d bytes", got.Header, body)
	}
	status = http.StatusGone
	if err := v.sendPush(sub, pushNote{Title: "x"}, ""); !errors.Is(err, errPushGone) {
		t.Fatalf("410: %v", err)
	}
}

type sentPush struct {
	sub   pushSub
	note  pushNote
	topic string
}

func capturePushes(t *testing.T, result error) (func() []sentPush, *sync.WaitGroup) {
	var mu sync.Mutex
	var wg sync.WaitGroup
	var sent []sentPush
	old := sendPushHook
	sendPushHook = func(_ *vapid, sub pushSub, note pushNote, topic string) error {
		defer wg.Done()
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, sentPush{sub, note, topic})
		return result
	}
	t.Cleanup(func() { sendPushHook = old })
	return func() []sentPush { mu.Lock(); defer mu.Unlock(); return append([]sentPush(nil), sent...) }, &wg
}

// A phone turns notifications on and off through the API; a program that
// waits reaches it, one that finishes only if it asked; and the computer's
// user typing in the pane they look at gets no push.
func TestPhonePushSubscribesAndFollowsTheRules(t *testing.T) {
	s := phoneTestServer(t)
	a := &App{phone: s}
	s.a = a
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	token, err := s.pair(must(s.openPairing()).Code, "iPhone")
	if err != nil {
		t.Fatal(err)
	}
	do := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		req.Header.Set("X-Larik", "1")
		req.AddCookie(&http.Cookie{Name: phoneCookie, Value: token})
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	var state struct {
		Key string
		On  bool
	}
	_ = json.NewDecoder(do("GET", "/api/push", "").Body).Decode(&state)
	if len(b64(t, state.Key)) != 65 || state.On {
		t.Fatalf("state %+v", state)
	}
	phone, _ := ecdh.P256().GenerateKey(nil)
	p256 := base64.RawURLEncoding.EncodeToString(phone.PublicKey().Bytes())
	if res := do("POST", "/api/push", `{"endpoint":"https://evil.example/x","keys":{"p256dh":"`+p256+`","auth":"BTBZMqHH6r4Tts7J_aSIgg"}}`); res.StatusCode != 400 {
		t.Fatalf("unknown service accepted: %d", res.StatusCode)
	}
	if res := do("POST", "/api/push", `{"endpoint":"https://web.push.apple.com/abc","keys":{"p256dh":"`+p256+`","auth":"BTBZMqHH6r4Tts7J_aSIgg"}}`); res.StatusCode != 204 {
		t.Fatalf("subscribe: %d", res.StatusCode)
	}
	if l := s.list(); !l[0].Notifications || l[0].Push != nil {
		t.Fatalf("list shows %+v", l[0])
	}

	sent, wg := capturePushes(t, nil)
	push := func(state string, seen bool, input time.Time) {
		wg.Add(1)
		a.pushPane("local", "c0c334c936b5", "Claude needs you", "in larik", state, seen, input)
	}
	push(string(ps.Blocked), false, time.Now())
	wg.Wait()
	if got := sent(); len(got) != 1 || got[0].note.SID != "c0c334c936b5" || got[0].note.Machine != "local" || got[0].sub.Endpoint != "https://web.push.apple.com/abc" {
		t.Fatalf("sent %+v", got)
	}
	// Not asked for finished programs; the person at the computer typing in
	// the pane they look at; a result right after typing: none of these.
	a.pushPane("local", "s", "t", "b", string(ps.Done), false, time.Time{})
	a.pushPane("local", "s", "t", "b", string(ps.Blocked), true, time.Now().Add(-30*time.Second))
	_ = do("POST", "/api/push", `{"endpoint":"https://web.push.apple.com/abc","keys":{"p256dh":"`+p256+`","auth":"BTBZMqHH6r4Tts7J_aSIgg"},"finished":true}`)
	a.pushPane("local", "s", "t", "b", string(ps.Error), false, time.Now().Add(-2*time.Second))
	time.Sleep(50 * time.Millisecond)
	if n := len(sent()); n != 1 {
		t.Fatalf("%d pushes, want 1", n)
	}
	// Asked for finished ones now; one that walked away from the pane is
	// told even of a pane in view.
	push(string(ps.Done), false, time.Time{})
	push(string(ps.Blocked), true, time.Now().Add(-5*time.Minute))
	wg.Wait()
	if n := len(sent()); n != 3 {
		t.Fatalf("%d pushes, want 3", n)
	}

	if res := do("DELETE", "/api/push", ""); res.StatusCode != 204 || s.list()[0].Notifications {
		t.Fatalf("unsubscribe: %d", res.StatusCode)
	}
}

// A subscription its push service no longer knows is forgotten.
func TestPhonePushForgetsAGoneSubscription(t *testing.T) {
	s := phoneTestServer(t)
	a := &App{phone: s}
	_, _ = s.pair(must(s.openPairing()).Code, "iPhone")
	phone, _ := ecdh.P256().GenerateKey(nil)
	_ = s.setPush(s.phones[0].ID, &pushSub{Endpoint: "https://web.push.apple.com/abc", P256dh: base64.RawURLEncoding.EncodeToString(phone.PublicKey().Bytes()), Auth: "BTBZMqHH6r4Tts7J_aSIgg"})
	_, wg := capturePushes(t, errPushGone)
	wg.Add(1)
	a.pushPane("local", "s", "t", "b", string(ps.Blocked), false, time.Time{})
	wg.Wait()
	for range 100 {
		if !s.list()[0].Notifications {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the gone subscription was kept")
}

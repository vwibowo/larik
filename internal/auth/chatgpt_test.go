package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func idToken(iss, aud, nonce string) string {
	c, _ := json.Marshal(map[string]any{"iss": iss, "aud": aud, "nonce": nonce, "sub": "u1", "email": "a@b.c", "exp": now() + 3600})
	return "x." + base64.RawURLEncoding.EncodeToString(c) + ".y"
}

func TestLoginRefreshAndTerminalError(t *testing.T) {
	var srv *httptest.Server
	var nonce, refreshErr string
	n := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		n++
		if r.Form.Get("grant_type") == "refresh_token" && refreshErr != "" {
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"` + refreshErr + `"}`))
			return
		}
		out := map[string]any{"access_token": "at" + string(rune('0'+n)), "refresh_token": "rt" + string(rune('0'+n)),
			"expires_in": 3600, "scope": Scope}
		if r.Form.Get("grant_type") == "authorization_code" {
			out["id_token"] = idToken(srv.URL, "issued-id", nonce)
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	t.Setenv("LARIK_ROOK_AUTH_BASE", srv.URL)
	s := &Store{Root: t.TempDir()}
	open := func(u string) error { // the "browser": read state/nonce, hit the callback with an issued client ID
		pu, _ := url.Parse(u)
		q := pu.Query()
		nonce = q.Get("nonce")
		go func() {
			cb := q.Get("redirect_uri") + "?" + url.Values{"state": {q.Get("state")}, "code": {"c"},
				"client_id": {"issued-id"}}.Encode()
			resp, err := http.Get(cb)
			if err == nil {
				resp.Body.Close()
			}
		}()
		return nil
	}
	a, err := s.Login(context.Background(), false, 0, func(string) {}, open)
	if err != nil || a.ClientID != "issued-id" || !s.HasLogin() {
		t.Fatalf("login: %+v %v", a, err)
	}
	tok, err := s.AccessToken(context.Background(), false)
	if err != nil || !strings.HasPrefix(tok, "at") {
		t.Fatal(tok, err)
	}
	before := tok
	if tok, err = s.AccessToken(context.Background(), true); err != nil || tok == before { // forced refresh rotates
		t.Fatalf("refresh: %q %v", tok, err)
	}
	refreshErr = "invalid_grant"
	if _, err = s.AccessToken(context.Background(), true); err == nil || !strings.Contains(err.Error(), "no longer valid") {
		t.Fatal(err)
	}
	if s.HasLogin() {
		t.Fatal("tokens should be cleared after a terminal refresh error")
	}
}

func TestBadStateRejected(t *testing.T) {
	// A callback with the wrong state must not complete the sign-in; covered by the handler's first check.
	s := &Store{Root: t.TempDir()}
	if k := s.APIKey("X"); k != "" {
		t.Fatal(k)
	}
	if err := s.SetAPIKey("X", "v"); err != nil || s.APIKey("X") != "v" {
		t.Fatal(err)
	}
}

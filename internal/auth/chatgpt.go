package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	DynamicClientID = "dynamic_agent_client"
	Resource        = "https://api.openai.com/v1"
	PlanScope       = "chatgpt.tokens.use.direct"
	Scope           = "openid profile email offline_access resource.invoke " + PlanScope
	CallbackPath    = "/auth/callback"
	DefaultPort     = 1455
	AgentName       = "larik-rook"
	refreshMargin   = 300 // refresh this long before expiry so no request starts with a token about to lapse
)

// Refresh errors after which the token set is unusable.
var terminal = map[string]bool{"invalid_grant": true, "invalid_refresh_token": true, "token_expired": true,
	"refresh_token_expired": true, "refresh_token_invalidated": true, "refresh_token_reused": true}

// AuthBase is the issuer; $LARIK_ROOK_AUTH_BASE overrides it for tests.
func AuthBase() string {
	if v := os.Getenv("LARIK_ROOK_AUTH_BASE"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://auth.openai.com"
}

func b64url(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func randToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return b64url(b)
}

func postForm(ctx context.Context, endpoint string, v url.Values) (map[string]any, int, error) {
	req, _ := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "larik-rook")
	resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out, resp.StatusCode, nil
}

func errorCode(m map[string]any) string {
	switch e := m["error"].(type) {
	case string:
		return e
	case map[string]any:
		if c, ok := e["code"].(string); ok {
			return c
		}
		s, _ := e["type"].(string)
		return s
	}
	s, _ := m["code"].(string)
	return s
}

func jwtClaims(tok string) (map[string]any, error) {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return nil, errors.New("malformed ID token")
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil, errors.New("malformed ID token")
	}
	var c map[string]any
	return c, json.Unmarshal(b, &c)
}

// apply replaces access token, expiry, scopes and the rotated refresh token together.
func apply(a *Account, t map[string]any) error {
	at, _ := t["access_token"].(string)
	rt, _ := t["refresh_token"].(string)
	exp, _ := t["expires_in"].(float64)
	if at == "" || rt == "" || exp == 0 {
		return errors.New("token response is missing access_token, refresh_token or expires_in")
	}
	scopes := strings.Fields(fmt.Sprint(t["scope"]))
	if t["scope"] == nil || len(scopes) == 0 {
		scopes = a.Scopes
	}
	a.AccessToken, a.RefreshToken, a.ExpiresAt, a.Scopes = at, rt, now()+exp, scopes
	a.PlanUsage = false
	for _, s := range scopes {
		a.PlanUsage = a.PlanUsage || s == PlanScope
	}
	if id, _ := t["id_token"].(string); id != "" {
		a.IDToken = id
	}
	return nil
}

// AccessToken returns a valid token, refreshing near expiry (or when force is set).
func (s *Store) AccessToken(ctx context.Context, force bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a := s.Active()
	if a == nil || a.RefreshToken == "" {
		return "", ErrNeedLogin
	}
	if !force && a.ExpiresAt-refreshMargin > now() {
		return a.AccessToken, nil
	}
	seen := a.AccessToken
	unlock, err := s.lockContext(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	f, err := s.load() // another process may have refreshed while we waited for the lock
	if err != nil {
		return "", err
	}
	a = f.Accounts[f.Active]
	if a == nil || a.RefreshToken == "" {
		return "", ErrNeedLogin
	}
	if a.ExpiresAt-refreshMargin > now() && (!force || a.AccessToken != seen) {
		return a.AccessToken, nil
	}
	tok, status, err := postForm(ctx, AuthBase()+"/api/accounts/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "client_id": {a.ClientID}, "refresh_token": {a.RefreshToken},
		"resource": {Resource}}) // no scope: keep the grant
	if err != nil {
		return "", fmt.Errorf("token refresh failed (%w)", err)
	}
	if status >= 400 {
		code := errorCode(tok)
		if terminal[code] {
			a.AccessToken, a.RefreshToken, a.IDToken, a.ExpiresAt = "", "", "", 0
			_ = s.save(f)
			return "", fmt.Errorf("the ChatGPT sign-in is no longer valid (%s); run `larik-rook login`", code)
		}
		return "", fmt.Errorf("token refresh failed (HTTP %d, %s)", status, code)
	}
	if err := apply(a, tok); err != nil {
		return "", err
	}
	return a.AccessToken, s.save(f)
}

// Login runs the browser sign-in. notify receives the URL to open; open may be nil to only print it.
func (s *Store) Login(ctx context.Context, newAccount bool, port int, notify func(string), open func(string) error) (*Account, error) {
	host, err := s.HostID()
	if err != nil {
		return nil, err
	}
	existing := s.Active()
	if newAccount {
		existing = nil
	}
	reauth := existing != nil && existing.ClientID != ""
	clientID := DynamicClientID
	if reauth {
		clientID = existing.ClientID
	}
	verifier, state, nonce := randToken(32), randToken(32), randToken(32)
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		if ln, err = net.Listen("tcp", "127.0.0.1:0"); err != nil { // only the port may vary
			return nil, err
		}
	}
	redirect := fmt.Sprintf("http://127.0.0.1:%d%s", ln.Addr().(*net.TCPAddr).Port, CallbackPath) // never "localhost"
	got := make(chan url.Values, 1)
	mux := http.NewServeMux()
	mux.HandleFunc(CallbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		msg, code := "Signed in. You can close this window and return to the terminal.", 200
		switch {
		case q.Get("state") != state: // validate state before anything else
			http.Error(w, "This sign-in link does not match the pending sign-in.", 400)
			return
		case q.Get("error") != "":
			msg, code = "ChatGPT was not connected. You can close this window.", 400
		case q.Get("code") == "":
			msg, code = "The callback did not contain an authorization code.", 400
			q = url.Values{"error": {"missing_code"}}
		}
		w.WriteHeader(code)
		fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><body style='font-family:system-ui;padding:3em'><p>%s</p>", msg)
		select {
		case got <- q:
		default:
		}
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	defer srv.Close()

	p := url.Values{"client_id": {clientID}, "response_type": {"code"}, "redirect_uri": {redirect}, "scope": {Scope},
		"resource": {Resource}, "state": {state}, "nonce": {nonce}, "code_challenge_method": {"S256"},
		"code_challenge": {b64url(sha256Sum(verifier))}, "ext_agent_host_id": {host}}
	if reauth {
		if existing.Email != "" {
			p.Set("login_hint", existing.Email)
		}
	} else {
		p.Set("agent_name_hint", AgentName) // first registration only
	}
	u := AuthBase() + "/api/accounts/authorize?" + p.Encode()
	notify("Continue with ChatGPT in your browser. If it does not open, visit:\n" + u)
	if open != nil {
		_ = open(u)
	}
	var q url.Values
	select {
	case q = <-got:
	case <-ctx.Done():
		return nil, errors.New("sign-in cancelled")
	case <-time.After(10 * time.Minute):
		return nil, errors.New("timed out waiting for the browser sign-in")
	}
	if e := q.Get("error"); e != "" {
		return nil, fmt.Errorf("ChatGPT sign-in was not completed (%s)", e)
	}
	issued := q.Get("client_id")
	if reauth {
		if issued != "" && issued != clientID {
			return nil, errors.New("the callback returned a different client ID than this registration; not saved")
		}
		issued = clientID
	} else if issued == "" || issued == DynamicClientID {
		return nil, errors.New("registration incomplete: the callback did not contain an issued client ID")
	}
	tok, status, err := postForm(ctx, AuthBase()+"/api/accounts/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "client_id": {issued}, "code": {q.Get("code")},
		"code_verifier": {verifier}, "redirect_uri": {redirect}, "resource": {Resource}})
	if err != nil {
		return nil, err
	}
	if status >= 400 {
		return nil, fmt.Errorf("code exchange failed (HTTP %d, %s); run `larik-rook login` again", status, errorCode(tok))
	}
	idt, _ := tok["id_token"].(string)
	if idt == "" {
		return nil, errors.New("token response did not contain an ID token")
	}
	claims, err := checkIDToken(idt, issued, nonce)
	if err != nil {
		return nil, err
	}
	sub := claims["sub"].(string)
	if reauth && existing.Subject != "" && sub != existing.Subject {
		return nil, errors.New("signed in as a different account; use `larik-rook login --new-account` to add it")
	}
	unlock, err := s.lockContext(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	a := f.Accounts[sub]
	if a == nil {
		a = &Account{}
	}
	a.Subject, a.ClientID, a.HostID = sub, issued, host
	a.Email, _ = claims["email"].(string)
	a.Issuer, _ = claims["iss"].(string)
	if err := apply(a, tok); err != nil {
		return nil, err
	}
	f.Accounts[sub], f.Active = a, sub
	return a, s.save(f)
}

// checkIDToken validates claims only: the token arrives straight from the token endpoint over TLS, which OpenID
// Connect Core 3.1.3.7 accepts in place of checking the signature.
func checkIDToken(tok, clientID, nonce string) (map[string]any, error) {
	c, err := jwtClaims(tok)
	if err != nil {
		return nil, err
	}
	if c["iss"] != AuthBase() {
		return nil, errors.New("ID token issuer does not match")
	}
	okAud := false
	switch a := c["aud"].(type) {
	case string:
		okAud = a == clientID
	case []any:
		for _, x := range a {
			okAud = okAud || x == clientID
		}
	}
	if !okAud {
		return nil, errors.New("ID token audience does not match the issued client ID")
	}
	if exp, _ := c["exp"].(float64); exp < now()-60 {
		return nil, errors.New("ID token has expired")
	}
	if c["nonce"] != nonce {
		return nil, errors.New("ID token nonce does not match this sign-in")
	}
	if sub, _ := c["sub"].(string); sub == "" {
		return nil, errors.New("ID token has no subject")
	}
	return c, nil
}

func sha256Sum(s string) []byte { h := sha256.Sum256([]byte(s)); return h[:] }

// Logout revokes the refresh token, then clears the tokens (keeping the issued client ID and host ID).
// It reports whether revocation was confirmed; the local tokens are cleared either way.
func (s *Store) Logout(ctx context.Context) (bool, error) {
	unlock, err := s.lockContext(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	f, err := s.load()
	if err != nil {
		return false, err
	}
	a := f.Accounts[f.Active]
	if a == nil || a.RefreshToken == "" {
		return true, nil
	}
	revoked := false
	for attempt := 0; attempt < 3 && !revoked; attempt++ {
		req, _ := http.NewRequestWithContext(ctx, "GET", AuthBase()+"/.well-known/openid-configuration", nil)
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			var cfg struct {
				Revocation string `json:"revocation_endpoint"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&cfg)
			resp.Body.Close()
			if cfg.Revocation != "" {
				_, status, err := postForm(ctx, cfg.Revocation, url.Values{"token": {a.RefreshToken},
					"token_type_hint": {"refresh_token"}, "client_id": {a.ClientID}})
				revoked = err == nil && status < 300
				if err == nil && status >= 400 && status < 500 {
					break // retrying a client error cannot help
				}
			}
		}
		time.Sleep(time.Duration(attempt+1) * time.Second)
	}
	a.AccessToken, a.RefreshToken, a.IDToken, a.ExpiresAt = "", "", "", 0
	return revoked, s.save(f)
}

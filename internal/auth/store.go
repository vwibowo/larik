// Package auth stores credentials (0600) and implements Sign in with ChatGPT, OpenAI's documented flow for
// locally run apps (developers.openai.com/siwc/token-sharing-open-source). Tokens are never logged.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/google/uuid"
)

// Account is one signed-in ChatGPT account.
type Account struct {
	Subject      string   `json:"subject"`
	Email        string   `json:"email,omitempty"`
	Issuer       string   `json:"issuer,omitempty"`
	ClientID     string   `json:"client_id"`
	HostID       string   `json:"ext_agent_host_id,omitempty"`
	AccessToken  string   `json:"access_token,omitempty"`
	RefreshToken string   `json:"refresh_token,omitempty"`
	IDToken      string   `json:"id_token,omitempty"`
	ExpiresAt    float64  `json:"expires_at,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
	PlanUsage    bool     `json:"plan_usage"`
}

type file struct {
	Active   string              `json:"active"`
	Accounts map[string]*Account `json:"accounts"`
	APIKeys  map[string]string   `json:"api_keys,omitempty"`
}

// Store is auth.json under Root.
type Store struct{ Root string }

// ErrNeedLogin means there are no usable credentials.
var ErrNeedLogin = errors.New("not signed in with ChatGPT; run `larik-rook login`")

func (s *Store) path() string { return filepath.Join(s.Root, "auth.json") }

func (s *Store) load() (*file, error) {
	f := &file{Accounts: map[string]*Account{}}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, err
	}
	if f.Accounts == nil {
		f.Accounts = map[string]*Account{}
	}
	return f, nil
}

func (s *Store) save(f *file) error {
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(f, "", " ")
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

// lock serializes refreshes across processes: refresh tokens rotate, and a race would invalidate one.
func (s *Store) lock() (func(), error) { return s.lockContext(context.Background()) }

func (s *Store) lockContext(ctx context.Context) (unlock func(), err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Root, "auth.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	timer := time.NewTicker(10 * time.Millisecond)
	defer timer.Stop()
	for {
		if err := ctx.Err(); err != nil {
			f.Close()
			return nil, err
		}
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN); f.Close() }, nil
}

// Active returns the active account, or nil.
func (s *Store) Active() *Account {
	f, err := s.load()
	if err != nil || f.Active == "" {
		return nil
	}
	return f.Accounts[f.Active]
}

// HasLogin reports whether a refreshable plan sign-in exists.
func (s *Store) HasLogin() bool {
	a := s.Active()
	return a != nil && a.RefreshToken != "" && a.PlanUsage
}

// HostID is a stable per-install urn:uuid created on first use.
func (s *Store) HostID() (string, error) {
	p := filepath.Join(s.Root, "host_id")
	if b, err := os.ReadFile(p); err == nil && len(b) > 9 {
		return string(b[:len(b)-1]), nil
	}
	if err := os.MkdirAll(s.Root, 0o700); err != nil {
		return "", err
	}
	id := "urn:uuid:" + uuid.NewString()
	return id, os.WriteFile(p, []byte(id+"\n"), 0o600)
}

// APIKey returns a saved key by env-var name (OPENAI_API_KEY, ...).
func (s *Store) APIKey(name string) string {
	f, err := s.load()
	if err != nil {
		return ""
	}
	return f.APIKeys[name]
}

// SetAPIKey saves a key; empty value removes it.
func (s *Store) SetAPIKey(name, value string) error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	if f.APIKeys == nil {
		f.APIKeys = map[string]string{}
	}
	if value == "" {
		delete(f.APIKeys, name)
	} else {
		f.APIKeys[name] = value
	}
	return s.save(f)
}

func now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

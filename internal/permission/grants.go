package permission

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"mvdan.cc/sh/v3/syntax"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// SetGrantFile attaches only this saved session's grants. A fork must use
// its own path. Personal permission configuration is never modified.
func (c *Checker) SetGrantFile(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.grantFile = path
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved struct {
		Exact  map[string]bool
		Scopes []string
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	c.grants = saved.Exact
	c.rules.Allow = append(c.rules.Allow, saved.Scopes...)
	c.sessionScopes = saved.Scopes
	return nil
}
func (c *Checker) exactKey(call Call) string {
	h := sha256.New()
	h.Write([]byte(c.cwd))
	h.Write([]byte(call.Tool))
	if call.Tool == "bash" {
		h.Write([]byte(Subject(call.Tool, call.Input)))
	} else {
		var value any
		if json.Unmarshal(call.Input, &value) == nil {
			data, _ := json.Marshal(value)
			h.Write(data)
		} else {
			h.Write(call.Input)
		}
	}
	// Parse quoted script paths rather than splitting shell text. Hash full
	// content, including scripts larger than the former 1 MB cutoff.
	tree, err := syntax.NewParser().Parse(strings.NewReader(Subject(call.Tool, call.Input)), "")
	if err == nil {
		syntax.Walk(tree, func(n syntax.Node) bool {
			if cmd, ok := n.(*syntax.CallExpr); ok {
				for i, w := range cmd.Args {
					word, ok := literalWord(w)
					if !ok {
						continue
					}
					path := word
					if i == 0 {
						if resolved, e := exec.LookPath(word); e == nil {
							path = resolved
						}
					} else if !filepath.IsAbs(path) {
						path = filepath.Join(c.cwd, path)
					}
					if f, e := os.Open(path); e == nil {
						if info, e := f.Stat(); e == nil && info.Mode().IsRegular() {
							h.Write([]byte(path))
							_, _ = io.Copy(h, f)
						}
						f.Close()
					}
				}
			}
			return true
		})
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (c *Checker) Remember(call Call) error {
	key := c.exactKey(call)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.grants == nil {
		c.grants = map[string]bool{}
	}
	c.grants[key] = true
	if c.grantFile == "" {
		return nil
	}
	data, err := json.Marshal(struct {
		Exact  map[string]bool
		Scopes []string
	}{c.grants, c.sessionScopes})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(c.grantFile), ".grants-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(data)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, c.grantFile)
}

// SetContextPath permits edits of active memory in read-only modes, not history.
func (c *Checker) SetContextPath(path string) {
	c.mu.Lock()
	c.contextPath = filepath.Clean(path)
	c.mu.Unlock()
}

// Restricted shares decisions but can only tighten the current mode.
func (c *Checker) Restricted(mode Mode) *Checker {
	return &Checker{state: c.state, cwd: c.cwd, restriction: mode, strictShell: c.strictShell}
}

// SaveScope persists only a scope explicitly displayed and approved by the user.
func (c *Checker) SaveScope(rule string) error {
	c.mu.Lock()
	c.sessionScopes = append(c.sessionScopes, rule)
	c.mu.Unlock()
	return c.Remember(Call{Tool: "session-scope", Input: json.RawMessage(`{}`)})
}

// SetSecretPaths protects known credential trees from prompt-free shell reads.
func (c *Checker) SetSecretPaths(paths []string) {
	c.mu.Lock()
	c.secretPaths = append([]string(nil), paths...)
	c.mu.Unlock()
}
func (c *Checker) sensitivePath(arg string) bool {
	if i := strings.IndexByte(arg, '='); i >= 0 {
		arg = arg[i+1:]
	}
	if strings.HasPrefix(arg, "~/") {
		if home, e := os.UserHomeDir(); e == nil {
			arg = filepath.Join(home, arg[2:])
		}
	}
	if !filepath.IsAbs(arg) {
		arg = filepath.Join(c.cwd, arg)
	}
	if resolved, e := filepath.EvalSymlinks(arg); e == nil {
		arg = resolved
	}
	for _, secret := range c.secretPaths {
		if resolved, e := filepath.EvalSymlinks(secret); e == nil {
			secret = resolved
		}
		rel, e := filepath.Rel(secret, arg)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return true
		}
	}
	return false
}

func (c *Checker) SetScratchPath(path string) {
	c.mu.Lock()
	c.scratchPath = filepath.Clean(path)
	c.mu.Unlock()
}
func (c *Checker) runtimeWrite(path string) bool {
	path = c.abs(path)
	if info, e := os.Lstat(path); e == nil && info.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if path == c.contextPath {
		return true
	}
	return c.scratchPath != "" && (&Checker{cwd: c.scratchPath}).shellPath(path)
}

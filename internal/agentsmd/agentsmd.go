// Package agentsmd finds the instruction files for a session. The person's own ~/.larik-rook/AGENTS.md always
// loads. A project's AGENTS.md is repository content, which is untrusted input, so it loads only from a folder the
// person has trusted (`larik-rook trust`, or /trust in the interface).
package agentsmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// maxBytes keeps one file from filling the context.
const maxBytes = 32 << 10

// Result is what to put in the first message, and what was found but left out.
type Result struct {
	Text    string // the blocks to add to the first message; empty when there is nothing
	Pending string // path of a project AGENTS.md that was found but not trusted
}

// Load reads the person's file and, if its folder is trusted, the project's.
func Load(home, workdir string) Result {
	var blocks []string
	if b, ok := read(filepath.Join(home, "AGENTS.md")); ok {
		blocks = append(blocks, block(filepath.Join(home, "AGENTS.md"), "yours", b))
	}
	var res Result
	if path := Find(workdir); path != "" {
		if Trusted(home, filepath.Dir(path)) {
			if b, ok := read(path); ok {
				blocks = append(blocks, block(path, "project", b))
			}
		} else {
			res.Pending = path
		}
	}
	res.Text = strings.Join(blocks, "\n")
	return res
}

func block(path, owner, body string) string {
	return fmt.Sprintf("<agents_md path=%q owner=%q>\n%s\n</agents_md>", path, owner, strings.TrimSpace(body))
}

func read(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return "", false
	}
	s := string(b)
	if len(s) > maxBytes {
		s = s[:maxBytes] + "\n[cut: the file is longer than 32 KiB]"
	}
	return s, true
}

// Find returns the nearest AGENTS.md from dir upward, stopping at a git root, the home folder or the top.
func Find(dir string) string {
	home, _ := os.UserHomeDir()
	for {
		p := filepath.Join(dir, "AGENTS.md")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return ""
		}
		parent := filepath.Dir(dir)
		if parent == dir || dir == home {
			return ""
		}
		dir = parent
	}
}

func listPath(home string) string { return filepath.Join(home, "trusted.json") }

func trustedList(home string) []string { l, _ := readTrusted(home); return l }
func readTrusted(home string) ([]string, error) {
	var l []string
	b, e := os.ReadFile(listPath(home))
	if os.IsNotExist(e) {
		return l, nil
	}
	if e != nil {
		return nil, e
	}
	if e = json.Unmarshal(b, &l); e != nil {
		return nil, fmt.Errorf("trusted.json is invalid; repair it before changing folder trust")
	}
	return l, nil
}

func canon(dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		return r
	}
	return filepath.Clean(dir)
}

// Trusted reports whether dir was trusted. Only that exact folder counts, not its subfolders or parents.
func Trusted(home, dir string) bool {
	d := canon(dir)
	for _, t := range trustedList(home) {
		if t == d {
			return true
		}
	}
	return false
}

// Trust records dir as trusted.
func Trust(home, dir string) error { return changeTrust(home, dir, true) }

// Untrust removes only the selected exact folder, preserving other trust choices.
func Untrust(home, dir string) error { return changeTrust(home, dir, false) }
func changeTrust(home, dir string, trust bool) error {
	if e := os.MkdirAll(home, 0o700); e != nil {
		return e
	}
	lock, e := os.OpenFile(filepath.Join(home, "trusted.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if e != nil {
		return e
	}
	defer lock.Close()
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); e != nil {
		return e
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	list, e := readTrusted(home)
	if e != nil {
		return e
	}
	d := canon(dir)
	out := []string{}
	for _, p := range list {
		if p != d {
			out = append(out, p)
		}
	}
	if trust {
		out = append(out, d)
	}
	return save(home, out)
}
func save(home string, l []string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	sort.Strings(l)
	b, e := json.MarshalIndent(l, "", " ")
	if e != nil {
		return e
	}
	f, e := os.CreateTemp(home, ".trusted-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0o600); e == nil {
		_, e = f.Write(b)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e == nil {
		e = os.Rename(f.Name(), listPath(home))
	}
	return e
}

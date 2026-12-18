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

func trustedList(home string) []string {
	b, err := os.ReadFile(listPath(home))
	if err != nil {
		return nil
	}
	var l []string
	_ = json.Unmarshal(b, &l)
	return l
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
func Trust(home, dir string) error {
	d := canon(dir)
	l := trustedList(home)
	for _, t := range l {
		if t == d {
			return nil
		}
	}
	return save(home, append(l, d))
}

// Untrust removes dir from the list.
func Untrust(home, dir string) error {
	d, kept := canon(dir), []string{}
	for _, t := range trustedList(home) {
		if t != d {
			kept = append(kept, t)
		}
	}
	return save(home, kept)
}

func save(home string, l []string) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	sort.Strings(l)
	b, _ := json.MarshalIndent(l, "", " ")
	tmp := listPath(home) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, listPath(home))
}

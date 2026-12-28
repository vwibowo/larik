package tui

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
)

// command is one slash command: the list under "/" and /help are both built from this.
type command struct{ name, args, desc string }

var commands = []command{
	{"/help", "", "show commands and shortcuts"},
	{"/model", "[provider/model]", "pick or switch the model (same API type)"},
	{"/provider", "[name]", "start a new session on another provider (agy, claude-code, ...)"},
	{"/resume", "[N]", "pick or continue an earlier session in this folder"},
	{"/fork", "", "go on in a copy of this session"},
	{"/rename", "<title>", "give this session a new title"},
	{"/delete", "", "delete an earlier session of this folder"},
	{"/undo", "", "take back the last turn's file changes"},
	{"/rewind", "", "go back to an earlier message (also: esc esc)"},
	{"/clear", "", "start a new chat; keep provider/model and retain earlier sessions"},
	{"/skills", "", "list the skills you can run as /name"},
	{"/trust", "", "load this folder's AGENTS.md and skills"},
	{"/quit", "", "leave"},
	{"/config", "", "configure larik"},
	{"/reload", "", "restart larik on this session, applying saved settings"},
	{"/sandbox", "[on|off|network ..]", "limit model commands to the project (saved; restart to apply)"},
	{"/env", "[inherit|filter|clean]", "what environment commands see (saved; restart to apply)"},
	{"/approvals", "[match|ask|allow|deny]", "how an agent's permission requests are answered (saved)"},
	{"/messages", "", "select messages for review, copy and actions (ctrl+g / F6)"},
	{"/tools", "", "inspect tool chains and retained command output (ctrl+o)"},
	{"/status", "", "inspect active settings, authority, usage and pending changes"},
	{"/trace", "[full|meta|off]", "open this session's trace in your browser, or set what the next task records"},
	{"/plan", "", "switch to read-only planning (native providers only)"},
	{"/build", "", "switch to implementation and command execution"},
}

// item is one line of the suggestion list. insert replaces the token being completed.
type item struct {
	label, detail, insert string
	// run: choosing it executes the command at once (a slash command that takes no argument).
	run bool
	// dir: a folder, so choosing it keeps completing inside it.
	dir bool
}

// suggest is the list shown above the input while typing "/", "@" or "!".
type suggest struct {
	kind  byte // '/', '@', '!', or 'm' for a model after /model
	from  int  // byte offset in the input where the completed token starts
	items []item
	sel   int
	hint  string
}

const sugRows = 8

// height is the lines the list takes: its rows, plus one for the key hint.
func (s *suggest) height() int {
	if s == nil {
		return 0
	}
	n := min(len(s.items), sugRows) + boolInt(s.hint != "")
	if len(s.items) > 0 {
		n++ // the key hint
	}
	return n
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// compute works out which suggestions the current input calls for; nil when none.
func (m *model) compute() *suggest {
	v := m.ta.Value()
	// Completion works on the end of the text, so only when the cursor is on the last line.
	if v == "" || m.ta.Line() != m.ta.LineCount()-1 {
		return nil
	}
	switch {
	case v[0] == '/' && !strings.ContainsAny(v, " \n"):
		return m.slash(v)
	case strings.HasPrefix(v, "/model ") && !strings.Contains(v[len("/model "):], " "):
		return m.modelArg(v)
	case v[0] == '!':
		return m.bangHist(v)
	}
	if i := strings.LastIndexAny(v, " \n\t") + 1; i < len(v) && v[i] == '@' {
		return m.files(v, i)
	}
	return nil
}

func (m *model) slash(v string) *suggest {
	s := &suggest{kind: '/', from: 0}
	for _, c := range commands {
		if strings.HasPrefix(c.name, strings.ToLower(v)) {
			label := c.name
			if c.args != "" {
				label += " " + c.args
			}
			s.items = append(s.items, item{label: label, detail: c.desc, insert: c.name, run: c.args == ""})
		}
	}
	for _, k := range m.skills() {
		if strings.HasPrefix("/"+k.Name, strings.ToLower(v)) {
			s.items = append(s.items, item{label: "/" + k.Name + " [task]", detail: "skill · " + k.Desc, insert: "/" + k.Name})
		}
	}
	if len(s.items) == 0 {
		return nil
	}
	return s
}

func (m *model) modelArg(v string) *suggest {
	if m.opt.Models == nil {
		return nil
	}
	const p = len("/model ")
	f := strings.ToLower(v[p:])
	s := &suggest{kind: 'm', from: p, hint: "models of this session's API type"}
	for _, c := range m.opt.Models() {
		if strings.Contains(strings.ToLower(c.Spec), f) {
			s.items = append(s.items, item{label: c.Spec, detail: c.Detail, insert: c.Spec, run: true})
		}
	}
	if len(s.items) == 0 {
		return nil
	}
	return s
}

// bangHist offers earlier "!" commands; the hint explains what "!" does, which nothing else would.
func (m *model) bangHist(v string) *suggest {
	s := &suggest{kind: '!', from: 0, hint: "! runs a shell command yourself; the model is told what it printed"}
	seen := map[string]bool{v: true}
	for i := len(m.hist) - 1; i >= 0 && len(s.items) < sugRows; i-- {
		h := m.hist[i]
		if strings.HasPrefix(h, v) && !seen[h] {
			seen[h] = true
			s.items = append(s.items, item{label: h, detail: "earlier", insert: h})
		}
	}
	return s
}

// ---- files for "@" ---------------------------------------------------------------------------------------- //

// skipDir is never searched: huge, generated, or private to tools.
var skipDir = map[string]bool{".git": true, "node_modules": true, "__pycache__": true, ".venv": true,
	"vendor": true, ".idea": true, ".next": true, "target": true, "dist": true, "build": true}

func (m *model) cwd() string {
	if m.opt.Cwd != "" {
		return m.opt.Cwd
	}
	return "."
}

func (m *model) files(v string, at int) *suggest {
	tok := v[at+1:]
	s := &suggest{kind: '@', from: at, hint: "@ names a file or folder for the model to look at"}
	base, rel := m.cwd(), tok
	switch {
	case strings.HasPrefix(tok, "~/"):
		if h, err := os.UserHomeDir(); err == nil {
			base, rel = h, tok[2:]
		}
	case strings.HasPrefix(tok, "/"):
		base, rel = "/", tok[1:]
	}
	lead := tok[:len(tok)-len(rel)] // "~/" or "/" or ""
	if strings.Contains(rel, "/") || rel == "" {
		dir, prefix := filepath.Split(rel)
		s.items = listDir(filepath.Join(base, dir), prefix, lead+dir)
	} else {
		s.items = m.search(rel)
	}
	if len(s.items) == 0 {
		return nil
	}
	return s
}

// listDir lists the entries of dir that start with prefix, folders first. shown is the path as the person typed it.
func listDir(dir, prefix, shown string) []item {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var dirs, files []item
	lp := strings.ToLower(prefix)
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(strings.ToLower(n), lp) || (strings.HasPrefix(n, ".") && !strings.HasPrefix(prefix, ".")) {
			continue
		}
		isDir := e.IsDir()
		if !isDir && e.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(dir, n)); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if isDir {
			if skipDir[n] && prefix == "" {
				continue
			}
			dirs = append(dirs, item{label: shown + n + "/", insert: shown + n + "/", dir: true})
		} else {
			files = append(files, item{label: shown + n, insert: shown + n, detail: size(e)})
		}
	}
	return append(dirs, files...)
}

func size(e fs.DirEntry) string {
	info, err := e.Info()
	if err != nil {
		return ""
	}
	switch n := info.Size(); {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// search finds files and folders under the working folder whose path contains q, best matches first.
func (m *model) search(q string) []item {
	if time.Since(m.idxAt) > 5*time.Second || m.idxRoot != m.cwd() {
		m.idx, m.idxAt, m.idxRoot = walk(m.cwd()), time.Now(), m.cwd()
	}
	lq := strings.ToLower(q)
	type hit struct {
		p     string
		score int
	}
	var hits []hit
	for _, p := range m.idx {
		lp := strings.ToLower(p)
		i := strings.Index(lp, lq)
		if i < 0 {
			continue
		}
		name := strings.TrimSuffix(lp, "/")
		name = name[strings.LastIndex(name, "/")+1:]
		score := len(p)
		if strings.HasPrefix(name, lq) {
			score -= 1000 // the file name starts with what was typed
		} else if strings.Contains(name, lq) {
			score -= 500
		}
		hits = append(hits, hit{p, score})
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score < hits[j].score
		}
		return hits[i].p < hits[j].p
	})
	var out []item
	for _, h := range hits {
		out = append(out, item{label: h.p, insert: h.p, dir: strings.HasSuffix(h.p, "/")})
		if len(out) >= 50 {
			break
		}
	}
	return out
}

// walk lists paths under root (folders end in "/"), bounded so a huge tree cannot stall typing.
func walk(root string) []string {
	const maxEntries, maxDepth = 20000, 6
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		depth := strings.Count(rel, string(filepath.Separator)) + 1
		name := d.Name()
		if d.IsDir() {
			if skipDir[name] || strings.HasPrefix(name, ".") || depth >= maxDepth {
				return fs.SkipDir
			}
			out = append(out, filepath.ToSlash(rel)+"/")
		} else if !strings.HasPrefix(name, ".") {
			out = append(out, filepath.ToSlash(rel))
		}
		if len(out) >= maxEntries {
			return fs.SkipAll
		}
		return nil
	})
	return out
}

// ---- view ------------------------------------------------------------------------------------------------- //

func (s *suggest) view(width int) string {
	if s == nil {
		return ""
	}
	rows := min(len(s.items), sugRows)
	top := max(0, min(s.sel-rows/2, len(s.items)-rows))
	w := 0
	for _, it := range s.items[top : top+rows] {
		w = max(w, lipgloss.Width(it.label))
	}
	w = min(w, max(10, width/2))
	var lines []string
	if s.hint != "" {
		lines = append(lines, dim.Render("  "+s.hint))
	}
	for i := top; i < top+rows; i++ {
		it := s.items[i]
		pad := strings.Repeat(" ", max(0, w-lipgloss.Width(it.label)))
		var line string
		if i == s.sel {
			line = accent.Render("▸ ") + lipgloss.NewStyle().Bold(true).Render(it.label) + pad + "  " + dim.Render(it.detail)
		} else {
			line = "  " + it.label + pad + "  " + dim.Render(it.detail)
		}
		lines = append(lines, lipgloss.NewStyle().MaxWidth(width).Render(line))
	}
	more := ""
	if n := len(s.items) - (top + rows); n > 0 {
		more = " · " + fmt.Sprintf("%d more", n)
	}
	if rows == 0 {
		return strings.Join(lines, "\n")
	}
	lines = append(lines, dim.Render("  ↑↓ choose · tab complete · enter accept · esc close"+more))
	return strings.Join(lines, "\n")
}

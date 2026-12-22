// Package subagents runs bounded read-only workers. Workers never receive a
// shell, write/delete operation, network tool, MCP transport or recursive spawn.
package subagents

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"larik-rook/internal/provider"
)

const MaxFileBytes = 512 << 10
const MaxToolOutput = 12000

type Workspace struct {
	root   *os.Root
	denied []string
}

// NewWorkspace pins the directory root. Absolute/parent paths, all symlinks and
// multiply-linked/special files are rejected. os.Root also prevents escape races.
func NewWorkspace(workdir string, deny []string) (*Workspace, error) {
	abs, e := filepath.EvalSymlinks(workdir)
	if e != nil {
		return nil, errors.New("cannot open the worker workspace")
	}
	abs, e = filepath.Abs(abs)
	if e != nil {
		return nil, e
	}
	if home, e := os.UserHomeDir(); abs == string(filepath.Separator) || (e == nil && abs == home) {
		return nil, errors.New("subagents cannot inspect the filesystem root or the entire home directory")
	}
	root, e := os.OpenRoot(abs)
	if e != nil {
		return nil, errors.New("cannot open the worker workspace")
	}
	w := &Workspace{root: root}
	for _, p := range deny {
		if p == "~" || strings.HasPrefix(p, "~/") {
			home, e := os.UserHomeDir()
			if e != nil {
				root.Close()
				return nil, e
			}
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, strings.TrimPrefix(p, "~/"))
			}
		}
		if !filepath.IsAbs(p) {
			root.Close()
			return nil, errors.New("worker read exclusions must be absolute paths")
		}
		p = filepath.Clean(p)
		if resolved, e := filepath.EvalSymlinks(p); e == nil {
			p = resolved
		}
		if abs == p || strings.HasPrefix(abs, p+string(filepath.Separator)) {
			root.Close()
			return nil, errors.New("worker workspace is inside a protected application/credential path")
		}
		rel, e := filepath.Rel(abs, p)
		if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			w.denied = append(w.denied, filepath.ToSlash(rel))
		}
	}
	return w, nil
}
func (w *Workspace) Close() error { return w.root.Close() }
func protected(name string) bool {
	n := strings.ToLower(name)
	if strings.HasPrefix(n, ".env") {
		return true
	}
	switch n {
	case ".git", ".larik-rook", ".ssh", ".aws", ".gnupg", ".kube", ".azure", ".config", ".docker", ".netrc", ".npmrc", ".pypirc", ".bash_history", ".zsh_history", "auth.json", "credentials.json", "credentials", "id_rsa", "id_dsa", "id_ecdsa", "id_ed25519":
		return true
	}
	for _, suffix := range []string{".pem", ".key", ".p12", ".pfx"} {
		if strings.HasSuffix(n, suffix) {
			return true
		}
	}
	return false
}
func (w *Workspace) allowed(name string) bool {
	if name == "." {
		return true
	}
	if name == "" || strings.ContainsAny(name, "\\\x00") || !fs.ValidPath(name) || filepath.IsAbs(name) {
		return false
	}
	for _, component := range strings.Split(name, "/") {
		if protected(component) {
			return false
		}
	}
	for _, p := range w.denied {
		if name == p || strings.HasPrefix(name, p+"/") {
			return false
		}
	}
	return true
}

// chain records identities before opening, and checks them again afterwards.
// A symlink swap to a denied file is rejected before any contents are read.
func (w *Workspace) chain(name string) ([]os.FileInfo, error) {
	if !w.allowed(name) {
		return nil, errors.New("path is outside the permitted read-only workspace or is protected")
	}
	parts := strings.Split(name, "/")
	infos := make([]os.FileInfo, 0, len(parts))
	for i := range parts {
		info, e := w.root.Lstat(strings.Join(parts[:i+1], "/"))
		if e != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("path is unavailable; worker symlink access is not permitted")
		}
		infos = append(infos, info)
	}
	return infos, nil
}
func (w *Workspace) open(name string, directory bool) (*os.File, error) {
	before, e := w.chain(name)
	if e != nil {
		return nil, e
	}
	last := before[len(before)-1]
	if directory && !last.IsDir() || !directory && !last.Mode().IsRegular() {
		return nil, errors.New("only ordinary files and directories can be inspected")
	}
	f, e := w.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if e != nil {
		return nil, errors.New("path could not be opened for read-only inspection")
	}
	actual, e := f.Stat()
	if e != nil || !os.SameFile(last, actual) {
		f.Close()
		return nil, errors.New("path changed while being opened")
	}
	if st, ok := actual.Sys().(*syscall.Stat_t); ok && !actual.IsDir() && st.Nlink > 1 {
		f.Close()
		return nil, errors.New("worker hard-link access is not permitted")
	}
	after, e := w.chain(name)
	if e != nil || len(after) != len(before) {
		f.Close()
		return nil, errors.New("path changed while being opened")
	}
	for i := range before {
		if !os.SameFile(before[i], after[i]) {
			f.Close()
			return nil, errors.New("path changed while being opened")
		}
	}
	return f, nil
}
func (w *Workspace) read(name string) (string, error) {
	f, e := w.open(name, false)
	if e != nil {
		return "", e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || info.Size() > MaxFileBytes {
		return "", errors.New("file exceeds the 512 KiB worker read limit")
	}
	data, e := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if e != nil || len(data) > MaxFileBytes {
		return "", errors.New("file could not be read within the worker limit")
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		return "", errors.New("worker tools inspect UTF-8 text only")
	}
	return string(data), nil
}
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "\n[truncated]"
}
func decode(raw string, out any) error {
	if len(raw) > 32<<10 {
		return errors.New("tool arguments exceed the worker limit")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if e := dec.Decode(out); e != nil {
		return errors.New("invalid tool arguments")
	}
	var extra any
	if e := dec.Decode(&extra); e != io.EOF {
		return errors.New("expected one arguments object")
	}
	return nil
}

func FileTools() []provider.Tool {
	return []provider.Tool{
		{Name: "read_file", Description: "Read a bounded UTF-8 file inside the workspace, with line numbers. Relative paths only; known credential paths, links, binary and special files are blocked.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "start_line": map[string]any{"type": "integer"}, "lines": map[string]any{"type": "integer"}}, "required": []string{"path"}, "additionalProperties": false}},
		{Name: "list_files", Description: "List ordinary files/directories in one workspace directory. Relative path, default dot. Protected paths and links are omitted.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}}, "additionalProperties": false}},
		{Name: "search_files", Description: "Literal case-sensitive text search in a workspace subtree. Bounded scan and output; narrow path for large repositories.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "query": map[string]any{"type": "string"}}, "required": []string{"query"}, "additionalProperties": false}},
	}
}
func (w *Workspace) Execute(ctx context.Context, call provider.Call) string {
	if e := ctx.Err(); e != nil {
		return "worker file request cancelled"
	}
	text, e := w.execute(ctx, call)
	if e != nil {
		return "read-only tool: " + e.Error()
	}
	return cut(text, MaxToolOutput)
}
func (w *Workspace) execute(ctx context.Context, call provider.Call) (string, error) {
	switch call.Name {
	case "read_file":
		var args struct {
			Path  string `json:"path"`
			Start int    `json:"start_line"`
			Lines int    `json:"lines"`
		}
		if e := decode(call.Arguments, &args); e != nil {
			return "", e
		}
		if args.Start == 0 {
			args.Start = 1
		}
		if args.Lines == 0 {
			args.Lines = 80
		}
		if args.Start < 1 || args.Lines < 1 || args.Lines > 200 {
			return "", errors.New("use start_line >= 1 and lines between 1 and 200")
		}
		data, e := w.read(args.Path)
		if e != nil {
			return "", e
		}
		var out strings.Builder
		scanner := bufio.NewScanner(strings.NewReader(data))
		scanner.Buffer(make([]byte, 4096), MaxFileBytes+1)
		line := 0
		for scanner.Scan() {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			line++
			if line >= args.Start {
				fmt.Fprintf(&out, "%d: %s\n", line, scanner.Text())
				if line-args.Start+1 >= args.Lines || out.Len() > MaxToolOutput {
					break
				}
			}
		}
		return out.String(), scanner.Err()
	case "list_files":
		var args struct {
			Path string `json:"path"`
		}
		if e := decode(call.Arguments, &args); e != nil {
			return "", e
		}
		if args.Path == "" {
			args.Path = "."
		}
		f, e := w.open(args.Path, true)
		if e != nil {
			return "", e
		}
		defer f.Close()
		entries, e := f.ReadDir(1000)
		if e != nil && e != io.EOF {
			return "", errors.New("directory could not be listed")
		}
		var out strings.Builder
		count := 0
		for _, entry := range entries {
			p := path.Join(args.Path, entry.Name())
			if !w.allowed(p) || entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			suffix := ""
			if entry.IsDir() {
				suffix = "/"
			} else if !entry.Type().IsRegular() {
				continue
			}
			fmt.Fprintln(&out, entry.Name()+suffix)
			count++
			if count >= 200 {
				out.WriteString("[listing truncated]\n")
				break
			}
		}
		if len(entries) == 1000 {
			out.WriteString("[directory scan limit reached]\n")
		}
		return out.String(), nil
	case "search_files":
		var args struct{ Path, Query string }
		if e := decode(call.Arguments, &args); e != nil {
			return "", e
		}
		if args.Path == "" {
			args.Path = "."
		}
		if len(args.Query) == 0 || len(args.Query) > 200 {
			return "", errors.New("query must contain 1–200 bytes")
		}
		return w.search(ctx, args.Path, args.Query)

	default:
		return "", errors.New("tool not permitted; workers have only read_file, list_files and search_files")
	}
}

func (w *Workspace) search(ctx context.Context, start, query string) (string, error) {
	var out strings.Builder
	entries, files, bytes, matches := 0, 0, 0, 0
	truncated := false
	stop := errors.New("bounded scan complete")
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		if e := ctx.Err(); e != nil {
			return e
		}
		f, e := w.open(dir, true)
		if e != nil {
			if dir == start {
				return e
			}
			return nil
		}
		defer f.Close()
		for {
			children, readErr := f.ReadDir(128)
			for _, d := range children {
				if e := ctx.Err(); e != nil {
					return e
				}
				entries++
				if entries > 5000 {
					truncated = true
					return stop
				}
				p := path.Join(dir, d.Name())
				if !w.allowed(p) || d.Type()&os.ModeSymlink != 0 {
					continue
				}
				if d.IsDir() {
					if depth < 16 {
						if e := walk(p, depth+1); e != nil {
							return e
						}
					}
					continue
				}
				if !d.Type().IsRegular() {
					continue
				}
				files++
				if files > 300 || bytes >= 8<<20 {
					truncated = true
					return stop
				}
				data, e := w.read(p)
				if e != nil {
					continue
				}
				bytes += len(data)
				for i, line := range strings.Split(data, "\n") {
					if strings.Contains(line, query) {
						fmt.Fprintf(&out, "%s:%d: %s\n", p, i+1, line)
						matches++
						if matches >= 50 || out.Len() > MaxToolOutput {
							truncated = true
							return stop
						}
					}
				}
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				return errors.New("directory scan unavailable")
			}
		}
		return nil
	}
	if e := walk(start, 0); e != nil && e != stop {
		return "", errors.New("search cancelled or path unavailable")
	}
	if truncated {
		out.WriteString("[search truncated; narrow the path/query]\n")
	}
	if out.Len() == 0 {
		out.WriteString("No matches found within the bounded scan.\n")
	}
	return out.String(), nil
}

package rex

import (
	"path/filepath"
	"strings"
)

// procInfo is what inspect finds of a process.
type procInfo struct {
	name string
	args []string
	dir  string
}

// interpreters run a script named by their first argument, which names
// the program better than they do: node …/codex.js is codex.
var interpreters = map[string]bool{
	"node": true, "bun": true, "deno": true, "python": true, "python3": true,
	"ruby": true, "perl": true, "php": true, "sh": true, "bash": true,
}

// RunScriptMarker begins the script of a program started with `pane open
// terminal --run`. The script is a shell that reports the program's start
// and result and then becomes the user's shell, so the process in the
// foreground is that shell, not the program: the marker lets the server
// see through it.
const RunScriptMarker = "# larik-run\n"

// runWrapper reports whether the process is that script, and the name of
// the program it runs, which is the script's last argument.
func (p procInfo) runWrapper() (name string, ok bool) {
	if len(p.args) >= 6 && p.args[1] == "-c" && strings.HasPrefix(p.args[2], RunScriptMarker) {
		return p.args[5], true
	}
	return "", false
}

// IsRunCommand reports whether a session command is that script.
func IsRunCommand(command []string) bool {
	return len(command) >= 6 && command[1] == "-c" && strings.HasPrefix(command[2], RunScriptMarker)
}

// programName returns the name a process is best known by.
func (p procInfo) programName() string {
	if name, ok := p.runWrapper(); ok {
		return name
	}
	name := strings.TrimPrefix(p.name, "-")
	if len(p.args) > 0 {
		base := strings.TrimPrefix(filepath.Base(p.args[0]), "-")
		if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
			base = strings.TrimSuffix(base, ext)
		}
		if base != "" && len(base) > len(name) && strings.HasPrefix(base, name) {
			// p_comm is cut at 16 bytes.
			name = base
		}
	}
	if interpreters[name] && len(p.args) > 1 {
		for _, a := range p.args[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			script := filepath.Base(a)
			if ext := filepath.Ext(script); ext == ".js" || ext == ".mjs" || ext == ".cjs" || ext == ".ts" || ext == ".py" || ext == ".rb" {
				script = strings.TrimSuffix(script, ext)
			}
			// npm runs …\npm\bin\npm-cli.js where no link names it npm.
			script = strings.TrimSuffix(script, "-cli")
			// node …/bin/codex.js; but node demo/snake.mjs stays node.
			if strings.Contains(filepath.ToSlash(a), "/bin/") || strings.Contains(a, "node_modules") {
				return script
			}
			break
		}
	}
	return name
}

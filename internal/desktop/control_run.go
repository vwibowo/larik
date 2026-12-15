package desktop

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"

	"larik/internal/desktop/rex"
)

const maxRunLength = 8 << 10

// runScript starts a program for `pane open terminal --run`: it reports
// that the program works, runs it, reports whether it succeeded, and then
// becomes the user's shell, so the pane stays open to read from. The
// reports are OSC 7501, which the session server keeps, so a caller can
// wait for them (pane N wait) even from another process. $1 is the program's
// command line and $2 its name. The program runs in a subshell, so that an
// exit or cd in the command line can't skip the report; the trap lets
// Ctrl-C end the program without ending the script.
const runScript = rex.RunScriptMarker + `trap : INT
report() { printf '\033]7501;id=run:app=%s:state=%s:msg=%s\007' "$1" "$2" "$(printf '%s' "$3" | base64 | tr -d '\n')"; }
report "$2" working "$1"
( eval "$1" )
rc=$?
if [ "$rc" -eq 0 ]; then report "$2" done "exited normally"; else report "$2" error "exit status $rc"; fi
exec "${SHELL:-/bin/sh}" -l`

// validateRun checks a command line given to --run.
func validateRun(run string) error {
	switch {
	case strings.TrimSpace(run) == "":
		return errors.New("--run needs a command")
	case len(run) > maxRunLength:
		return errors.New("--run command exceeds 8 KiB")
	case strings.ContainsRune(run, 0):
		return errors.New("--run command contains a NUL byte")
	}
	return nil
}

// runName is what a status calls the program of a command line: its first
// word, as a file name, with only characters a status can carry.
func runName(run string) string {
	fields := strings.Fields(run)
	// Skip variable assignments: FOO=1 make test.
	for len(fields) > 1 && strings.Contains(fields[0], "=") && !strings.ContainsAny(fields[0], `/"'`) {
		fields = fields[1:]
	}
	if len(fields) == 0 {
		return "run"
	}
	name := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return -1
	}, filepath.Base(fields[0]))
	if name == "" {
		return "run"
	}
	if len(name) > 32 {
		name = name[:32]
	}
	return name
}

// runCommand is the command a session runs for a --run command line.
func runCommand(run string) []string {
	return []string{"sh", "-c", runScript, "sh", run, runName(run)}
}

// startRun makes an empty pane a terminal that runs a command line. Where
// there is no sh, the command is typed into the shell instead, and reports
// nothing.
func (a *App) startRun(p *Pane, run string) {
	if runtime.GOOS == "windows" {
		a.startTerminal(p, 0, 0)
		if t := p.terminal(); t != nil {
			t.Send([]byte(run + "\r"))
		}
		return
	}
	a.startTerminalCommand(p, 0, 0, runCommand(run))
	// The pane is not a restored Larik conversation: when the program
	// ends it stays a shell, and when that ends the pane closes.
	p.resumedAgent = false
}

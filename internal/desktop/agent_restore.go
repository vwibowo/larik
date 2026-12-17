package desktop

import (
	"log"
	"os"
	"runtime"
	"strings"
	"time"

	"larik/internal/config"
	"larik/internal/desktop/rex"
	"larik/internal/session"
	sessionstatus "larik/internal/status"
)

// resumableAgentSessions finds the last Larik conversation opened in each
// Desktop terminal. A normal exit releases its status file; a machine restart
// leaves the PID set, so only an interrupted conversation is reopened.
type agentResume struct {
	ID  string
	Dir string
}

func resumableAgentSessions(dataDir string) map[string]agentResume {
	projects, err := session.Index(dataDir, session.IndexOptions{Scratch: true})
	if err != nil {
		return nil
	}
	type candidate struct {
		agent       agentResume
		updated     time.Time
		interrupted bool
	}
	latest := map[string]candidate{}
	for _, project := range projects {
		for _, info := range project.Sessions {
			file, ok := sessionstatus.Read(info.Path)
			if !ok || file.DesktopSession == "" || file.FrontEnd != "tui" {
				continue
			}
			if prior, ok := latest[file.DesktopSession]; ok && !file.Updated.After(prior.updated) {
				continue
			}
			latest[file.DesktopSession] = candidate{
				agent: agentResume{ID: info.ID, Dir: info.Cwd}, updated: file.Updated,
				interrupted: file.PID > 0 && !file.Running(),
			}
		}
	}
	out := map[string]agentResume{}
	for terminal, c := range latest {
		if c.interrupted {
			out[terminal] = c.agent
		}
	}
	return out
}

// knownResumes start again agents that don't report how (OSC 7577) but
// can continue their latest conversation in a directory. A pane whose
// session a restart took while one of these ran in it starts it again,
// in the directory it ran in.
var knownResumes = map[string][]string{
	"claude": {"claude", "--continue"},
	"codex":  {"codex", "resume", "--last"},
}

// paneAgent is the agent of knownResumes running in a pane now, or "".
func paneAgent(p *Pane) string {
	if p.SID == "" || p.info.Idle || p.info.Exited {
		return ""
	}
	if _, ok := knownResumes[p.info.Program]; ok {
		return p.info.Program
	}
	return ""
}

// resumeScript starts a program again: it runs argv ($3 on) through the
// user's login shell, so that its PATH finds the program, without making
// shell source of any element, and then becomes the user's shell, so the
// pane stays open when the program ends. $2 names the program. It shares
// the marker of --run's script, so the session server sees through it.
const resumeScript = rex.RunScriptMarker + `trap : INT
shift 2
case "${SHELL##*/}" in
bash|zsh|sh|dash|ksh) login="${SHELL}" ;;
*) login=/bin/sh ;;
esac
"$login" -lc 'exec "$@"' sh "$@"
exec "${SHELL:-/bin/sh}" -l`

// resumeCommand is the command of a session that starts argv again.
func resumeCommand(argv []string) []string {
	return append([]string{"sh", "-c", resumeScript, "sh", "", runName(argv[0])}, argv...)
}

// startResume makes an empty pane a terminal in dir that starts argv
// again. On Windows, where there is no sh, the command is typed into the
// shell.
func (a *App) startResume(p *Pane, argv []string, dir string, cols, rows int) {
	p.startDir = dir
	if runtime.GOOS == "windows" {
		a.startTerminal(p, cols, rows)
		if t := p.terminal(); t != nil {
			t.Send([]byte(windowsCommandLine(argv) + "\r"))
		}
		return
	}
	a.startTerminalCommand(p, cols, rows, resumeCommand(argv))
	// Once the program ends the pane is the user's shell, not a Larik
	// conversation to replace.
	p.resumedAgent = false
}

// windowsCommandLine quotes argv for a Windows shell, roughly.
func windowsCommandLine(argv []string) string {
	parts := make([]string, len(argv))
	for i, s := range argv {
		if s == "" || strings.ContainsAny(s, " \t\"") {
			s = `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
		}
		parts[i] = s
	}
	return strings.Join(parts, " ")
}

// What a terminal whose session a restart took starts with.
const (
	resumeShell   = iota // the user's shell
	resumeLarik          // a Larik conversation, argv run directly
	resumeProgram        // a program, argv started by startResume
)

type resumeAction struct {
	kind int
	argv []string
	dir  string
}

// resumer decides what the terminals of a restored layout whose sessions
// are gone start with: the Larik conversation interrupted there, then the
// OSC 7577 record of the program that ran there, then an agent of
// knownResumes, else a shell.
type resumer struct {
	enabled bool
	larik   map[string]agentResume
	exe     string
	take    func(sid string) (rex.ResumeRecord, bool)
	// known are the agents of knownResumes started again, by directory:
	// two panes would continue the same conversation.
	known map[string]bool
	// isDir tells a directory of the machine the terminals run on.
	isDir func(string) bool
}

func (a *App) newResumer() *resumer {
	r := &resumer{enabled: prefs.resumeAgentsOn(), take: a.takeResume, known: map[string]bool{}, isDir: isDir}
	if a.isRemote() {
		// Another machine's directories are not here to look at, and
		// this machine's Larik conversations are not its: its programs
		// come back from their records only.
		r.isDir = func(string) bool { return true }
	} else if r.enabled {
		r.larik = resumableAgentSessions(config.DataDir())
		r.exe, _ = os.Executable()
	}
	return r
}

// plan decides for a saved terminal, startDir being where its shell would
// start.
func (r *resumer) plan(s *savedNode, startDir string) resumeAction {
	// The server forgets the record as it gives it, whether or not it is
	// used, as a start that fails is not to be tried again.
	rec, recorded := r.take(s.SID)
	if !r.enabled {
		return resumeAction{}
	}
	if agent, ok := r.larik[s.SID]; ok {
		if r.exe == "" || !r.dirOK(agent.Dir) {
			return resumeAction{}
		}
		return resumeAction{kind: resumeLarik, argv: []string{r.exe, "-resume", agent.ID}, dir: agent.Dir}
	}
	if recorded {
		dir := rec.Cwd
		if dir == "" {
			dir = startDir
		}
		if !r.dirOK(dir) {
			return resumeAction{}
		}
		return resumeAction{kind: resumeProgram, argv: rec.Argv, dir: dir}
	}
	if argv := knownResumes[s.Agent]; argv != nil && r.dirOK(s.Dir) && !r.known[s.Agent+"\x00"+s.Dir] {
		r.known[s.Agent+"\x00"+s.Dir] = true
		return resumeAction{kind: resumeProgram, argv: argv, dir: s.Dir}
	}
	return resumeAction{}
}

// takeResume asks the session server how to start again the program of a
// session it lost, from that program's OSC 7577 record. The server forgets
// the record either way, as a start that fails is not to be tried again.
func (a *App) takeResume(sid string) (rex.ResumeRecord, bool) {
	if a.client == nil || sid == "" {
		return rex.ResumeRecord{}, false
	}
	rec, ok, err := a.client.TakeResume(sid)
	if err != nil {
		log.Printf("asking for the resume record of %s: %v", sid, err)
	}
	return rec, ok && err == nil
}

// dirOK tells a directory of the machine the terminals run on.
func (r *resumer) dirOK(path string) bool {
	if r.isDir != nil {
		return r.isDir(path)
	}
	return isDir(path)
}

// isDir tells whether path is a directory.
func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

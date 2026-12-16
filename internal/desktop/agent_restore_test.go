package desktop

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"larik/internal/desktop/rex"

	"larik/internal/session"
	sessionstatus "larik/internal/status"
)

func TestResumableAgentSessions(t *testing.T) {
	dataDir, cwd := t.TempDir(), t.TempDir()
	base := time.Now().Add(-time.Minute)
	add := func(terminal, frontEnd string, pid int, updated time.Time) string {
		t.Helper()
		s, err := session.Create(session.Dir(dataDir, cwd), session.Meta{Cwd: cwd})
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		file := sessionstatus.File{
			Report: sessionstatus.Report{State: sessionstatus.Idle}, PID: pid,
			FrontEnd: frontEnd, DesktopSession: terminal, Updated: updated,
		}
		b, err := json.Marshal(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(sessionstatus.Path(s.Path), b, 0o600); err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	add("normally-closed", "tui", 1<<29, base)
	add("normally-closed", "tui", 0, base.Add(time.Second))
	want := add("interrupted", "tui", 1<<29, base)
	add("headless", "headless", 1<<29, base)
	add("still-running", "tui", os.Getpid(), base)

	got := resumableAgentSessions(dataDir)
	if len(got) != 1 || got["interrupted"] != (agentResume{ID: want, Dir: cwd}) {
		t.Fatalf("resumable sessions: %+v", got)
	}
}

func TestResumerPlansLarikThenRecordThenKnownAgent(t *testing.T) {
	work, other := t.TempDir(), t.TempDir()
	records := map[string]rex.ResumeRecord{
		"rec":       {Argv: []string{"vim", "-S", "/tmp/s.vim"}, Cwd: other},
		"rec-nodir": {Argv: []string{"vim"}},
		"rec-gone":  {Argv: []string{"vim"}, Cwd: "/does/not/exist"},
		"both":      {Argv: []string{"htop"}},
	}
	var taken []string
	r := &resumer{
		enabled: true, exe: "/bin/larik", known: map[string]bool{},
		larik: map[string]agentResume{"both": {ID: "conv", Dir: work}},
		take: func(sid string) (rex.ResumeRecord, bool) {
			taken = append(taken, sid)
			rec, ok := records[sid]
			return rec, ok
		},
	}
	check := func(s *savedNode, startDir string, kind int, argv string, dir string) {
		t.Helper()
		got := r.plan(s, startDir)
		if got.kind != kind || strings.Join(got.argv, " ") != argv || got.dir != dir {
			t.Errorf("plan(%+v) = %+v, want kind %d %q in %q", s, got, kind, argv, dir)
		}
	}
	// A Larik conversation comes first, even with a record.
	check(&savedNode{SID: "both", Agent: "claude", Dir: work}, work, resumeLarik, "/bin/larik -resume conv", work)
	// Then the program's own record, in its directory, or the pane's.
	check(&savedNode{SID: "rec", Agent: "claude", Dir: work}, work, resumeProgram, "vim -S /tmp/s.vim", other)
	check(&savedNode{SID: "rec-nodir", Dir: work}, work, resumeProgram, "vim", work)
	// A record whose directory is gone starts nothing.
	check(&savedNode{SID: "rec-gone", Agent: "claude", Dir: work}, work, resumeShell, "", "")
	// Then a known agent, once per directory.
	check(&savedNode{SID: "c1", Agent: "claude", Dir: work}, work, resumeProgram, "claude --continue", work)
	check(&savedNode{SID: "c2", Agent: "claude", Dir: work}, work, resumeShell, "", "")
	check(&savedNode{SID: "c3", Agent: "claude", Dir: other}, other, resumeProgram, "claude --continue", other)
	check(&savedNode{SID: "x1", Agent: "codex", Dir: work}, work, resumeProgram, "codex resume --last", work)
	check(&savedNode{SID: "x2", Dir: work}, work, resumeShell, "", "")
	if len(taken) != 9 {
		t.Errorf("asked the server for %d records, want every gone session's", len(taken))
	}

	// Turned off, records are still taken, so they don't linger, but
	// nothing starts.
	r.enabled, taken = false, nil
	check(&savedNode{SID: "rec", Agent: "claude", Dir: work}, work, resumeShell, "", "")
	if len(taken) != 1 {
		t.Error("a disabled resumer did not take the record")
	}
}

func TestPaneAgentOnlyWhileItRuns(t *testing.T) {
	p := &Pane{SID: "s", info: rex.SessionInfo{Program: "claude"}}
	if paneAgent(p) != "claude" {
		t.Fatal("claude running")
	}
	p.info.Idle = true
	if paneAgent(p) != "" {
		t.Error("an idle shell is no agent")
	}
	p.info = rex.SessionInfo{Program: "vim"}
	if paneAgent(p) != "" {
		t.Error("vim is not a known agent")
	}
}

func TestResumeCommandRunsArgvWithoutShellSource(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	// An element with shell syntax reaches the program as it is.
	cmd := resumeCommand([]string{"sh", "-c", `printf '%s' "$1" > "$2"`, "x", "$(echo hi); `id`", out})
	if !rex.IsRunCommand(cmd) || cmd[5] != "sh" {
		t.Fatalf("command %q is not seen through as a wrapper", cmd)
	}
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Env = append(os.Environ(), "SHELL=/bin/sh")
	c.Stdin = strings.NewReader("exit\n")
	if b, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil || string(b) != "$(echo hi); `id`" {
		t.Fatalf("program got %q, %v", b, err)
	}
}

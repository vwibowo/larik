package desktop

import (
	"encoding/json"
	"os"
	"testing"
	"time"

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

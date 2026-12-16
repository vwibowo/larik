//go:build !windows

package rex

import (
	"testing"
	"time"

	"larik/internal/status"
)

// waitStatus polls the session's info until ok accepts it.
func waitStatus(t *testing.T, s *session, ok func(SessionInfo) bool) SessionInfo {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		in := s.info()
		if ok(in) {
			return in
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out; info = %+v", in)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSessionReportsProgramStatus(t *testing.T) {
	script := `printf '\033]7501;id=t:app=test:state=blocked:kind=question\007'; sleep 0.4; ` +
		`printf '\033]7501;id=t:state=done\007'; sleep 30`
	s, err := newSession("status-test", CreateOptions{Command: []string{"sh", "-c", script}, Dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.kill()

	in := waitStatus(t, s, func(in SessionInfo) bool { return len(in.Status) == 1 && in.Status[0].State == status.Blocked })
	if !in.StatusTracked || in.Status[0].Kind != status.Question || in.Status[0].App != "test" {
		t.Errorf("blocked record = %+v (tracked %v)", in.Status, in.StatusTracked)
	}
	in = waitStatus(t, s, func(in SessionInfo) bool { return len(in.Status) == 1 && in.Status[0].State == status.Done })
	if in.Status[0].ID != "t" {
		t.Errorf("done record = %+v", in.Status)
	}
}

func TestSessionDropsLiveStatusWhenTheProgramEnds(t *testing.T) {
	s, err := newSession("status-exit", CreateOptions{Command: []string{"sh", "-c", `printf '\033]7501;id=t:state=working\007'; sleep 0.3`}, Dir: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.kill()
	in := waitStatus(t, s, func(in SessionInfo) bool { return in.Exited })
	if len(in.Status) != 0 || !in.StatusTracked {
		t.Errorf("a working record outlived its program: %+v", in.Status)
	}
}

package desktop

import (
	"strings"
	"testing"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

func TestParseWaitUntil(t *testing.T) {
	got, err := parseWaitUntil("")
	if err != nil || strings.Join(got, ",") != "blocked,done,exit" {
		t.Fatalf("default = %v, %v", got, err)
	}
	if got, _ := parseWaitUntil(" Exit , blocked,exit"); strings.Join(got, ",") != "blocked,exit" {
		t.Errorf("normalized = %v", got)
	}
	for _, bad := range []string{"idle", "blocked,sleeping", ",,"} {
		if _, err := parseWaitUntil(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestWaitTimeout(t *testing.T) {
	for seconds, want := range map[int]time.Duration{0: waitDefault, 5: 5 * time.Second, 240: waitMax} {
		if got, err := waitTimeout(seconds); err != nil || got != want {
			t.Errorf("%d: %v %v", seconds, got, err)
		}
	}
	for _, bad := range []int{-1, 241, 3600} {
		if _, err := waitTimeout(bad); err == nil {
			t.Errorf("%d accepted", bad)
		}
	}
}

// script feeds waitSession one answer per poll, then the last forever.
func script(answers ...rex.SessionInfo) (sessionPoller, *int) {
	calls := 0
	return func() (rex.SessionInfo, bool, error) {
		in := answers[min(calls, len(answers)-1)]
		calls++
		return in, in.ID != "gone", nil
	}, &calls
}

func tracked(recs ...rex.ProgramStatus) rex.SessionInfo {
	return rex.SessionInfo{ID: "s", StatusTracked: true, Status: recs}
}

func TestWaitSession(t *testing.T) {
	const fast = time.Millisecond
	run := func(poll sessionPoller, until string, fresh bool, timeout time.Duration) map[string]any {
		t.Helper()
		conds, err := parseWaitUntil(until)
		if err != nil {
			t.Fatal(err)
		}
		out, err := waitSession(7, poll, conds, fresh, timeout, fast)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Run("blocked after some work", func(t *testing.T) {
		poll, calls := script(tracked(rec("a", ps.Working, "", 1)), tracked(rec("a", ps.Working, "", 1)), tracked(rec("a", ps.Blocked, "needs your permission to use bash", 2)))
		out := run(poll, "", false, time.Second)
		st, _ := out["status"].(*controlledStatus)
		if out["matched"] != "blocked" || out["timedOut"] != false || st == nil || st.Msg != "needs your permission to use bash" || st.Kind != "permission" || *calls != 3 {
			t.Errorf("out = %+v (calls %d)", out, *calls)
		}
	})
	t.Run("blocked wins over a result", func(t *testing.T) {
		poll, _ := script(tracked(rec("a", ps.Done, "", 1), rec("b", ps.Blocked, "q", 2)))
		if out := run(poll, "", false, time.Second); out["matched"] != "blocked" {
			t.Errorf("matched %v", out["matched"])
		}
	})
	t.Run("done counts a result already there", func(t *testing.T) {
		poll, calls := script(tracked(rec("run", ps.Error, "exit status 3", 5)))
		out := run(poll, "done", false, time.Second)
		if out["matched"] != "done" || *calls != 1 || out["status"].(*controlledStatus).State != "error" {
			t.Errorf("out = %+v", out)
		}
	})
	t.Run("new ignores a result already there", func(t *testing.T) {
		old := tracked(rec("run", ps.Done, "", 5))
		poll, _ := script(old, old, tracked(rec("run", ps.Working, "", 6)), tracked(rec("run", ps.Done, "", 7)))
		out := run(poll, "done", true, time.Second)
		if out["matched"] != "done" || out["status"].(*controlledStatus).State != "done" {
			t.Errorf("out = %+v", out)
		}
		stale, _ := script(old)
		if out := run(stale, "done", true, 20*time.Millisecond); out["timedOut"] != true || out["matched"] != "" {
			t.Errorf("the old result counted: %+v", out)
		}
	})
	t.Run("exit when the session is gone or ended", func(t *testing.T) {
		if out := run(func() (rex.SessionInfo, bool, error) { return rex.SessionInfo{}, false, nil }, "exit", false, time.Second); out["matched"] != "exit" || out["exited"] != true {
			t.Errorf("gone: %+v", out)
		}
		ended := tracked()
		ended.Exited, ended.ExitCode = true, 4
		poll, _ := script(ended)
		if out := run(poll, "exit", false, time.Second); out["matched"] != "exit" || out["exitCode"] != 4 {
			t.Errorf("ended: %+v", out)
		}
	})
	t.Run("timeout reports where things stand", func(t *testing.T) {
		poll, _ := script(tracked(rec("a", ps.Working, "", 1)))
		out := run(poll, "", false, 30*time.Millisecond)
		st, _ := out["status"].(*controlledStatus)
		if out["timedOut"] != true || out["matched"] != "" || st == nil || st.State != "working" || out["exited"] != false {
			t.Errorf("out = %+v", out)
		}
	})
	t.Run("an old server can only wait for exit", func(t *testing.T) {
		poll, _ := script(rex.SessionInfo{ID: "s"})
		conds, _ := parseWaitUntil("blocked")
		if _, err := waitSession(7, poll, conds, false, time.Second, fast); err == nil || !strings.Contains(err.Error(), "predates") {
			t.Errorf("err = %v", err)
		}
		conds, _ = parseWaitUntil("exit")
		out, err := waitSession(7, poll, conds, false, 10*time.Millisecond, fast)
		if err != nil || out["timedOut"] != true {
			t.Errorf("exit on an old server: %+v %v", out, err)
		}
	})
}

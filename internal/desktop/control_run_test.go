//go:build !windows

package desktop

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

func TestRunName(t *testing.T) {
	for run, want := range map[string]string{
		"claude 'fix the tests'":    "claude",
		"/usr/local/bin/codex exec": "codex",
		"FOO=1 BAR=2 make test":     "make",
		"  go test ./... | tail":    "go",
		"":                          "run",
		"$(evil)":                   "evil",
		`"; rm -rf /; "`:            "run",
	} {
		if got := runName(run); got != want {
			t.Errorf("runName(%q) = %q, want %q", run, got, want)
		}
	}
}

func TestValidateRun(t *testing.T) {
	for _, bad := range []string{"", "   ", strings.Repeat("x", maxRunLength+1), "a\x00b"} {
		if validateRun(bad) == nil {
			t.Errorf("%.20q accepted", bad)
		}
	}
	if err := validateRun("go test ./..."); err != nil {
		t.Error(err)
	}
}

// records runs the wrapper script the way a session does, with the shell it
// ends in replaced by one that exits at once, and reads the status records
// it reports.
func records(t *testing.T, run string) (recs []rex.ProgramStatus, out string) {
	t.Helper()
	cmd := exec.Command(runCommand(run)[0], runCommand(run)[1:]...)
	cmd.Env = append(os.Environ(), "SHELL=/usr/bin/true")
	var buf bytes.Buffer
	cmd.Stdout = &buf
	if err := cmd.Run(); err != nil {
		t.Fatalf("wrapper failed: %v", err)
	}
	out = buf.String()
	for _, part := range strings.Split(out, "\x1b]7501;")[1:] {
		payload, _, ok := strings.Cut(part, "\a")
		if !ok {
			t.Fatalf("unterminated status in %q", out)
		}
		rec, _, ok := rex.ParseStatus(payload, time.Now())
		if !ok {
			t.Fatalf("bad status %q", payload)
		}
		recs = append(recs, rec)
	}
	return recs, out
}

func TestRunScriptReportsStartAndResult(t *testing.T) {
	recs, out := records(t, "echo hello; exit 3")
	if len(recs) != 2 || recs[0].State != ps.Working || recs[0].ID != "run" || recs[0].App != "echo" {
		t.Fatalf("records = %+v", recs)
	}
	if recs[1].State != ps.Error || recs[1].Msg != "exit status 3" {
		t.Errorf("result = %+v", recs[1])
	}
	if !strings.Contains(out, "hello") {
		t.Errorf("the program's own output is missing: %q", out)
	}
	recs, _ = records(t, "true")
	if len(recs) != 2 || recs[1].State != ps.Done {
		t.Errorf("success = %+v", recs)
	}
	// What is typed is data: nothing in it may leak into the script.
	recs, _ = records(t, `printf '%s' "$(echo "'; echo injected #")" >/dev/null`)
	if len(recs) != 2 || recs[1].State != ps.Done {
		t.Errorf("quoting = %+v", recs)
	}
}

// TestRunThroughARealServer starts a program the way --run does on a
// private session server, and waits for its result through the same
// polling path as `pane N wait`.
func TestRunThroughARealServer(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	t.Setenv("SHELL", "/bin/sh")
	served := make(chan error, 1)
	go func() { served <- rex.Serve() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.Dial("unix", rex.SocketPath())
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := rex.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer func() {
		c.Shutdown()
		select {
		case <-served:
		case <-time.After(5 * time.Second):
			t.Error("server did not shut down")
		}
	}()

	info, err := c.Create(rex.CreateOptions{Command: runCommand("sleep 0.3; echo built; exit 2"), Dir: t.TempDir(), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	poll := func() (rex.SessionInfo, bool, error) {
		infos, err := c.List()
		if err != nil {
			return rex.SessionInfo{}, false, err
		}
		for _, in := range infos {
			if in.ID == info.ID {
				return in, true, nil
			}
		}
		return rex.SessionInfo{}, false, nil
	}
	conds, _ := parseWaitUntil("blocked,done,exit")
	out, err := waitSession(1, poll, conds, false, 10*time.Second, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	st, _ := out["status"].(*controlledStatus)
	if out["matched"] != "done" || st == nil || st.State != "error" || st.Msg != "exit status 2" || st.App != "sleep" || out["exited"] != false {
		t.Errorf("wait = %+v (status %+v)", out, st)
	}
	// The pane is still there, a shell at its prompt, ready to read from.
	until := time.Now().Add(5 * time.Second)
	for {
		in, found, _ := poll()
		if found && !in.Exited && in.Idle {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("the session did not settle at a shell prompt: found=%v %+v", found, in)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// While the program runs, the session is that program, not the script's
	// shell, so that Desktop can name and show it.
	long, err := c.Create(rex.CreateOptions{Command: runCommand("sleep 5"), Dir: t.TempDir(), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Kill(long.ID)
	until = time.Now().Add(5 * time.Second)
	for {
		infos, _ := c.List()
		var in rex.SessionInfo
		for _, i := range infos {
			if i.ID == long.ID {
				in = i
			}
		}
		if in.Program == "sleep" && !in.Idle && len(in.Status) == 1 && in.Status[0].State == ps.Working {
			break
		}
		if time.Now().After(until) {
			t.Fatalf("running program = %q idle=%v status=%+v", in.Program, in.Idle, in.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

//go:build !windows

package rex

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestServerKeepsResumeRecords runs a real server whose session signs an
// OSC 7577 report with its own token, as a program would, and takes a
// record a previous server saved, as Desktop does after a restart.
func TestServerKeepsResumeRecords(t *testing.T) {
	if _, err := exec.LookPath("shasum"); err != nil {
		t.Skip("no shasum")
	}
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	before, _ := json.Marshal(map[string][]ResumeRecord{"old-session": {{PID: 99, Argv: []string{"vim"}, Cwd: "/work", Time: 1, Seq: 1}}})
	if err := os.WriteFile(filepath.Join(dir, resumeFile), before, 0o600); err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- Serve() }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, err := net.Dial("unix", SocketPath())
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not start: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	c, err := Connect()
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

	rec, ok, err := c.TakeResume("old-session")
	if err != nil || !ok || rec.Argv[0] != "vim" || rec.Cwd != "/work" {
		t.Fatalf("TakeResume = %+v, %v, %v", rec, ok, err)
	}
	if _, ok, _ := c.TakeResume("old-session"); ok {
		t.Fatal("took a record twice")
	}

	script := `body="pid=$$:time=$(date +%s):argv=$(printf htop | base64)"
mac=$(printf '%s' "$body:$OSC7577_TOKEN" | shasum -a 256 | cut -d' ' -f1)
printf '\033]7577;%s:mac=%s\007' "$body" "$mac"
sleep 30`
	created, err := c.Create(CreateOptions{Command: []string{"sh", "-c", script}, Dir: t.TempDir(), Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for {
		infos, err := c.List()
		if err != nil {
			t.Fatal(err)
		}
		if len(infos) == 1 && infos[0].Resumable && infos[0].ResumeTracked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no record: %+v", infos)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var saved map[string][]ResumeRecord
	b, _ := os.ReadFile(filepath.Join(dir, resumeFile))
	if json.Unmarshal(b, &saved) != nil || len(saved[created.ID]) != 1 || saved[created.ID][0].Argv[0] != "htop" {
		t.Fatalf("saved %s", b)
	}
	// Closing the pane forgets what it ran.
	if err := c.Kill(created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, resumeFile)); !os.IsNotExist(err) {
		t.Fatalf("record kept after kill: %v", err)
	}
}

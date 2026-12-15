//go:build !windows

package rex

import (
	"net"
	"testing"
	"time"

	"larik/internal/status"
)

// TestServerReportsStatusOverTheWire runs a real server on a private
// socket and lists its sessions with the real client, as Desktop does every
// half second: status records must survive the wire, as JSON.
func TestServerReportsStatusOverTheWire(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	served := make(chan error, 1)
	go func() { served <- Serve() }()
	// Connect starts a server when none answers, so wait for ours.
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

	script := `printf '\033]7501;id=larik:app=larik:state=blocked:kind=permission:title=%s:msg=%s\007' "$(printf 'fix the bug' | base64)" "$(printf 'needs your permission to use bash' | base64)"; sleep 30`
	created, err := c.Create(CreateOptions{Command: []string{"sh", "-c", script}, Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Kill(created.ID)

	var got SessionInfo
	deadline = time.Now().Add(5 * time.Second)
	for {
		infos, err := c.List()
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range infos {
			if in.ID == created.ID && len(in.Status) > 0 {
				got = in
			}
		}
		if got.ID != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no status listed; last list = %+v", infos)
		}
		time.Sleep(20 * time.Millisecond)
	}
	want := got.Status[0]
	if !got.StatusTracked || want.ID != "larik" || want.App != "larik" || want.State != status.Blocked ||
		want.Kind != status.Permission || want.Title != "fix the bug" || want.Msg != "needs your permission to use bash" {
		t.Errorf("over the wire: tracked=%v record=%+v", got.StatusTracked, want)
	}
	if want.Updated.IsZero() {
		t.Error("the record lost its time")
	}
}

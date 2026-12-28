package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	browserplugin "larik/internal/desktop/plugins/browser"
)

// fakeInspector stands in for `larik trace`: it prints its address like larik does, then runs until its standard
// input closes.
func fakeInspector(t *testing.T, script string) {
	t.Helper()
	old := traceCommand
	traceCommand = func(machine, string) (*exec.Cmd, error) { return exec.Command("/bin/sh", "-c", script), nil }
	t.Cleanup(func() { traceCommand = old; stopTraceServers() })
}

var here = machine{ID: localMachine, Name: "this Mac"}

func TestTraceInspectorStartsOnceAndEndsWithItsInput(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ended")
	fakeInspector(t, `echo "Larik trace inspector (this machine only; Ctrl+C stops it):" >&2
echo "  http://127.0.0.1:4242/?token=abc#/s/x" >&2
cat >/dev/null; touch `+marker)
	srv := traceServerOf(here.ID)
	u, err := srv.address(here, "")
	if err != nil || u != "http://127.0.0.1:4242/?token=abc" {
		t.Fatalf("address = %q, %v", u, err)
	}
	again, err := srv.address(here, "")
	if err != nil || again != u {
		t.Fatalf("second address = %q, %v (want the running one)", again, err)
	}
	stopTraceServers()
	for i := 0; i < 100; i++ {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the inspector did not end when Desktop let go of it")
}

func TestTraceInspectorIsStartedAgainAfterItStops(t *testing.T) {
	fakeInspector(t, `echo "  http://127.0.0.1:4243/?token=t1" >&2; exit 0`)
	srv := traceServerOf(here.ID)
	if _, err := srv.address(here, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // it has exited by now
	traceCommand = func(machine, string) (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", `echo "  http://127.0.0.1:4244/?token=t2" >&2; cat >/dev/null`), nil
	}
	u, err := srv.address(here, "")
	if err != nil || !strings.Contains(u, ":4244/") {
		t.Fatalf("address after a stop = %q, %v", u, err)
	}
}

func TestTraceInspectorFailureIsReported(t *testing.T) {
	fakeInspector(t, `echo "larik: config.json: bad json" >&2; exit 1`)
	if _, err := traceServerOf(here.ID).address(here, ""); err == nil || !strings.Contains(err.Error(), "bad json") {
		t.Fatalf("err = %v", err)
	}
}

func TestTraceInspectorOnAnotherMachine(t *testing.T) {
	box := machine{ID: "ssh:box", Name: "box", Target: "box", LarikPath: "~/bin/larik"}
	var got machine
	var allowed string
	old := traceCommand
	traceCommand = func(m machine, allow string) (*exec.Cmd, error) {
		got, allowed = m, allow
		return exec.Command("/bin/sh", "-c", `echo "  http://127.0.0.1:7000/?token=r" >&2; cat >/dev/null`), nil
	}
	t.Cleanup(func() { traceCommand = old; stopTraceServers() })
	fake := `echo "  http://127.0.0.1:6000/?token=l" >&2; cat >/dev/null`
	u, err := traceServerOf(box.ID).address(box, remoteLoopback())
	if err != nil || u != "http://127.0.0.1:7000/?token=r" || got.Target != "box" || allowed != "192.0.2.4" {
		t.Fatalf("remote: %q %v, machine %+v, allowed %q", u, err, got, allowed)
	}
	traceCommand = func(machine, string) (*exec.Cmd, error) { return exec.Command("/bin/sh", "-c", fake), nil }
	if l, _ := traceServerOf(here.ID).address(here, ""); l == u {
		t.Fatal("this machine reused the other machine's inspector")
	}
	// The real command for another machine goes over ssh, with the address the proxy names its loopback by.
	traceCommand = old
	cmd, err := traceCommand(box, "192.0.2.4")
	if err != nil || !strings.HasSuffix(cmd.Path, "ssh") || !strings.Contains(strings.Join(cmd.Args, " "), "~/bin/larik trace --no-open --exit-with-stdin --allow-host 192.0.2.4") {
		t.Fatalf("command = %v, %v", cmd, err)
	}
}

func TestTraceInspectorTooOldElsewhere(t *testing.T) {
	fakeInspector(t, `echo "flag provided but not defined: -exit-with-stdin" >&2; exit 2`)
	box := machine{ID: "ssh:box", Name: "box", Target: "box"}
	if _, err := traceServerOf(box.ID).address(box, "192.0.2.4"); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatalf("err = %v", err)
	}
}

func TestTraceURLNamesTheFolder(t *testing.T) {
	got := traceURL("http://127.0.0.1:1/?token=x", "/no/such dir", true)
	if got != "http://127.0.0.1:1/?token=x#/w/%2Fno%2Fsuch%20dir" {
		t.Fatal(got)
	}
}

func TestTraceTabKeepsItsFolderNotItsAddress(t *testing.T) {
	tab := &browserplugin.Tab{URL: "http://127.0.0.1:5555/#/s/abc", Trace: "/w", Zoom: 1}
	s := tab.Snapshot()
	if s.URL != "" || s.Trace != "/w" || s.State != nil {
		t.Fatalf("saved = %+v", s)
	}
}

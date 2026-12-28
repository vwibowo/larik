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
	traceCommand = func() (*exec.Cmd, error) { return exec.Command("/bin/sh", "-c", script), nil }
	t.Cleanup(func() { traceCommand = old; traceSrv.stop() })
}

func TestTraceInspectorStartsOnceAndEndsWithItsInput(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ended")
	fakeInspector(t, `echo "Larik trace inspector (this machine only; Ctrl+C stops it):" >&2
echo "  http://127.0.0.1:4242/?token=abc#/s/x" >&2
cat >/dev/null; touch `+marker)
	u, err := traceSrv.address()
	if err != nil || u != "http://127.0.0.1:4242/?token=abc" {
		t.Fatalf("address = %q, %v", u, err)
	}
	again, err := traceSrv.address()
	if err != nil || again != u {
		t.Fatalf("second address = %q, %v (want the running one)", again, err)
	}
	traceSrv.stop()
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
	if _, err := traceSrv.address(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // it has exited by now
	traceCommand = func() (*exec.Cmd, error) {
		return exec.Command("/bin/sh", "-c", `echo "  http://127.0.0.1:4244/?token=t2" >&2; cat >/dev/null`), nil
	}
	u, err := traceSrv.address()
	if err != nil || !strings.Contains(u, ":4244/") {
		t.Fatalf("address after a stop = %q, %v", u, err)
	}
}

func TestTraceInspectorFailureIsReported(t *testing.T) {
	fakeInspector(t, `echo "larik: config.json: bad json" >&2; exit 1`)
	if _, err := traceSrv.address(); err == nil || !strings.Contains(err.Error(), "bad json") {
		t.Fatalf("err = %v", err)
	}
}

func TestTraceURLNamesTheFolder(t *testing.T) {
	got := traceURL("http://127.0.0.1:1/?token=x", "/no/such dir")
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

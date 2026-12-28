package desktop

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"larik/internal/desktop/rex"
)

// The Trace pane: a Browser pane on the session trace inspector (`larik trace`), opened beside the focused
// terminal at the newest traced session started in its folder. Desktop runs one inspector per machine, as a child
// process (over ssh for another machine), for as long as it runs: the inspector reads the agent's session folders,
// which Desktop does not.

// traceCommand makes the inspector's command for m. The inspector stops when its standard input closes, so it
// ends with Desktop even when Desktop does not get to stop it; over ssh, the end of input reaches it too.
// allowHost is the address the Browser pane names another machine's loopback by (see rex.RemoteBrowserURL).
var traceCommand = func(m machine, allowHost string) (*exec.Cmd, error) {
	if m.remote() {
		return rex.RemoteLarik(m.Target, m.LarikPath, "trace", "--no-open", "--exit-with-stdin", "--allow-host", allowHost)
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	return exec.Command(exe, "trace", "--no-open", "--exit-with-stdin"), nil
}

// traceStartTimeout bounds how long the inspector may take to print its address.
var traceStartTimeout = 10 * time.Second

type traceServer struct {
	mu    sync.Mutex
	base  string // http://127.0.0.1:PORT/?token=…, without a fragment
	stdin io.Closer
	done  chan struct{}
}

// traceServers are the inspectors by machine id.
var traceServers struct {
	sync.Mutex
	by map[string]*traceServer
}

func traceServerOf(id string) *traceServer {
	traceServers.Lock()
	defer traceServers.Unlock()
	if traceServers.by == nil {
		traceServers.by = map[string]*traceServer{}
	}
	s := traceServers.by[id]
	if s == nil {
		s = &traceServer{}
		traceServers.by[id] = s
	}
	return s
}

// stopTraceServers ends every inspector Desktop started.
func stopTraceServers() {
	traceServers.Lock()
	defer traceServers.Unlock()
	for _, s := range traceServers.by {
		s.stop()
	}
}

// address starts m's inspector when it is not running (again, if it stopped) and returns its address.
func (s *traceServer) address(m machine, allowHost string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done != nil {
		select {
		case <-s.done:
			s.base, s.done = "", nil
		default:
			return s.base, nil
		}
	}
	cmd, err := traceCommand(m, allowHost)
	if err != nil {
		return "", err
	}
	if !m.remote() {
		// Started outside any project, it picks no session of its own: the pane picks one by folder.
		cmd.Dir = os.TempDir()
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	out, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	found, said := make(chan string, 1), make(chan string, 1)
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(out)
		var text []string
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if strings.HasPrefix(line, "http://127.0.0.1:") {
				select {
				case found <- line:
				default:
				}
			} else if line != "" && len(text) < 5 {
				text = append(text, line)
			}
		}
		_ = cmd.Wait()
		said <- strings.Join(text, "; ")
		close(done)
	}()
	select {
	case u := <-found:
		if i := strings.IndexByte(u, '#'); i >= 0 {
			u = u[:i]
		}
		s.base, s.stdin, s.done = u, stdin, done
		return u, nil
	case <-done:
		msg := <-said
		if strings.Contains(msg, "flag provided but not defined") {
			return "", fmt.Errorf("larik on %s is too old for the Trace pane. Update it there with:\n%s", m.Name, rex.InstallHint)
		}
		if msg == "" {
			msg = "it stopped without printing its address"
		}
		return "", errors.New("the trace inspector did not start: " + msg)
	case <-time.After(traceStartTimeout):
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		return "", errors.New("the trace inspector did not start in time")
	}
}

// stop ends the inspector, if it runs.
func (s *traceServer) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stdin != nil {
		_ = s.stdin.Close()
	}
	s.base, s.stdin, s.done = "", nil, nil
}

// traceURL is the inspector's address for the newest traced session started in dir. local resolves links in dir,
// as sessions record it; another machine's folder cannot be looked at from here.
func traceURL(base, dir string, local bool) string {
	if local {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			dir = r
		}
	}
	return base + "#/w/" + url.PathEscape(dir)
}

// remoteLoopback is the address a Browser pane reaches another machine's 127.0.0.1 by.
func remoteLoopback() string {
	u, err := url.Parse(rex.RemoteBrowserURL("http://127.0.0.1/"))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// openTrace opens a Trace pane beside the focused pane, for its folder.
func (a *App) openTrace() {
	if !prefs.browserOn() {
		return
	}
	dir := a.currentDir()
	a.split(false)
	t := a.tab()
	if t == nil || t.Focus == nil {
		return
	}
	a.startBrowserSaved(t.Focus, &savedBrowser{Tabs: []savedBrowserTab{{Trace: dir, Zoom: prefs.BrowserZoom, DownloadFolder: prefs.DownloadFolder}}})
}

// loadTrace points a Trace tab at the inspector of the machine the window shows, starting it first.
func (a *App) loadTrace(p *Pane, tab *browserTab) {
	m := a.currentMachine()
	allow := ""
	if m.remote() {
		// Another machine's inspector is reached through the Browser pane's proxy, which only macOS has.
		if !a.browserProxied() {
			tab.ErrorText = "Here the Trace pane shows this computer's sessions only. On " + m.Name + ", run larik trace there."
			return
		}
		allow = remoteLoopback()
	}
	dir := tab.Trace
	go func() {
		base, err := traceServerOf(m.ID).address(m, allow)
		a.onMain(func() {
			if p.closed || tab.View == nil {
				return
			}
			if err != nil {
				tab.ErrorText = err.Error()
				return
			}
			u := a.pageURL(traceURL(base, dir, !m.remote()))
			if err := tab.View.Page().LoadURL(u); err != nil {
				tab.ErrorText = err.Error()
			}
		})
	}()
}

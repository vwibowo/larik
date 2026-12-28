package desktop

import (
	"bufio"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The Trace pane: a Browser pane on the session trace inspector (`larik trace`), opened beside the focused
// terminal at the newest traced session started in its folder. Desktop runs one inspector, as a child process,
// for as long as it runs: the inspector reads the agent's session folders, which Desktop does not.

// traceCommand makes the inspector's command. The inspector stops when its standard input closes, so it ends
// with Desktop even when Desktop does not get to stop it.
var traceCommand = func() (*exec.Cmd, error) {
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

var traceSrv traceServer

// address starts the inspector when it is not running (again, if it stopped) and returns its address.
func (s *traceServer) address() (string, error) {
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
	cmd, err := traceCommand()
	if err != nil {
		return "", err
	}
	// Started outside any project, it picks no session of its own: the pane picks one by folder.
	cmd.Dir = os.TempDir()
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

// traceURL is the inspector's address for the newest traced session started in dir.
func traceURL(base, dir string) string {
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		dir = r // sessions record the folder with its links resolved
	}
	return base + "#/w/" + url.PathEscape(dir)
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

// loadTrace points a Trace tab at the inspector, starting it first.
func (a *App) loadTrace(p *Pane, tab *browserTab) {
	if a.isRemote() {
		tab.ErrorText = "The Trace pane shows this computer's sessions. On the other machine, run larik trace there."
		return
	}
	dir := tab.Trace
	go func() {
		base, err := traceSrv.address()
		a.onMain(func() {
			if p.closed || tab.View == nil {
				return
			}
			if err != nil {
				tab.ErrorText = err.Error()
				return
			}
			u := traceURL(base, dir)
			if err := tab.View.Page().LoadURL(u); err != nil {
				tab.ErrorText = err.Error()
			}
		})
	}()
}

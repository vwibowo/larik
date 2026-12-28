package rex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EnsureInfo is what `larik desktop remote-ensure` prints: where the
// server it made sure of listens, on the machine it runs on.
type EnsureInfo struct {
	Protocol int    `json:"protocol"`
	Socket   string `json:"socket"`
	Version  string `json:"version,omitempty"`
}

// InstallHint is the command that installs larik on another machine.
const InstallHint = "curl -fsSL https://raw.githubusercontent.com/vwibowo/larik/main/scripts/get-larik.sh | sh"

// sshCommand is the ssh client; tests put a fake in its place.
var sshCommand = "ssh"

// larikPathRE is what a larik path given for another machine may hold:
// it goes into a remote command line unquoted.
var larikPathRE = regexp.MustCompile(`^[A-Za-z0-9_./~+@-]+$`)

// ValidLarikPath tells a path of larik that can be given for another
// machine.
func ValidLarikPath(p string) bool { return larikPathRE.MatchString(p) }

// ensureArgs is the ssh command line that makes sure a server runs on
// target and prints where. The program runs in the user's login shell,
// with the usual places of a user's binaries after its PATH, so that a
// larik put in ~/.local/bin is found. The command is written to mean the
// same to sh, bash, zsh and fish, whichever logs the user in.
func ensureArgs(target, larik string) ([]string, error) {
	return larikArgs(target, larik, "desktop", "remote-ensure")
}

// larikArgs is the ssh command line that runs larik with args on target, in the user's login shell (see
// ensureArgs). The arguments go into the remote command line unquoted, so each may hold only what a larik path may.
func larikArgs(target, larik string, args ...string) ([]string, error) {
	if larik == "" {
		larik = "larik"
	}
	if !larikPathRE.MatchString(larik) {
		return nil, fmt.Errorf("larik path %q may hold only letters, digits and ./~+@_-", larik)
	}
	for _, a := range args {
		if !larikPathRE.MatchString(a) {
			return nil, fmt.Errorf("argument %q may hold only letters, digits and ./~+@_-", a)
		}
	}
	inner := `PATH=\$PATH:\$HOME/.local/bin:\$HOME/go/bin:/usr/local/bin:/opt/homebrew/bin; exec ` + larik + " " + strings.Join(args, " ")
	cmd := `sh -c 'exec "${SHELL:-/bin/sh}" -lc "` + inner + `"'`
	return []string{"-o", "ControlPath=none", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "--", target, cmd}, nil
}

// RemoteLarik is the command that runs larik with args on target over ssh, with no terminal, for as long as its
// standard input stays open: closing it reaches the remote program as the end of its input. larik is the path of
// larik there, "larik" when empty.
func RemoteLarik(target, larik string, args ...string) (*exec.Cmd, error) {
	if strings.HasPrefix(target, "-") || strings.ContainsAny(target, " \t\n") {
		return nil, fmt.Errorf("%q is not an ssh destination", target)
	}
	a, err := larikArgs(target, larik, args...)
	if err != nil {
		return nil, err
	}
	return exec.Command(sshCommand, append([]string{"-T"}, a...)...), nil
}

// tunnelArgs is the ssh command line that forwards local to the socket
// remote on target, until it is killed.
func tunnelArgs(target, local, remote string, proxyPort ...int) []string {
	// Own the forwarding process even when the user's SSH config multiplexes.
	args := []string{"-N", "-o", "ControlPath=none", "-o", "ForkAfterAuthentication=no", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3", "-o", "StreamLocalBindUnlink=yes",
		"-L", local + ":" + remote}
	if len(proxyPort) > 0 && proxyPort[0] > 0 {
		args = append(args, "-D", fmt.Sprintf("127.0.0.1:%d", proxyPort[0]))
	}
	return append(args, "--", target)
}

// remoteSocketPath is where the socket forwarded from target is, on this
// machine.
func remoteSocketPath(target string) string {
	h := fnv.New32a()
	h.Write([]byte(target))
	p := filepath.Join(Dir(), "remote", fmt.Sprintf("%x.sock", h.Sum32()))
	if len(p) < 100 {
		return p
	}
	name := fmt.Sprintf("larik-desktop-remote-%x.sock", h.Sum32())
	if uid := os.Getuid(); uid >= 0 {
		name = fmt.Sprintf("larik-desktop-remote-%d-%x.sock", uid, h.Sum32())
	}
	return filepath.Join(os.TempDir(), name)
}

// parseEnsure finds remote-ensure's line in what ssh printed, after
// whatever a login script printed first.
func parseEnsure(out []byte) (EnsureInfo, bool) {
	sc := bufio.NewScanner(bytes.NewReader(out))
	var info EnsureInfo
	found := false
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var i EnsureInfo
		if json.Unmarshal([]byte(line), &i) == nil && i.Socket != "" {
			info, found = i, true
		}
	}
	return info, found
}

// Tunnel is an ssh process forwarding another machine's server socket to
// one on this machine.
type Tunnel struct {
	Target string
	Local  string
	Info   EnsureInfo
	// ProxyPort is the Mac loopback HTTP proxy port that exits through
	// Target, with loopback aliases (RemoteBrowserURL) mapped to Target's
	// loopback. It stays the same across reconnects (BrowserProxyPort).
	ProxyPort int

	cmd    *exec.Cmd
	stderr *lockedBuffer
	done   chan struct{}
	once   sync.Once
}

// Done is closed once ssh exits.
func (t *Tunnel) Done() <-chan struct{} { return t.done }

// Err is what ssh said last on its error output.
func (t *Tunnel) Err() string { return strings.TrimSpace(t.stderr.String()) }

// Close ends the forwarding; the sessions on the other machine go on.
func (t *Tunnel) Close() error {
	t.once.Do(func() {
		if t.cmd.Process != nil {
			t.cmd.Process.Kill()
		}
		<-t.done
		os.Remove(t.Local)
	})
	return nil
}

// ConnectRemote makes sure a server runs on target, by ssh, forwards its
// socket here, and connects to it. larik is the path of larik there,
// "larik" when empty.
func ConnectRemote(ctx context.Context, target, larik string) (*Client, *Tunnel, error) {
	if strings.HasPrefix(target, "-") || strings.ContainsAny(target, " \t\n") {
		return nil, nil, fmt.Errorf("%q is not an ssh destination", target)
	}
	args, err := ensureArgs(target, larik)
	if err != nil {
		return nil, nil, err
	}
	ectx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ectx, sshCommand, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, &stdout, &stderr
	runErr := cmd.Run()
	info, ok := parseEnsure(stdout.Bytes())
	if !ok {
		msg := lastLine(stderr.String())
		var ee *exec.ExitError
		switch {
		case errors.As(runErr, &ee) && ee.ExitCode() == 255:
			if msg == "" {
				msg = "ssh could not connect"
			}
			return nil, nil, fmt.Errorf("ssh %s: %s", target, msg)
		case errors.As(runErr, &ee) && ee.ExitCode() == 127,
			strings.Contains(msg, "not found"), strings.Contains(msg, "No such file"):
			return nil, nil, fmt.Errorf("larik is not installed on %s. Install it there with:\n%s", target, InstallHint)
		case strings.Contains(msg, "unexpected desktop argument"), strings.Contains(msg, "remote-ensure"):
			return nil, nil, fmt.Errorf("larik on %s is too old to serve Desktop. Update it there with:\n%s", target, InstallHint)
		case runErr != nil && msg != "":
			return nil, nil, fmt.Errorf("%s: %s", target, msg)
		case runErr != nil:
			return nil, nil, fmt.Errorf("%s: %w", target, runErr)
		}
		return nil, nil, fmt.Errorf("%s: larik did not say where its session server is", target)
	}
	if info.Protocol != ProtocolVersion {
		return nil, nil, fmt.Errorf("larik on %s speaks Desktop protocol %d, this app %d. Update larik on both to the same version", target, info.Protocol, ProtocolVersion)
	}

	local := remoteSocketPath(target)
	if err := os.MkdirAll(filepath.Dir(local), 0o700); err != nil {
		return nil, nil, err
	}
	os.Remove(local)
	t, err := openTunnel(ctx, target, local, info)
	if errors.Is(err, errProxyPortTaken) {
		// Another program took the SOCKS port between its pick and
		// ssh's bind: once more with another port.
		t, err = openTunnel(ctx, target, local, info)
	}
	if err != nil {
		return nil, nil, err
	}
	dial := func() (net.Conn, error) { return net.Dial("unix", local) }
	c, err := ConnectWith(dial)
	if err != nil {
		t.Close()
		return nil, nil, err
	}
	go func() {
		select {
		case <-t.done:
			c.Close()
		case <-c.Closed():
		}
	}()
	return c, t, nil
}

// errProxyPortTaken: ssh could not bind the SOCKS port chosen for it.
var errProxyPortTaken = errors.New("the remote browser proxy port was taken")

// openTunnel starts ssh forwarding target's session server socket to
// local, and, on macOS, a SOCKS forward for Browser panes; it returns once
// the socket answers.
func openTunnel(ctx context.Context, target, local string, info EnsureInfo) (*Tunnel, error) {
	t := &Tunnel{Target: target, Local: local, Info: info, stderr: &lockedBuffer{}, done: make(chan struct{})}
	// On macOS, Browser panes reach target through ssh's SOCKS forward on
	// sshProxy, behind target's HTTP proxy front, which maps loopback
	// aliases and keeps its port across reconnects.
	sshProxy := 0
	var front *proxyFront
	var upstream string
	if runtime.GOOS == "darwin" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, fmt.Errorf("allocate remote browser proxy: %w", err)
		}
		sshProxy = listener.Addr().(*net.TCPAddr).Port
		listener.Close()
		front, err = frontFor(target)
		if err != nil {
			return nil, fmt.Errorf("start remote browser proxy: %w", err)
		}
		upstream = net.JoinHostPort("127.0.0.1", strconv.Itoa(sshProxy))
		t.ProxyPort = front.Port()
	}
	t.cmd = exec.Command(sshCommand, tunnelArgs(target, local, info.Socket, sshProxy)...)
	t.cmd.Stdin, t.cmd.Stdout, t.cmd.Stderr = nil, nil, t.stderr
	if err := t.cmd.Start(); err != nil {
		return nil, err
	}
	if front != nil {
		front.setUpstream(upstream)
	}
	go func() {
		t.cmd.Wait()
		if front != nil {
			front.clearUpstream(upstream)
		}
		close(t.done)
	}()
	dial := func() (net.Conn, error) { return net.Dial("unix", local) }
	deadline := time.Now().Add(15 * time.Second)
	for {
		conn, err := dial()
		if err == nil {
			conn.Close()
			break
		}
		select {
		case <-t.done:
			if sshProxy != 0 && strings.Contains(t.Err(), "cannot listen to port: "+strconv.Itoa(sshProxy)) {
				return nil, errProxyPortTaken
			}
			msg := lastLine(t.Err())
			if msg == "" {
				msg = "ssh exited"
			}
			return nil, fmt.Errorf("forwarding the session server of %s: %s", target, msg)
		case <-ctx.Done():
			t.Close()
			return nil, ctx.Err()
		case <-time.After(40 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Close()
			return nil, fmt.Errorf("forwarding the session server of %s: timed out", target)
		}
	}
	return t, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 64<<10 {
		l.b.Reset()
	}
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

package rex

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestMain lets the test binary play the parts of another machine for a
// fake ssh: larik's remote-ensure, its session server, and ssh's socket
// forwarding.
func TestMain(m *testing.M) {
	switch os.Getenv("REX_TEST_HELPER") {
	case "serve":
		if err := Serve(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case "ensure":
		if _, err := net.Dial("unix", SocketPath()); err != nil {
			exe, _ := os.Executable()
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), "REX_TEST_HELPER=serve")
			cmd.SysProcAttr = detached()
			if err := cmd.Start(); err != nil {
				os.Exit(1)
			}
			cmd.Process.Release()
			deadline := time.Now().Add(5 * time.Second)
			for {
				conn, err := net.Dial("unix", SocketPath())
				if err == nil {
					conn.Close()
					break
				}
				if time.Now().After(deadline) {
					os.Exit(1)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		os.Stdout.WriteString("Welcome to the box!\n") // a chatty login script
		json.NewEncoder(os.Stdout).Encode(EnsureInfo{Protocol: ProtocolVersion, Socket: SocketPath(), Version: "test"})
		os.Exit(0)
	case "relay":
		local, remote, _ := strings.Cut(os.Getenv("REX_FW"), ":")
		ln, err := net.Listen("unix", local)
		if err != nil {
			os.Exit(255)
		}
		for {
			in, err := ln.Accept()
			if err != nil {
				os.Exit(0)
			}
			go func() {
				out, err := net.Dial("unix", remote)
				if err != nil {
					in.Close()
					return
				}
				go func() { io.Copy(out, in); out.Close() }()
				io.Copy(in, out)
				in.Close()
			}()
		}
	}
	os.Exit(m.Run())
}

func TestTunnelArgsIncludeLoopbackBrowserProxy(t *testing.T) {
	args := tunnelArgs("build-box", "/tmp/local.sock", "/tmp/remote.sock", 43127)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-D 127.0.0.1:43127") {
		t.Fatalf("SOCKS forward missing: %v", args)
	}
	if !strings.Contains(joined, "-L /tmp/local.sock:/tmp/remote.sock") {
		t.Fatalf("session socket forward missing: %v", args)
	}
	if !slices.Contains(args, "ControlPath=none") {
		t.Fatalf("tunnel can reuse a shared SSH connection: %v", args)
	}
}

const fakeSSH = `#!/bin/sh
case " $* " in
*" -N "*)
  while [ $# -gt 0 ]; do [ "$1" = "-L" ] && fw=$2; [ "$1" = "-D" ] && dyn=$2; shift; done
  if [ -n "$REX_FAKE_TAKEN" ] && [ -n "$dyn" ] && [ ! -e "$REX_FAKE_TAKEN" ]; then
    echo "${dyn#127.0.0.1:}" > "$REX_FAKE_TAKEN"
    echo "bind [127.0.0.1]:${dyn#127.0.0.1:}: Address already in use" >&2
    echo "channel_setup_fwd_listener_tcpip: cannot listen to port: ${dyn#127.0.0.1:}" >&2
    echo "Could not request local forwarding." >&2
    exit 255
  fi
  exec env REX_TEST_HELPER=relay REX_FW="$fw" "$REX_TESTBIN" ;;
*)
  if [ -n "$REX_FAKE_MISSING" ]; then echo "sh: 1: exec: larik: not found" >&2; exit 127; fi
  exec env REX_TEST_HELPER=ensure LARIK_DESKTOP_DIR="$REX_REMOTE_DIR" "$REX_TESTBIN" ;;
esac
`

func useFakeSSH(t *testing.T) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "ssh")
	if err := os.WriteFile(bin, []byte(fakeSSH), 0o700); err != nil {
		t.Fatal(err)
	}
	exe, _ := os.Executable()
	t.Setenv("REX_TESTBIN", exe)
	old := sshCommand
	sshCommand = bin
	t.Cleanup(func() { sshCommand = old })
}

// TestConnectRemoteThroughATunnel connects to "another machine" through a
// fake ssh: its server is started for it, its socket forwarded, and a
// session's stream attaches through the forwarding too.
func TestConnectRemoteThroughATunnel(t *testing.T) {
	useFakeSSH(t)
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(t.TempDir(), "here"))
	t.Setenv("REX_REMOTE_DIR", filepath.Join(t.TempDir(), "there"))

	c, tun, err := ConnectRemote(context.Background(), "me@box", "")
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()
	// Shut down through the server's socket even after closing the tunnel.
	defer func() {
		cleanup, err := ConnectWith(func() (net.Conn, error) { return net.Dial("unix", tun.Info.Socket) })
		if err == nil {
			defer cleanup.Close()
			cleanup.Shutdown()
		}
	}()
	if tun.Info.Version != "test" || !strings.HasPrefix(tun.Local, Dir()) && !strings.HasPrefix(tun.Local, os.TempDir()) {
		t.Fatalf("tunnel %+v", tun)
	}
	h, err := c.Hello()
	if err != nil || h.Version != ProtocolVersion {
		t.Fatalf("hello %+v %v", h, err)
	}
	info, err := c.Create(CreateOptions{Command: []string{"sh", "-c", "echo over-the-tunnel; sleep 5"}, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	s := c.Stream(info.ID, 80, 24)
	defer s.Close()
	s.Resize(80, 24)
	got := make(chan string, 1)
	go func() {
		var all []byte
		buf := make([]byte, 4096)
		for {
			n, err := s.Read(buf)
			all = append(all, buf[:n]...)
			if strings.Contains(string(all), "over-the-tunnel") || err != nil {
				got <- string(all)
				return
			}
		}
	}()
	select {
	case out := <-got:
		if !strings.Contains(out, "over-the-tunnel") {
			t.Fatalf("stream read %q", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no output through the tunnel")
	}

	// The forwarding ending ends the connection.
	tun.Close()
	select {
	case <-c.Closed():
	case <-time.After(3 * time.Second):
		t.Fatal("client not closed after the tunnel ended")
	}
	if _, err := os.Stat(tun.Local); !os.IsNotExist(err) {
		t.Fatalf("tunnel socket after disconnect: %v", err)
	}

	reconnected, next, err := ConnectRemote(context.Background(), "me@box", "")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	defer reconnected.Close()
	tun.Close() // A repeated close must leave the new socket alone.
	if _, err := os.Stat(next.Local); err != nil {
		t.Fatalf("reconnected socket: %v", err)
	}
	if sessions, err := reconnected.List(); err != nil || !slices.ContainsFunc(sessions, func(s SessionInfo) bool { return s.ID == info.ID }) {
		t.Fatalf("remote session missing after reconnect: %v %v", sessions, err)
	}
}

func TestConnectRemoteWithoutLarik(t *testing.T) {
	useFakeSSH(t)
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	t.Setenv("REX_FAKE_MISSING", "1")
	_, _, err := ConnectRemote(context.Background(), "box", "")
	if err == nil || !strings.Contains(err.Error(), "not installed on box") || !strings.Contains(err.Error(), InstallHint) {
		t.Fatalf("err = %v", err)
	}
	if _, _, err := ConnectRemote(context.Background(), "-oProxyCommand=evil", ""); err == nil {
		t.Fatal("an ssh option was taken for a destination")
	}
	if _, _, err := ConnectRemote(context.Background(), "box", "larik; rm -rf ~"); err == nil {
		t.Fatal("a larik path with shell code was taken")
	}
}

// TestEnsureCommandRunsInLoginShells runs the remote command ssh would
// send through each login shell there is here, with a fake larik.
func TestEnsureCommandRunsInLoginShells(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "larik"), []byte("#!/bin/sh\necho \"ARGS:$*\"\n"), 0o700)
	args, err := ensureArgs("box", filepath.Join(bin, "larik"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(args, "ControlPath=none") {
		t.Fatalf("remote ensure can start a persistent SSH connection: %v", args)
	}
	if args[len(args)-2] != "box" || args[len(args)-3] != "--" {
		t.Fatalf("destination is not after --: %q", args)
	}
	remoteCmd := args[len(args)-1]
	for _, shell := range []string{"/bin/sh", "/bin/bash", "/bin/zsh", "/opt/homebrew/bin/fish", "/usr/bin/fish"} {
		if _, err := os.Stat(shell); err != nil {
			continue
		}
		// sshd runs the command with the user's shell, as -c.
		cmd := exec.Command(shell, "-c", remoteCmd)
		cmd.Env = []string{"HOME=" + t.TempDir(), "SHELL=" + shell, "PATH=/usr/bin:/bin"}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "ARGS:desktop remote-ensure") {
			t.Errorf("%s: %v: %s", shell, err, out)
		}
	}
	if _, err := ensureArgs("box", "larik$(id)"); err == nil {
		t.Fatal("shell code accepted as larik path")
	}
}

func TestRemoteLarikRunsInLoginShells(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "larik"), []byte("#!/bin/sh\necho \"ARGS:$*\"\n"), 0o700)
	cmd, err := RemoteLarik("box", filepath.Join(bin, "larik"), "trace", "--no-open", "--allow-host", "192.0.2.4")
	if err != nil {
		t.Fatal(err)
	}
	args := cmd.Args[1:]
	if args[0] != "-T" || !slices.Contains(args, "BatchMode=yes") || args[len(args)-2] != "box" || args[len(args)-3] != "--" {
		t.Fatalf("ssh args = %q", args)
	}
	sh := exec.Command("/bin/sh", "-c", args[len(args)-1])
	sh.Env = []string{"HOME=" + t.TempDir(), "SHELL=/bin/sh", "PATH=/usr/bin:/bin"}
	if out, err := sh.CombinedOutput(); err != nil || !strings.Contains(string(out), "ARGS:trace --no-open --allow-host 192.0.2.4") {
		t.Fatalf("%v: %s", err, out)
	}
	for _, bad := range [][]string{{"trace;id"}, {"$(id)"}, {"a b"}} {
		if _, err := RemoteLarik("box", "larik", bad...); err == nil {
			t.Errorf("shell code accepted as an argument: %q", bad)
		}
	}
	if _, err := RemoteLarik("-oProxyCommand=evil", "larik"); err == nil {
		t.Error("an ssh option was taken for a destination")
	}
}

func TestParseEnsure(t *testing.T) {
	info, ok := parseEnsure([]byte("motd {not json\n{\"protocol\":1,\"socket\":\"/s\"}\n"))
	if !ok || info.Socket != "/s" || info.Protocol != 1 {
		t.Fatalf("parseEnsure = %+v %v", info, ok)
	}
	if _, ok := parseEnsure([]byte("{}\n")); ok {
		t.Fatal("a line with no socket was taken")
	}
}

// TestConnectRemoteRetriesATakenProxyPort: when another program takes the
// SOCKS port before ssh binds it, the connection tries once more with
// another port instead of failing.
func TestConnectRemoteRetriesATakenProxyPort(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the browser proxy forward is macOS only")
	}
	useFakeSSH(t)
	t.Setenv("LARIK_DESKTOP_DIR", filepath.Join(t.TempDir(), "here"))
	t.Setenv("REX_REMOTE_DIR", filepath.Join(t.TempDir(), "there"))
	taken := filepath.Join(t.TempDir(), "taken")
	t.Setenv("REX_FAKE_TAKEN", taken)

	c, tun, err := ConnectRemote(context.Background(), "me@box", "")
	if err != nil {
		t.Fatal(err)
	}
	defer tun.Close()
	defer c.Shutdown()
	first, err := os.ReadFile(taken)
	if err != nil {
		t.Fatal("the first ssh did not fail on its proxy port")
	}
	if _, err := c.Hello(); err != nil {
		t.Fatalf("hello after retry: %v", err)
	}
	if tun.ProxyPort == 0 || strings.TrimSpace(string(first)) == strconv.Itoa(tun.ProxyPort) {
		t.Fatalf("proxy port %d after the taken %s", tun.ProxyPort, first)
	}
}

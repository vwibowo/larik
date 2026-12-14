package mcp

// The model reaches MCP servers from bash, with `larik mcp`, rather than as
// tools of its own (the FreeHand approach): the tool list stays fixed and
// small, and a server's tools cost nothing until the model asks for them.
//
// Inside a session, `larik mcp` asks the session that ran it over a
// private Unix socket. The session's connections stay warm, and the
// credentials a server needs stay in the session: bash commands run with
// credential variables scrubbed, so a child process couldn't start an
// authenticated server itself. Outside a session `larik mcp` connects the
// configured servers itself (Exec on a fresh Manager).

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"larik/internal/llm"
)

// Environment variables that point `larik mcp` at its session's bridge.
const (
	BridgeSocketEnv = "LARIK_MCP_SOCKET"
	BridgeTokenEnv  = "LARIK_MCP_TOKEN"
)

// Request is one `larik mcp` command.
type Request struct {
	Token     string          `json:"token,omitempty"`
	Action    string          `json:"action"` // list, describe, call, resources, read
	Server    string          `json:"server,omitempty"`
	Tool      string          `json:"tool,omitempty"` // tool name, or resource URI for read
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// Response is what the command prints. IsError means the command fails:
// a bad request, or a tool that reported an error.
type Response struct {
	Output  string `json:"output"`
	IsError bool   `json:"is_error,omitempty"`
}

// maxBridgeRequest bounds one request (mostly tool arguments).
const maxBridgeRequest = 8 << 20

// Exec runs one request against m's servers. Images a tool or resource
// returns are written under imageDir, and their paths printed, since a
// shell command's output is text.
func (m *Manager) Exec(ctx context.Context, req Request, imageDir string) Response {
	switch req.Action {
	case "list":
		return m.execList(ctx, req.Server)
	case "describe":
		t, err := m.lookup(ctx, req.Server, req.Tool)
		if err != nil {
			return Response{Output: err.Error(), IsError: true}
		}
		return Response{Output: describe(t)}
	case "call":
		t, err := m.lookup(ctx, req.Server, req.Tool)
		if err != nil {
			return Response{Output: err.Error(), IsError: true}
		}
		args := req.Arguments
		if len(strings.TrimSpace(string(args))) == 0 {
			args = json.RawMessage(`{}`)
		}
		if err := t.ValidateInput(args); err != nil {
			return Response{Output: fmt.Sprintf("invalid arguments for %s %s: %v\nRun `larik mcp describe %s %s` for the schema.", t.server, t.remote, err, t.server, t.remote), IsError: true}
		}
		r := t.Run(ctx, nil, args)
		return Response{Output: withImages(r.Content, r.Images, imageDir), IsError: r.IsError}
	case "resources":
		m.waitConnected(ctx)
		rs, err := m.Resources(ctx, req.Server)
		var b strings.Builder
		for _, r := range rs {
			fmt.Fprintf(&b, "%s %s", r.Server, r.URI)
			if d := firstLine(r.Description, r.Name); d != "" {
				b.WriteString(" — " + d)
			}
			b.WriteString("\n")
		}
		if err != nil {
			fmt.Fprintf(&b, "error: %v\n", err)
		}
		if b.Len() == 0 {
			return Response{Output: "No resources."}
		}
		return Response{Output: strings.TrimRight(b.String(), "\n"), IsError: err != nil && len(rs) == 0}
	case "read":
		m.waitConnected(ctx)
		blocks, err := m.ReadResource(ctx, req.Server, req.Tool)
		if err != nil {
			return Response{Output: err.Error(), IsError: true}
		}
		var parts []string
		var images []llm.Block
		for _, bl := range blocks {
			if bl.Type == llm.BlockImage {
				images = append(images, bl)
				continue
			}
			parts = append(parts, bl.Text)
		}
		return Response{Output: withImages(strings.Join(parts, "\n"), images, imageDir)}
	}
	return Response{Output: fmt.Sprintf("unknown action %q (list, describe, call, resources, read)", req.Action), IsError: true}
}

// waitConnected starts approved servers and waits, bounded, for them.
func (m *Manager) waitConnected(ctx context.Context) {
	m.Start()
	ctx, cancel := context.WithTimeout(ctx, ConnectTimeout+5*time.Second)
	defer cancel()
	m.Tools(ctx)
}

func (m *Manager) execList(ctx context.Context, only string) Response {
	m.waitConnected(ctx)
	byServer := map[string][]*tool{}
	for _, t := range m.Tools(ctx) {
		t := t.(*tool)
		byServer[t.server] = append(byServer[t.server], t)
	}
	var b strings.Builder
	found := false
	for _, st := range m.Statuses() {
		if only != "" && st.Name != only {
			continue
		}
		found = true
		switch st.State {
		case StateConnected:
			ts := byServer[st.Name]
			sort.Slice(ts, func(i, j int) bool { return ts[i].remote < ts[j].remote })
			fmt.Fprintf(&b, "%s (%d tools)\n", st.Name, len(ts))
			for _, t := range ts {
				fmt.Fprintf(&b, "  %s", t.remote)
				if d := firstLine(strings.TrimPrefix(t.spec.Description, fmt.Sprintf("[MCP server %q] ", t.server)), ""); d != "" {
					b.WriteString(" — " + d)
				}
				b.WriteString("\n")
			}
		case StateNeedsApproval:
			fmt.Fprintf(&b, "%s: not approved; the user can review it and run /mcp approve %s\n", st.Name, st.Name)
		case StateNeedsAuth:
			fmt.Fprintf(&b, "%s: needs sign-in; the user can run /mcp login %s\n", st.Name, st.Name)
		case StateFailed:
			fmt.Fprintf(&b, "%s: failed: %s\n", st.Name, st.Err)
		default:
			fmt.Fprintf(&b, "%s: %s\n", st.Name, st.State)
		}
	}
	if only != "" && !found {
		return Response{Output: fmt.Sprintf("no MCP server named %q", only), IsError: true}
	}
	if b.Len() == 0 {
		return Response{Output: "No MCP servers are configured."}
	}
	return Response{Output: strings.TrimRight(b.String(), "\n")}
}

// lookup finds a connected server's tool by its name on the server or its
// mcp__ name.
func (m *Manager) lookup(ctx context.Context, server, name string) (*tool, error) {
	if server == "" || name == "" {
		return nil, errors.New("name a server and a tool: larik mcp describe SERVER TOOL")
	}
	m.waitConnected(ctx)
	for _, t := range m.Tools(ctx) {
		t := t.(*tool)
		if t.server == server && (t.remote == name || t.spec.Name == name) {
			return t, nil
		}
	}
	for _, st := range m.Statuses() {
		if st.Name == server {
			if st.State != StateConnected {
				return nil, fmt.Errorf("MCP server %q is %s; run `larik mcp list` for details", server, st.State)
			}
			return nil, fmt.Errorf("MCP server %q has no tool %q; run `larik mcp list %s`", server, name, server)
		}
	}
	return nil, fmt.Errorf("no MCP server named %q; run `larik mcp list`", server)
}

func describe(t *tool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", t.server, t.remote)
	if d := strings.TrimSpace(strings.TrimPrefix(t.spec.Description, fmt.Sprintf("[MCP server %q] ", t.server))); d != "" {
		b.WriteString(d + "\n")
	}
	if t.readOnly {
		b.WriteString("Declared read-only.\n")
	}
	schema := []byte(t.spec.Schema)
	var v any
	if json.Unmarshal(schema, &v) == nil {
		if pretty, err := json.MarshalIndent(v, "", "  "); err == nil {
			schema = pretty
		}
	}
	fmt.Fprintf(&b, "Input schema:\n%s\nCall: larik mcp call %s %s '<JSON arguments>'", schema, t.server, t.remote)
	return b.String()
}

func firstLine(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		s = fallback
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if r := []rune(s); len(r) > 120 {
		s = string(r[:119]) + "…"
	}
	return s
}

// withImages saves images to files and adds their paths to text.
func withImages(text string, images []llm.Block, dir string) string {
	if len(images) == 0 {
		return text
	}
	if dir == "" {
		return text + fmt.Sprintf("\n(%d image(s) not saved)", len(images))
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return text + fmt.Sprintf("\n(%d image(s) not saved: %v)", len(images), err)
	}
	for i, img := range images {
		data, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			continue
		}
		ext := strings.TrimPrefix(img.MediaType, "image/")
		f, err := os.CreateTemp(dir, fmt.Sprintf("image-%d-*.%s", i+1, ext))
		if err != nil {
			continue
		}
		_, err = f.Write(data)
		f.Close()
		if err == nil {
			text += fmt.Sprintf("\n[image %d saved to %s]", i+1, f.Name())
		}
	}
	return text
}

// Bridge serves `larik mcp` commands from a session's bash commands.
type Bridge struct {
	m     *Manager
	ln    net.Listener
	dir   string
	token string
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup
	once  sync.Once
}

// ServeBridge listens on a Unix socket in a new private directory. Only a
// client that presents the token (passed in Env) is served.
func (m *Manager) ServeBridge() (*Bridge, error) {
	dir, err := os.MkdirTemp("", "larik-mcp-")
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		ln.Close()
		os.RemoveAll(dir)
		return nil, err
	}
	ctx, stop := context.WithCancel(context.Background())
	b := &Bridge{m: m, ln: ln, dir: dir, token: hex.EncodeToString(raw), ctx: ctx, stop: stop}
	b.wg.Add(1)
	go b.accept()
	return b, nil
}

// Env is what a bash command needs to reach the bridge.
func (b *Bridge) Env() []string {
	if b == nil {
		return nil
	}
	return []string{BridgeSocketEnv + "=" + b.ln.Addr().String(), BridgeTokenEnv + "=" + b.token}
}

// Close stops serving, cancels calls in flight and removes the socket.
func (b *Bridge) Close() {
	if b == nil {
		return
	}
	b.once.Do(func() {
		b.stop()
		b.ln.Close()
		b.wg.Wait()
		os.RemoveAll(b.dir)
	})
}

func (b *Bridge) accept() {
	defer b.wg.Done()
	for {
		conn, err := b.ln.Accept()
		if err != nil {
			return
		}
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			defer conn.Close()
			b.serve(conn)
		}()
	}
}

func (b *Bridge) serve(conn net.Conn) {
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	// The client closing its side (an interrupted command) cancels the call.
	go func() {
		<-ctx.Done()
		conn.SetDeadline(time.Now())
	}()
	var req Request
	r := bufio.NewReader(&limitedReader{r: conn, n: maxBridgeRequest})
	if err := json.NewDecoder(r).Decode(&req); err != nil {
		json.NewEncoder(conn).Encode(Response{Output: "bad request: " + err.Error(), IsError: true})
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(b.token)) != 1 {
		json.NewEncoder(conn).Encode(Response{Output: "bad bridge token", IsError: true})
		return
	}
	go func() {
		// A read after the request returns only when the client goes away.
		var one [1]byte
		if _, err := conn.Read(one[:]); err != nil {
			cancel()
		}
	}()
	resp := b.m.Exec(ctx, req, filepath.Join(b.dir, "images"))
	json.NewEncoder(conn).Encode(resp)
}

type limitedReader struct {
	r io.Reader
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("request too large")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// CallBridge sends req to the bridge named by the environment. ok is false
// when no bridge is configured, so the caller can fall back to Exec.
func CallBridge(ctx context.Context, req Request) (resp Response, ok bool, err error) {
	socket := os.Getenv(BridgeSocketEnv)
	if socket == "" {
		return Response{}, false, nil
	}
	req.Token = os.Getenv(BridgeTokenEnv)
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return Response{}, true, fmt.Errorf("reach the Larik session's MCP bridge: %w", err)
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		conn.SetDeadline(time.Now())
	}()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return Response{}, true, err
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return Response{}, true, fmt.Errorf("read the MCP bridge's answer: %w", err)
	}
	return resp, true, nil
}

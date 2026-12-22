// Package mcp is a small MCP client for `larik-rook mcp tools|call`. The model reaches servers through bash,
// so their tools are never in its tool list and no schema is in its context until it asks for one.
// The client asks for tools and nothing else: a server's own requests (sampling, roots, elicitation) are
// answered "not supported".
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	Protocol = "2025-06-18"
	Timeout  = 120 * time.Second
)

// Server is one entry of "mcp_servers" in config.json: a command (stdio) or a url (streamable HTTP).
type Server struct {
	Command string            `json:"command,omitempty"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Cwd     string            `json:"cwd,omitempty"`
	URL     string            `json:"url,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// Usable reports whether the entry names something to start or reach.
func (s Server) Usable() bool { return s.Command != "" || s.URL != "" }

// Describe is the entry in words, for lists.
func (s Server) Describe() string {
	if s.URL != "" {
		return s.URL
	}
	return strings.Join(append([]string{s.Command}, s.Args...), " ")
}

var envRef = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

// Expand replaces ${NAME} with the environment's value; an unset name becomes nothing, so no secret has to be
// written into the config file.
func Expand(v string) string {
	return envRef.ReplaceAllStringFunc(v, func(m string) string { return os.Getenv(m[2 : len(m)-1]) })
}

// Error is a failure to reach a server or an error the server answered.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(format string, a ...any) error { return &Error{fmt.Sprintf(format, a...)} }

type msg = map[string]any

type transport interface {
	send(ctx context.Context, m msg) error
	receive(ctx context.Context) (msg, error)
	close()
}

// ---- stdio ---------------------------------------------------------------------------------------------------- //

type stdio struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	lines  chan msg
	done   chan struct{}
	mu     sync.Mutex
	stderr bytes.Buffer
	reaped sync.Once
}

func newStdio(s Server) (*stdio, error) {
	c := exec.Command(s.Command, s.Args...)
	c.Dir = s.Cwd
	if s.Cwd == "~" || strings.HasPrefix(s.Cwd, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			c.Dir = home
			if s.Cwd != "~" {
				c.Dir = filepath.Join(home, strings.TrimPrefix(s.Cwd, "~/"))
			}
		}
	}
	c.Env = os.Environ()
	for k, v := range s.Env {
		c.Env = append(c.Env, k+"="+Expand(v))
	}
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	t := &stdio{cmd: c, in: in, lines: make(chan msg, 64), done: make(chan struct{})}
	c.Stderr = &lockedWriter{&t.mu, &t.stderr}
	if err := c.Start(); err != nil {
		return nil, errf("could not start %q: %v", s.Command, err)
	}
	go func() {
		defer close(t.done)
		sc := bufio.NewScanner(out)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		for sc.Scan() {
			var m msg
			if json.Unmarshal(sc.Bytes(), &m) == nil { // a server may print log lines on stdout
				t.lines <- m
			}
		}
	}()
	return t, nil
}

type lockedWriter struct {
	mu *sync.Mutex
	b  *bytes.Buffer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.b.Len() < 8192 {
		w.b.Write(p)
	}
	return len(p), nil
}

func (t *stdio) said() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(t.stderr.String())
	if len(s) > 500 {
		s = s[len(s)-500:]
	}
	return s
}

func (t *stdio) send(ctx context.Context, m msg) error {
	b, _ := json.Marshal(m)
	// A server that stops reading fills the pipe and blocks the write, so the write must not hold the call past its
	// deadline. close() ends the pipe, which releases the writer.
	res := make(chan error, 1)
	go func() {
		_, err := t.in.Write(append(b, '\n'))
		res <- err
	}()
	select {
	case err := <-res:
		if err != nil {
			return errf("the server is not running%s", suffix(t.said()))
		}
		return nil
	case <-ctx.Done():
		return errf("the server did not accept the request in time")
	}
}

func (t *stdio) receive(ctx context.Context) (msg, error) {
	select {
	case m := <-t.lines:
		return m, nil
	case <-t.done:
		select { // output that arrived just before the process ended
		case m := <-t.lines:
			return m, nil
		default:
		}
		t.reap() // stderr is copied by a goroutine that only Wait joins: without it the message can be cut short
		return nil, errf("the server ended without answering%s", suffix(t.said()))
	case <-ctx.Done():
		return nil, errf("no answer from the server in time")
	}
}

func (t *stdio) close() {
	_ = t.in.Close()
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
		_ = t.cmd.Process.Kill()
	}
	t.reap()
}

// reap waits for the process and for its stderr to be fully copied. It is safe to call twice.
func (t *stdio) reap() { t.reaped.Do(func() { _ = t.cmd.Wait() }) }

func suffix(s string) string {
	if s == "" {
		return ""
	}
	return ": " + s
}

// ---- streamable HTTP ------------------------------------------------------------------------------------------ //

type httpT struct {
	url, session, version string
	headers               map[string]string
	inbox                 []msg
	cl                    *http.Client
}

func newHTTP(s Server) *httpT {
	h := map[string]string{}
	for k, v := range s.Headers {
		h[k] = Expand(v)
	}
	return &httpT{url: s.URL, headers: h, cl: &http.Client{
		// Never follow a redirect: the configured headers (often a token) are for this address only.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (t *httpT) send(ctx context.Context, m msg) error {
	b, _ := json.Marshal(m)
	req, err := http.NewRequestWithContext(ctx, "POST", t.url, bytes.NewReader(b))
	if err != nil {
		return errf("bad server url: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("User-Agent", "larik-rook")
	for k, v := range t.headers {
		req.Header.Set(k, v)
	}
	if t.session != "" {
		req.Header.Set("Mcp-Session-Id", t.session)
	}
	if t.version != "" {
		req.Header.Set("MCP-Protocol-Version", t.version)
	}
	resp, err := t.cl.Do(req)
	if err != nil {
		return errf("could not reach %s (%v)", t.url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return errf("the server redirected (HTTP %d) to %s; redirects are not followed, because the configured headers "+
			"are for this address only. Check the complete endpoint before changing the server's url",
			resp.StatusCode, resp.Header.Get("Location"))
	}
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return errf("the server answered HTTP %d%s", resp.StatusCode, suffix(strings.TrimSpace(string(body))))
	}
	if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
		t.session = s
	}
	kind, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
	if strings.TrimSpace(kind) == "text/event-stream" {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 64<<20)
		var data []string
		flush := func() {
			if len(data) > 0 {
				t.take(strings.Join(data, "\n"))
				data = nil
			}
		}
		_, isRequest := m["method"]
		for sc.Scan() {
			line := strings.TrimRight(sc.Text(), "\r")
			switch {
			case strings.HasPrefix(line, "data:"):
				data = append(data, strings.TrimLeft(line[5:], " "))
			case line == "":
				flush()
				// The answer is here: a server may keep the stream open, which must not delay the turn.
				if isRequest && t.answered(m["id"]) {
					return nil
				}
			}
		}
		flush()
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if len(bytes.TrimSpace(body)) > 0 {
		t.take(string(body))
	}
	return nil
}

// answered reports whether the inbox holds the reply to request id.
func (t *httpT) answered(id any) bool {
	var want float64
	switch v := id.(type) {
	case int:
		want = float64(v)
	case float64:
		want = v
	default:
		return false
	}
	for _, in := range t.inbox {
		if _, isReq := in["method"]; isReq {
			continue
		}
		if got, ok := in["id"].(float64); ok && got == want {
			return true
		}
	}
	return false
}

func (t *httpT) take(text string) {
	var one msg
	if json.Unmarshal([]byte(text), &one) == nil {
		t.inbox = append(t.inbox, one)
		return
	}
	var many []msg
	if json.Unmarshal([]byte(text), &many) == nil {
		t.inbox = append(t.inbox, many...)
	}
}

func (t *httpT) receive(context.Context) (msg, error) {
	if len(t.inbox) == 0 {
		return nil, errf("the server's answer did not hold the reply that was asked for")
	}
	m := t.inbox[0]
	t.inbox = t.inbox[1:]
	return m, nil
}

func (t *httpT) close() {}

// ---- client --------------------------------------------------------------------------------------------------- //

// Client talks to one server.
type Client struct {
	t       transport
	n       int
	timeout time.Duration
}

// Open starts or reaches the server and runs the initialize handshake.
func Open(ctx context.Context, s Server, timeout time.Duration) (*Client, error) {
	var t transport
	if s.URL != "" {
		t = newHTTP(s)
	} else {
		st, err := newStdio(s)
		if err != nil {
			return nil, err
		}
		t = st
	}
	c := &Client{t: t, timeout: timeout}
	hello, err := c.request(ctx, "initialize", msg{"protocolVersion": Protocol, "capabilities": msg{},
		"clientInfo": msg{"name": "larik-rook", "version": "0"}})
	if err == nil {
		if h, ok := t.(*httpT); ok {
			h.version = Protocol
			if v, _ := hello["protocolVersion"].(string); v != "" {
				h.version = v
			}
		}
		err = t.send(ctx, msg{"jsonrpc": "2.0", "method": "notifications/initialized"})
	}
	if err != nil {
		t.close()
		return nil, err
	}
	return c, nil
}

// Close ends the connection (and a stdio server's process).
func (c *Client) Close() { c.t.close() }

func (c *Client) request(ctx context.Context, method string, params msg) (msg, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	c.n++
	want := float64(c.n)
	m := msg{"jsonrpc": "2.0", "id": c.n, "method": method}
	if params != nil {
		m["params"] = params
	}
	if err := c.t.send(ctx, m); err != nil {
		return nil, err
	}
	for {
		in, err := c.t.receive(ctx)
		if err != nil {
			return nil, err
		}
		if method, ok := in["method"].(string); ok { // the server's own request or notification, not our answer
			if id, has := in["id"]; has {
				reply := msg{"error": msg{"code": -32601, "message": "not supported by this client"}}
				if method == "ping" {
					reply = msg{"result": msg{}}
				}
				reply["jsonrpc"], reply["id"] = "2.0", id
				_ = c.t.send(ctx, reply)
			}
			continue
		}
		if id, _ := in["id"].(float64); id != want {
			continue
		}
		if e, ok := in["error"]; ok && e != nil {
			if em, ok := e.(map[string]any); ok {
				return nil, errf("%v", em["message"])
			}
			return nil, errf("%v", e)
		}
		res, _ := in["result"].(map[string]any)
		return res, nil
	}
}

// Tool is a tool a server offers.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// Tools lists every tool, following the server's pages.
func (c *Client) Tools(ctx context.Context) ([]Tool, error) {
	var out []Tool
	seen := map[string]bool{}
	var cursor string
	for page := 0; page < 50; page++ {
		var params msg
		if cursor != "" {
			params = msg{"cursor": cursor}
		}
		res, err := c.request(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		b, _ := json.Marshal(res["tools"])
		var ts []Tool
		_ = json.Unmarshal(b, &ts)
		for _, t := range ts {
			if t.Name != "" {
				out = append(out, t)
			}
		}
		next, _ := res["nextCursor"].(string)
		if next == "" {
			return out, nil
		}
		if seen[next] {
			return nil, errf("the server returned a repeated tools/list cursor")
		}
		seen[next], cursor = true, next
	}
	return nil, errf("the server's tool list exceeded 50 pages; the list is incomplete")
}

// Result is what a tool call returned.
type Result struct {
	Content           []map[string]any `json:"content"`
	StructuredContent any              `json:"structuredContent"`
	IsError           bool             `json:"isError"`
}

// Call runs a tool.
func (c *Client) Call(ctx context.Context, tool string, args map[string]any) (*Result, error) {
	if args == nil {
		args = map[string]any{}
	}
	res, err := c.request(ctx, "tools/call", msg{"name": tool, "arguments": args})
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(res)
	var r Result
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, errf("the server's result could not be read: %v", err)
	}
	return &r, nil
}

// Format renders a result as text for the model. Binary parts (images, audio, blobs) are written under outDir
// and shown as a path, so no base64 reaches the context.
func (r *Result) Format(outDir string) string {
	var parts []string
	for i, c := range r.Content {
		switch c["type"] {
		case "text":
			parts = append(parts, fmt.Sprint(c["text"]))
		case "image", "audio":
			parts = append(parts, saveBlob(outDir, fmt.Sprint(c["data"]), fmt.Sprint(c["mimeType"]), i, fmt.Sprint(c["type"])))
		case "resource":
			res, _ := c["resource"].(map[string]any)
			if t, ok := res["text"].(string); ok {
				parts = append(parts, t)
			} else if blob, ok := res["blob"].(string); ok {
				parts = append(parts, saveBlob(outDir, blob, fmt.Sprint(res["mimeType"]), i, "resource"))
			}
		default:
			b, _ := json.Marshal(c)
			parts = append(parts, string(b))
		}
	}
	if len(parts) == 0 && r.StructuredContent != nil {
		b, _ := json.MarshalIndent(r.StructuredContent, "", " ")
		parts = append(parts, string(b))
	}
	return strings.Join(parts, "\n")
}

var safeExt = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

func saveBlob(dir, b64, mime string, i int, kind string) string {
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "[" + kind + ": invalid base64]"
	}
	ext := "bin"
	if _, sub, ok := strings.Cut(mime, "/"); ok {
		sub, _, _ = strings.Cut(sub, ";")
		sub, _, _ = strings.Cut(sub, "+")
		if safeExt.MatchString(sub) { // the extension comes from the server: only a plain one is used
			ext = sub
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "[" + kind + " not saved: " + err.Error() + "]"
	}
	f, err := os.CreateTemp(dir, fmt.Sprintf("part%d-*.%s", i, ext))
	if err != nil {
		return "[" + kind + " not saved: " + err.Error() + "]"
	}
	defer f.Close()
	_, _ = f.Write(data)
	return fmt.Sprintf("[%s %s, %d bytes: %s]", kind, mime, len(data), f.Name())
}

// Note is what a session's first message says about the servers: their names, and how bash reaches them.
func Note(names []string, command string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<mcp_servers>\nMCP servers the person has set up, reached from bash: `%s tools <server>` lists a "+
		"server's tools, `%s tools <server> <tool>` shows one with its input schema, and `%s call <server> <tool> "+
		"'<JSON arguments>'` calls it.\n", command, command, command)
	for _, n := range names {
		b.WriteString("- " + n + "\n")
	}
	b.WriteString("</mcp_servers>")
	return b.String()
}

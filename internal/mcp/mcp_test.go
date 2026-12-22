package mcp

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestMain doubles as a tiny stdio MCP server when LARIK_FAKE_MCP is set.
func TestMain(m *testing.M) {
	if os.Getenv("LARIK_FAKE_MCP") != "" {
		fakeServer()
		return
	}
	os.Exit(m.Run())
}

func fakeServer() {
	out := json.NewEncoder(os.Stdout)
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		id, has := m["id"]
		if !has {
			continue // a notification
		}
		method, _ := m["method"].(string)
		os.Stdout.WriteString("log line that is not JSON\n")
		switch method {
		case "initialize":
			_ = out.Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"protocolVersion": Protocol}})
		case "tools/list":
			p, _ := m["params"].(map[string]any)
			if p["cursor"] == "p2" {
				_ = out.Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"tools": []msg{{"name": "second"}}}})
			} else {
				// a server request before the answer: the client must reply and keep waiting
				_ = out.Encode(msg{"jsonrpc": "2.0", "id": 99, "method": "ping"})
				_ = out.Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"nextCursor": "p2",
					"tools": []msg{{"name": "echo", "description": "Echoes", "inputSchema": msg{"type": "object"}}}}})
			}
		case "tools/call":
			p, _ := m["params"].(map[string]any)
			args, _ := p["arguments"].(map[string]any)
			_ = out.Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"content": []msg{
				{"type": "text", "text": "echo: " + args["text"].(string)},
				{"type": "image", "mimeType": "image/png", "data": base64.StdEncoding.EncodeToString([]byte("PNG"))},
				{"type": "image", "mimeType": "image/../x", "data": base64.StdEncoding.EncodeToString([]byte("B"))}}}})
		}
	}
}

func TestStdioListsPagesAndCalls(t *testing.T) {
	exe, _ := os.Executable()
	c, err := Open(context.Background(), Server{Command: exe, Env: map[string]string{"LARIK_FAKE_MCP": "1"}}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	tools, err := c.Tools(context.Background())
	if err != nil || len(tools) != 2 || tools[0].Name != "echo" || tools[1].Name != "second" {
		t.Fatalf("%+v %v", tools, err)
	}
	res, err := c.Call(context.Background(), "echo", map[string]any{"text": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	out := res.Format(dir)
	if !strings.HasPrefix(out, "echo: hi\n[image image/png, 3 bytes: "+dir) || strings.Contains(out, "PNG\n") {
		t.Fatal(out)
	}
	if !strings.Contains(out, ".bin]") { // an extension that is not plain must not reach the file name
		t.Fatalf("unsafe mime extension should fall back to .bin: %s", out)
	}
}

func TestStdioStartFailure(t *testing.T) {
	_, err := Open(context.Background(), Server{Command: "/nonexistent/server"}, time.Second)
	if err == nil || !strings.Contains(err.Error(), "could not start") {
		t.Fatal(err)
	}
}

func TestStdioServerThatExitsReportsStderr(t *testing.T) {
	_, err := Open(context.Background(), Server{Command: "sh", Args: []string{"-c", "echo boom >&2; exit 1"}}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatal(err)
	}
}

func TestHTTPJSONAndSSEWithSession(t *testing.T) {
	var sessions []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		sessions = append(sessions, r.Header.Get("Mcp-Session-Id")+"|"+r.Header.Get("Authorization"))
		id, has := m["id"]
		switch m["method"] {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "s1")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"protocolVersion": Protocol}})
		case "tools/list":
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(msg{"jsonrpc": "2.0", "id": id, "result": msg{"tools": []msg{{"name": "t"}}}})
			_, _ = w.Write([]byte("event: message\ndata: " + string(b) + "\n\n"))
		default:
			if !has {
				w.WriteHeader(202)
			}
		}
	}))
	defer srv.Close()
	t.Setenv("MCP_TEST_TOKEN", "secret")
	c, err := Open(context.Background(), Server{URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer ${MCP_TEST_TOKEN}"}}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := c.Tools(context.Background())
	if err != nil || len(tools) != 1 || tools[0].Name != "t" {
		t.Fatalf("%+v %v", tools, err)
	}
	last := sessions[len(sessions)-1]
	if last != "s1|Bearer secret" {
		t.Fatalf("session and expanded header must be sent on later requests: %v", sessions)
	}
}

func TestHTTPRedirectIsNotFollowed(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("Authorization") != ""
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := Open(context.Background(), Server{URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer x"}}, 5*time.Second)
	if err == nil || !strings.Contains(err.Error(), "redirects are not followed") || leaked {
		t.Fatalf("err=%v leaked=%v", err, leaked)
	}
}

func TestExpandAndNote(t *testing.T) {
	t.Setenv("A_B", "x")
	if Expand("${A_B}-${NOT_SET_ANYWHERE}-y") != "x--y" {
		t.Fatal(Expand("${A_B}-${NOT_SET_ANYWHERE}-y"))
	}
	n := Note([]string{"files", "docs"}, "larik-rook mcp")
	if !strings.Contains(n, "larik-rook mcp call <server>") || !strings.Contains(n, "- files\n- docs\n") {
		t.Fatal(n)
	}
}

// A server that answers and then keeps its event stream open must not delay the reply until the deadline.
func TestHTTPStreamLeftOpenAfterTheAnswer(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		id, has := m["id"]
		switch m["method"] {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(msg{"jsonrpc": "2.0", "id": id, "result": msg{"protocolVersion": Protocol}})
		case "tools/list":
			w.Header().Set("Content-Type", "text/event-stream")
			b, _ := json.Marshal(msg{"jsonrpc": "2.0", "id": id, "result": msg{"tools": []msg{{"name": "t"}}}})
			_, _ = w.Write([]byte("event: message\ndata: " + string(b) + "\n\n"))
			w.(http.Flusher).Flush()
			<-release // the stream stays open
		default:
			if !has {
				w.WriteHeader(202)
			}
		}
	}))
	defer srv.Close()
	defer close(release)
	c, err := Open(context.Background(), Server{URL: srv.URL}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	tools, err := c.Tools(context.Background())
	if err != nil || len(tools) != 1 || time.Since(start) > 3*time.Second {
		t.Fatalf("tools=%+v err=%v after %v", tools, err, time.Since(start))
	}
}

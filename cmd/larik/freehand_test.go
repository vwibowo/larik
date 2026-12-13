package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"larik/internal/llm/llmtest"
)

func TestFreehandHeadlessCLI(t *testing.T) {
	srv := llmtest.NewServer(t, 200, llmtest.SSE(
		`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"Hello from the test model.","sequence_number":1}`,
		`{"type":"response.completed","sequence_number":2,"response":{"id":"resp_1","object":"response","status":"completed","model":"gpt-5.5","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hello from the test model.","annotations":[]}]}],"usage":{"input_tokens":100,"output_tokens":6}}}`,
	))
	configHome := t.TempDir()
	dir := filepath.Join(configHome, "larik")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf(`{"providers":{"openai":{"api_key":"test","base_url":%q}},"execution":"code"}`, srv.URL)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		addons string
		extra  []string
	}{
		{name: "default"},
		{name: "with add-ons", addons: "raw_output,notebook", extra: []string{"raw_output", "tool_search", "call_tool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"-test.run=^TestFreehandHeadlessHelper$", "--", "--model", "openai/gpt-5.5"}
			if tc.addons != "" {
				args = append(args, "--tools", tc.addons)
			}
			cmd := exec.Command(os.Args[0], append(args, "-p", "hello")...)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(),
				"LARIK_TEST_FREEHAND_CLI=1", "XDG_CONFIG_HOME="+configHome, "XDG_DATA_HOME="+t.TempDir(), "HOME="+t.TempDir(),
				"HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=localhost,127.0.0.1,::1")
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "Hello from the test model.") {
				t.Fatalf("headless run = %v: %s", err, out)
			}
			var req struct {
				Instructions string
				Tools        []struct {
					Name       string
					Parameters json.RawMessage
				}
			}
			if err := json.Unmarshal([]byte(srv.LastBody()), &req); err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, tool := range req.Tools {
				names = append(names, tool.Name)
				if tool.Name == "bash" && strings.Contains(string(tool.Parameters), `"sandbox"`) {
					t.Errorf("Bash advertises a removed argument: %s", tool.Parameters)
				}
			}
			want := append([]string{"bash", "read", "grep", "glob", "ask_user", "exit_plan_mode"}, tc.extra...)
			if !slices.Equal(names, want) {
				t.Fatalf("tools = %v, want %v", names, want)
			}
			if !strings.Contains(req.Instructions, "Use bash") ||
				strings.Contains(req.Instructions, "How to work:") {
				t.Errorf("system prompt = %q", req.Instructions)
			}
		})
	}
}

func TestFreehandHeadlessHelper(t *testing.T) {
	if os.Getenv("LARIK_TEST_FREEHAND_CLI") != "1" {
		return
	}
	i := slices.Index(os.Args, "--")
	os.Args = append(os.Args[:1:1], os.Args[i+1:]...)
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ContinueOnError)
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

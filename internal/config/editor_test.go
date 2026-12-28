package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestSchemaCoversEveryLeaf(t *testing.T) {
	fields := map[string]Field{}
	for _, f := range Fields {
		if _, ok := fields[f.Path]; ok {
			t.Fatalf("duplicate metadata: %s", f.Path)
		}
		fields[f.Path] = f
		if f.Label == "" || f.Help == "" || f.Kind == "" || f.Effect == "" {
			t.Errorf("incomplete metadata: %s", f.Path)
		}
		switch f.Kind {
		case "choice", "bool", "auto-bool", "sandbox":
		default:
			if f.Example == "" {
				t.Errorf("missing example: %s", f.Path)
			}
		}
	}
	var walk func(reflect.Type, string)
	walk = func(typ reflect.Type, prefix string) {
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if tag == "" {
				continue
			}
			path := prefix + tag
			if f.Type.Kind() == reflect.Struct {
				walk(f.Type, path+".")
				continue
			}
			if path == "mcp_servers" || path == "custom_providers" {
				continue
			}
			if _, ok := fields[path]; !ok {
				t.Errorf("uncovered configuration field: %s", path)
			}
			delete(fields, path)
		}
	}
	walk(reflect.TypeOf(Config{}), "")
	if len(fields) != 0 {
		t.Errorf("stale metadata: %v", fields)
	}
	typ := reflect.TypeOf(Config{}.MCPServers).Elem()
	mcp := map[string]bool{}
	for _, f := range MCPFields {
		mcp[f.Path] = true
		if f.Example == "" {
			t.Errorf("missing MCP example: %s", f.Path)
		}
	}
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if !mcp[name] {
			t.Errorf("uncovered MCP field: %s", name)
		}
		delete(mcp, name)
	}
	if len(mcp) > 0 {
		t.Errorf("stale MCP metadata: %v", mcp)
	}
}
func TestExplicitDocumentRoundTrip(t *testing.T) {
	home := t.TempDir()
	body := `{"stream":false,"vision":null,"max_turns":0,"request_max_retries":0,"max_cost_usd":null,"claude":{"args":[],"env":{"EMPTY":""}},"request_extra":{"large":9007199254740993}}`
	if e := os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o644); e != nil {
		t.Fatal(e)
	}
	s, e := Read(home)
	if e != nil {
		t.Fatal(e)
	}
	draft := s.Document.Clone()
	draft.Set("bash_timeout_s", 75)
	saved, e := Save(home, s, draft)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := saved.Document["provider"]; ok {
		t.Fatal("defaults were serialized as explicit overrides")
	}
	cfg, e := Load(home)
	if e != nil || cfg.Stream || cfg.MaxTurns != 0 || cfg.RequestMaxRetries != 0 || cfg.Vision != nil || cfg.Claude.Args == nil || cfg.Claude.Env["EMPTY"] != "" {
		t.Fatalf("%+v %v", cfg, e)
	}
	b, _ := os.ReadFile(filepath.Join(home, "config.json"))
	if !strings.Contains(string(b), "9007199254740993") {
		t.Fatalf("lost JSON number precision: %s", b)
	}
	info, _ := os.Stat(filepath.Join(home, "config.json"))
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %o", info.Mode().Perm())
	}
}
func TestSaveConflictKeepsOriginalAndDraft(t *testing.T) {
	home := t.TempDir()
	s, _ := Read(home)
	draft := s.Document.Clone()
	draft.Set("max_turns", 5)
	if e := os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"stream":false}`), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, e := Save(home, s, draft); !errors.Is(e, ErrConflict) {
		t.Fatalf("got %v", e)
	}
	b, _ := os.ReadFile(filepath.Join(home, "config.json"))
	if string(b) != `{"stream":false}` || !Equal(draft["max_turns"], 5) {
		t.Fatal("conflict overwrote original or draft")
	}
	files, _ := filepath.Glob(filepath.Join(home, ".config-*.tmp"))
	if len(files) > 0 {
		t.Fatal("leaked temp files")
	}
}
func TestConcurrentSavesHaveOneWinner(t *testing.T) {
	home := t.TempDir()
	s, _ := Read(home)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, turns := range []int{5, 10} {
		wg.Go(func() { d := s.Document.Clone(); d.Set("max_turns", turns); _, e := Save(home, s, d); results <- e })
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for e := range results {
		if e == nil {
			success++
		} else if errors.Is(e, ErrConflict) {
			conflicts++
		} else {
			t.Fatal(e)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success %d conflicts %d", success, conflicts)
	}
}
func TestInvalidSaveDoesNotWrite(t *testing.T) {
	home := t.TempDir()
	s, _ := Read(home)
	d := Document{"stream": "false"}
	if _, e := Save(home, s, d); e == nil {
		t.Fatal("invalid type accepted")
	}
	if _, e := os.Stat(filepath.Join(home, "config.json")); !os.IsNotExist(e) {
		t.Fatal("invalid save created config")
	}
}
func TestConfigSymlinkIsNotReplaced(t *testing.T) {
	home := t.TempDir()
	target := filepath.Join(home, "real.json")
	_ = os.WriteFile(target, []byte(`{}`), 0o600)
	_ = os.Symlink(target, filepath.Join(home, "config.json"))
	s, e := Read(home)
	if e != nil {
		t.Fatal(e)
	}
	d := s.Document.Clone()
	d.Set("stream", false)
	if _, e := Save(home, s, d); e == nil {
		t.Fatal("symlink replaced")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "{}" {
		t.Fatal("target overwritten")
	}
}
func TestStrictDocumentLoading(t *testing.T) {
	for _, body := range []string{`{} {}`, `{} garbage`, `null`, `[]`, `{"sandbx":{}}`, `{"sandbox":{"mdoe":"project"}}`, `{"stream":"yes"}`} {
		t.Run(body, func(t *testing.T) {
			h := t.TempDir()
			_ = os.WriteFile(filepath.Join(h, "config.json"), []byte(body), 0o600)
			if _, e := Load(h); e == nil {
				t.Fatal("accepted invalid config")
			}
			s, e := Read(h)
			if e == nil || !s.Exists || string(s.Bytes) != body {
				t.Fatal("repair baseline did not retain original bytes")
			}
		})
	}
}
func TestValidationAndParse(t *testing.T) {
	fURL, _ := Find("api_base")
	for _, endpoint := range []string{"http://example.com/v1", "http://10.0.0.5:8080/v1"} {
		if _, err := ParseInput(fURL, endpoint); err != nil {
			t.Errorf("rejected HTTP endpoint %s: %v", endpoint, err)
		}
	}

	for _, tc := range []struct{ path, text string }{{"bash_timeout_s", "-1"}, {"request_max_retries", "1.5"}, {"max_cost_usd", "NaN"}, {"max_cost_usd", "Inf"}, {"api_key_env", "MY KEY"}, {"api_base", "https://user:secret@example.com"}, {"request_extra", "[]"}, {"request_extra", `{} {}`}} {
		f, _ := Find(tc.path)
		if _, e := ParseInput(f, tc.text); e == nil {
			t.Errorf("accepted %s", tc.path)
		} else if strings.Contains(e.Error(), "secret") {
			t.Errorf("value leaked in validation error: %v", e)
		}
	}
	for _, d := range []Document{{"bash_timeout_s": 86401}, {"mcp_servers": map[string]any{"docs": map[string]any{"command": "npx", "url": "https://example.com/mcp"}}}, {"acp": map[string]any{"env": map[string]any{"BAD KEY": "secret"}}}, {"bash_env": map[string]any{"allow": []any{"["}}}} {
		if e := Validate(d, t.TempDir()); e == nil {
			t.Errorf("accepted invalid document")
		}
	}
	f, _ := Find("request_extra")
	v, e := ParseInput(f, `{"large":9007199254740993}`)
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(v)
	if !strings.Contains(string(b), "9007199254740993") {
		t.Fatal("lost precision")
	}
	if v, e := ParseInput(Field{Kind: "literal"}, "  "); e != nil || v != "  " {
		t.Fatal("literal whitespace not preserved")
	}
	if e := Validate(Document{"compaction": map[string]any{"reserve_tokens": 0, "keep_recent_tokens": 0}}, t.TempDir()); e != nil {
		t.Fatalf("effective defaults rejected: %v", e)
	}
}
func TestNextTaskApplicationPinsRestartFields(t *testing.T) {
	current := Default()
	current.Provider = "anthropic"
	current.Model = "runtime-model"
	current.Workdir = "/runtime"
	current.Sandbox.Mode = "project"
	d := Document{"provider": "openai", "workdir": "/saved", "stream": false, "max_turns": 25, "sandbox": map[string]any{"mode": "off"}, "compaction": map[string]any{"enabled": true}}
	next, e := NextTaskConfig(current, d)
	if e != nil {
		t.Fatal(e)
	}
	if next.Provider != "anthropic" || next.Model != "runtime-model" || next.Workdir != "/runtime" || next.Sandbox.Mode != "project" || !next.Stream {
		t.Fatal("restart-only fields escaped into runtime")
	}
	if next.MaxTurns != 25 || !next.Compaction.Enabled {
		t.Fatal("next-task fields not applied")
	}
	if !NeedsRestart(Document{}, d) || NeedsRestart(Document{}, Document{"max_turns": 5}) {
		t.Fatal("restart timing misclassified")
	}
}
func TestDocumentCloningResetAndConnectionProvenance(t *testing.T) {
	d := Document{"api_type": "responses", "api_key_env": "OPENAI_API_KEY", "sandbox": map[string]any{"write": []any{"/one"}}}
	c := d.Clone()
	c.Set("sandbox.write", []any{"/two"})
	if Equal(d, c) {
		t.Fatal("clone shares nested state")
	}
	c.Remove("sandbox.write")
	if _, ok := c["sandbox"]; ok {
		t.Fatal("empty parent left after reset")
	}
	cfg, e := d.Config()
	if e != nil || !cfg.HasOverride("api_type") {
		t.Fatal("explicit default-valued override lost")
	}
	other := cfg.WithoutOverrides("api_type")
	if other.HasOverride("api_type") || !cfg.HasOverride("api_type") {
		t.Fatal("override copy shared state")
	}
	if len(Changed(Document{"sandbox": nil}, Document{})) == 0 {
		t.Fatal("null group reset invisible")
	}
}

func TestRequestExtraPrecisionSurvivesRuntimeApplication(t *testing.T) {
	d := Document{"request_extra": map[string]any{"large": json.Number("9007199254740993")}}
	c, e := d.Config()
	if e != nil {
		t.Fatal(e)
	}
	next, e := NextTaskConfig(c, Document{"max_turns": 5})
	if e != nil {
		t.Fatal(e)
	}
	b, _ := json.Marshal(next.RequestExtra)
	if !strings.Contains(string(b), "9007199254740993") {
		t.Fatal("runtime application rounded an unrelated request field")
	}
}

func TestInvalidBudgetsRejectedAtStartupAndSave(t *testing.T) {
	for _, body := range []string{`{"request_timeout_s":-1}`, `{"task_timeout_s":604801}`, `{"snapshot_timeout_s":-1}`, `{"connection_max_retries":1001}`} {
		home := t.TempDir()
		_ = os.WriteFile(filepath.Join(home, "config.json"), []byte(body), 0o600)
		if _, e := Load(home); e == nil {
			t.Fatalf("startup accepted invalid budgets: %s", body)
		}
		var d Document
		_ = DecodeDocument([]byte(body), &d)
		if e := Validate(d, home); e == nil {
			t.Fatal("save accepted invalid budgets")
		}
	}
}

func TestAppliedBudgetProvenanceDoesNotPinConnections(t *testing.T) {
	current := Default()
	saved := Document{"task_timeout_s": 30, "debug_timings": true, "compaction": map[string]any{"enabled": true}}
	next, e := NextTaskConfig(current, saved)
	if e != nil {
		t.Fatal(e)
	}
	if !next.HasOverride("task_timeout_s") || !next.HasOverride("debug_timings") || !next.HasOverride("compaction") {
		t.Fatal("lost source of applied settings")
	}
	if next.HasOverride("api_base") || current.HasOverride("task_timeout_s") {
		t.Fatal("mutated original or pinned a derived connection default")
	}
}

func TestSubagentDefaultsValidationAndLiveApply(t *testing.T) {
	d := Document{"subagents": map[string]any{"enabled": true}}
	c, e := d.Config()
	if e != nil || !c.Subagents.Enabled || c.Subagents.MaxParallel != 2 || c.Subagents.MaxTasks != 4 || c.Subagents.MaxTurns != 6 {
		t.Fatal("partial worker settings lost defaults")
	}
	next, e := NextTaskConfig(Default(), d)
	if e != nil || !next.Subagents.Enabled || !next.HasOverride("subagents") {
		t.Fatal("worker settings not applied for next task")
	}
	for _, field := range []string{"max_parallel", "max_tasks", "max_turns", "timeout_s", "max_output_tokens"} {
		bad := Document{"subagents": map[string]any{field: 0}}
		if e := Validate(bad, t.TempDir()); e == nil {
			t.Fatalf("accepted invalid %s", field)
		}
	}
	if e := Validate(Document{"subagents": map[string]any{"max_parallel": 5}}, t.TempDir()); e == nil {
		t.Fatal("accepted unbounded parallelism")
	}
	risks := Risks(Document{}, d)
	if len(risks) == 0 || !strings.Contains(risks[0], "cost") {
		t.Fatal("worker opt-in lacks usage warning")
	}
}

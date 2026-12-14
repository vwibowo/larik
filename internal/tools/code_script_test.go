package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"larik/internal/session"
)

// scriptCaller answers like fakeCaller, plus "exit", which fails with
// Data, and runs batches concurrently, recording how many ran at once.
type scriptCaller struct {
	mu         sync.Mutex
	calls      []string
	batches    int
	active     int
	peak       int
	state      map[string]json.RawMessage
	commits    int
	commitFail error
}

func (c *scriptCaller) CodeState() map[string]json.RawMessage {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]json.RawMessage, len(c.state))
	for key, value := range c.state {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

func (c *scriptCaller) CommitCodeState(change CodeStateChange) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.commitFail != nil {
		return c.commitFail
	}
	if c.state == nil {
		c.state = map[string]json.RawMessage{}
	}
	for key, value := range change.Set {
		c.state[key] = append(json.RawMessage(nil), value...)
	}
	for _, key := range change.Delete {
		delete(c.state, key)
	}
	c.commits++
	return nil
}

func (c *scriptCaller) CallTool(ctx context.Context, name string, input json.RawMessage) Result {
	c.mu.Lock()
	c.calls = append(c.calls, name)
	c.active++
	c.peak = max(c.peak, c.active)
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.active--; c.mu.Unlock() }()
	time.Sleep(30 * time.Millisecond)
	switch name {
	case "fail":
		return Result{Content: "it broke", IsError: true}
	case "exit":
		return Result{Content: "out\n[exit code 3]", IsError: true, Data: map[string]any{"output": "out\n", "exit_code": 3}}
	}
	return Result{Content: "got " + string(input)}
}

func (c *scriptCaller) CallTools(ctx context.Context, calls []Call) []Result {
	c.mu.Lock()
	c.batches++
	c.mu.Unlock()
	out := make([]Result, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = c.CallTool(ctx, call.Name, call.Input)
		}()
	}
	wg.Wait()
	return out
}

func scriptRegistry() *Registry {
	return NewRegistry(
		codeStub{"echo", `{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}`},
		codeStub{"fail", `{"type":"object","properties":{}}`},
		codeStub{"exit", `{"type":"object","properties":{}}`},
		codeStub{"mcp__my-srv__ping", `{"type":"object","properties":{"host":{"type":"string"}},"required":["host"]}`},
		// Its identifier would be a_b, which another tool has.
		codeStub{"a-b", `{"type":"object","properties":{}}`},
		codeStub{"a_b", `{"type":"object","properties":{}}`},
	)
}

func runScript(t *testing.T, ctx context.Context, env *Env, c Caller, code string) Result {
	t.Helper()
	tool, ok := scriptRegistry().ForExecution(ExecCode).Get(CodeToolName)
	if !ok {
		t.Fatal("no run_code")
	}
	in, _ := json.Marshal(map[string]any{"code": code})
	return tool.Run(WithCaller(ctx, c), env, in)
}

func TestScriptToolNamesAreIdentifiers(t *testing.T) {
	desc := specOf(t, scriptRegistry().ForExecution(ExecCode), CodeToolName).Description
	if !strings.Contains(desc, "- mcp__my_srv__ping({host}):") || !strings.Contains(desc, "- a-b({}):") {
		t.Fatalf("the index should name tools as scripts call them:\n%s", desc)
	}
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
console.log(tools.mcp__my_srv__ping({host: "a"}))
console.log(tools.call("mcp__my-srv__ping", {host: "b"}))
console.log(tools.call("mcp__my_srv__ping", {host: "c"}))
console.log(tools.describe("mcp__my-srv__ping").name)
console.log(typeof tools.list, tools.list().join(","))
tools["a-b"]({})`)
	if res.IsError {
		t.Fatalf("unexpected error:\n%s", res.Content)
	}
	for _, want := range []string{`got {"host":"a"}`, `got {"host":"b"}`, `got {"host":"c"}`, "\nmcp__my_srv__ping\n", "function a-b,a_b,echo,exit,fail,mcp__my_srv__ping"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if strings.Join(c.calls, ",") != "mcp__my-srv__ping,mcp__my-srv__ping,mcp__my-srv__ping,a-b" {
		t.Errorf("the parent should get the tools' own names: %v", c.calls)
	}
}

func TestScriptSearch(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
const hits = tools.search("ping host");
console.log(hits.length, hits[0].name, hits[0].signature, hits[0].description);
console.log(tools.search("tool", 2).length, tools.search("zzz").length, tools.search("tool", 0).length);
tools[hits[0].name]({host: "h"})`)
	if res.IsError {
		t.Fatalf("unexpected error:\n%s", res.Content)
	}
	for _, want := range []string{"1 mcp__my_srv__ping mcp__my_srv__ping({host}) mcp__my-srv__ping tool", "2 0 1", `=> got {"host":"h"}`} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if len(c.calls) != 1 {
		t.Errorf("search should not call tools: %v", c.calls)
	}
}

func TestScriptStoreLoadPersistsAndDeletes(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
store("item", {n: 2, tags: ["a", null]});
const v = load("item");
v.n + " " + v.tags.length + " " + (load("missing") === undefined)`)
	if res.IsError || !strings.Contains(res.Content, "=> 2 2 true") || c.commits != 1 {
		t.Fatalf("first script: commits=%d\n%s", c.commits, res.Content)
	}
	res = runScript(t, context.Background(), nil, c, `const v = load("item"); store("item", undefined); v.tags[0]`)
	if res.IsError || !strings.Contains(res.Content, "=> a") || c.commits != 2 {
		t.Fatalf("second script: commits=%d\n%s", c.commits, res.Content)
	}
	res = runScript(t, context.Background(), nil, c, `load("item") === undefined`)
	if res.IsError || !strings.Contains(res.Content, "=> true") || c.commits != 2 {
		t.Fatalf("delete did not persist: commits=%d\n%s", c.commits, res.Content)
	}
}

func TestScriptStoreRollsBackOnFailure(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `store("x", 1); throw new Error("nope")`)
	if !res.IsError || c.commits != 0 || len(c.state) != 0 {
		t.Fatalf("failed script committed: %+v\n%s", c.state, res.Content)
	}
	res = runScript(t, context.Background(), nil, c, `load("x") === undefined`)
	if res.IsError || !strings.Contains(res.Content, "=> true") {
		t.Fatalf("rollback not visible: %s", res.Content)
	}
	c.commitFail = errors.New("disk full")
	res = runScript(t, context.Background(), nil, c, `store("x", 2)`)
	if !res.IsError || !strings.Contains(res.Content, "saving script state: disk full") || len(c.state) != 0 {
		t.Fatalf("commit failure: %+v\n%s", c.state, res.Content)
	}
}

func TestScriptStoreLimits(t *testing.T) {
	for name, tc := range map[string]struct{ code, want string }{
		"empty key":   {`store("", 1)`, "non-empty string"},
		"long key":    {`store("k".repeat(257), 1)`, "over the 256-byte limit"},
		"non-json":    {`store("x", () => 1)`, "value isn't JSON"},
		"large value": {`store("x", "v".repeat(262144))`, "over the 262144-byte limit"},
		"large total": {`for (let i=0;i<5;i++) store("k"+i, "v".repeat(220000))`, "over the 1048576-byte limit"},
	} {
		t.Run(name, func(t *testing.T) {
			c := &scriptCaller{}
			res := runScript(t, context.Background(), nil, c, tc.code)
			if !res.IsError || !strings.Contains(res.Content, tc.want) || c.commits != 0 || len(c.state) != 0 {
				t.Fatalf("commits=%d state=%v\n%s", c.commits, c.state, res.Content)
			}
		})
	}
}

func TestCodeStateParentValidation(t *testing.T) {
	if err := validateCodeState(nil, CodeStateChange{Set: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]CodeStateChange{
		"bad json":   {Set: map[string]json.RawMessage{"x": json.RawMessage(`{`)}},
		"long key":   {Set: map[string]json.RawMessage{strings.Repeat("k", codeStateKeyMax+1): json.RawMessage(`1`)}},
		"bad delete": {Delete: []string{""}},
	} {
		if err := validateCodeState(nil, change); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestScriptGetsDataInsteadOfAnError(t *testing.T) {
	res := runScript(t, context.Background(), nil, &scriptCaller{}, `const r = tools.exit({}); console.log(r.exit_code, JSON.stringify(r.output))`)
	if res.IsError || !strings.Contains(res.Content, `3 "out\n"`) {
		t.Fatalf("a result with Data should not throw:\n%s", res.Content)
	}
}

func TestScriptParallel(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
const rs = tools.parallel([
  {name: "echo", args: {text: "a"}},
  {name: "fail", args: {}},
  {name: "nope"},
  {tool: "exit"},
  {name: "echo", args: {text: "b"}},
  {},
]);
rs.map(r => r.ok ? (typeof r.value === "string" ? r.value : "exit " + r.value.exit_code) : "error: " + r.error).join("\n")`)
	if res.IsError {
		t.Fatalf("unexpected error:\n%s", res.Content)
	}
	for _, want := range []string{`got {"text":"a"}`, "error: fail: it broke", `error: no tool named "nope"`, "exit 3", `got {"text":"b"}`, "error: entry 5: want {name, args}", "[run_code: 4 tool calls]"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
	if c.batches != 1 || c.peak != 4 {
		t.Errorf("batches = %d, peak concurrency = %d; want 1 batch of 4 at once", c.batches, c.peak)
	}
	// A caller without batches runs them one at a time.
	f := &fakeCaller{}
	res = runScript(t, context.Background(), nil, f, `tools.parallel([{name: "echo", args: {text: "x"}}, {name: "echo", args: {text: "y"}}]).map(r => r.value).join("|")`)
	if res.IsError || !strings.Contains(res.Content, `got {"text":"x"}|got {"text":"y"}`) || len(f.calls) != 2 {
		t.Fatalf("sequential fallback:\n%s", res.Content)
	}
	if res := runScript(t, context.Background(), nil, f, `tools.parallel("echo")`); !res.IsError || !strings.Contains(res.Content, "array of {name, args}") {
		t.Fatalf("a non-array should throw:\n%s", res.Content)
	}
}

func TestScriptParallelCountsTowardTheLimit(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
for (let i = 0; i < 199; i++) tools.call("echo", {text: "x"});
tools.parallel([{name: "echo", args: {text: "y"}}, {name: "echo", args: {text: "z"}}]).map(r => r.ok + " " + (r.error || "")).join("\n")`)
	if !strings.Contains(res.Content, "true \nfalse the script reached its limit") || len(c.calls) != codeMaxCalls {
		t.Fatalf("calls = %d:\n%s", len(c.calls), res.Content)
	}
}

func TestLongScriptOutputIsSaved(t *testing.T) {
	dir := t.TempDir()
	env := NewEnv(dir)
	env.RawOutputDir = filepath.Join(dir, "raw")
	ctx := WithCallID(context.Background(), "c7")
	res := runScript(t, ctx, env, &scriptCaller{}, `for (let i = 0; i < 300000; i++) console.log("line " + i); "the end"`)
	if res.IsError || len(res.Content) > MaxOutputBytes+300 {
		t.Fatalf("result: %d bytes, error %v", len(res.Content), res.IsError)
	}
	for _, want := range []string{"line 0\n", "bytes truncated", "=> the end", "raw_output tool_call_id=c7]"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in the result's ends:\n%s\n...\n%s", want, res.Content[:200], res.Content[len(res.Content)-300:])
		}
	}
	data, err := os.ReadFile(filepath.Join(env.RawOutputDir, session.RawName("c7")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "line 0\nline 1\n") || !strings.Contains(string(data), "\nline 150000\n") || !strings.HasSuffix(string(data), "line 299999\n=> the end") {
		t.Fatalf("the saved output should be complete: %d bytes", len(data))
	}
	got := (RawOutput{}).Run(context.Background(), env, json.RawMessage(`{"tool_call_id":"c7","offset":0,"limit":100}`))
	if got.IsError || !strings.Contains(got.Content, "line 0") {
		t.Fatalf("raw_output: %+v", got)
	}

	// Short output isn't saved.
	ctx = WithCallID(context.Background(), "c8")
	if res := runScript(t, ctx, env, &scriptCaller{}, `console.log("short")`); strings.Contains(res.Content, "raw_output") {
		t.Fatalf("short output: %s", res.Content)
	}
	if _, err := os.Stat(filepath.Join(env.RawOutputDir, session.RawName("c8"))); !os.IsNotExist(err) {
		t.Fatal("short output should leave no file")
	}
}

func TestScriptOutputLimitKeepsTheEnd(t *testing.T) {
	// Past the output limit, the stop marker and the error still show.
	res := runScript(t, context.Background(), nil, &scriptCaller{}, `
const line = "y".repeat(1023);
for (let i = 0; i < 17 * 1024; i++) console.log(line);
throw new Error("after the flood")`)
	if !res.IsError || !strings.Contains(res.Content, "[output stopped at 16 MB]") || !strings.Contains(res.Content, "after the flood") {
		t.Fatalf("the end of the result: %s", res.Content[max(0, len(res.Content)-400):])
	}
}

func TestBashInScriptReturnsData(t *testing.T) {
	env := NewEnv(t.TempDir())
	ctx := context.WithValue(context.Background(), scriptKey{}, true)
	res := (Bash{}).Run(ctx, env, json.RawMessage(`{"command":"echo hi; exit 3"}`))
	d, ok := res.Data.(map[string]any)
	if !res.IsError || !strings.Contains(res.Content, "[exit code 3]") || !ok || d["exit_code"] != 3 || d["output"] != "hi\n" || d["truncated"] != false {
		t.Fatalf("result: %+v", res)
	}
	// A script gets up to scriptBashOutput, the model MaxOutputBytes.
	res = (Bash{}).Run(ctx, env, json.RawMessage(`{"command":"seq 1 100000"}`))
	d, _ = res.Data.(map[string]any)
	out, _ := d["output"].(string)
	if res.IsError || len(res.Content) > MaxOutputBytes+200 || !strings.HasPrefix(out, "1\n2\n") || !strings.HasSuffix(out, "\n100000\n") || strings.Contains(out, "truncated") || d["truncated"] != false {
		t.Fatalf("content %d bytes, script output %d bytes, truncated %v", len(res.Content), len(out), d["truncated"])
	}
	res = (Bash{}).Run(ctx, env, json.RawMessage(`{"command":"seq 1 400000"}`))
	d, _ = res.Data.(map[string]any)
	out, _ = d["output"].(string)
	if len(out) > scriptBashOutput+200 || !strings.HasSuffix(out, "\n400000\n") || d["truncated"] != true {
		t.Fatalf("script output %d bytes, truncated %v", len(out), d["truncated"])
	}
	// Outside a script there is no Data.
	if res := (Bash{}).Run(context.Background(), env, json.RawMessage(`{"command":"echo hi"}`)); res.Data != nil {
		t.Fatalf("data outside a script: %+v", res.Data)
	}
	// Nor for a subagent a script started.
	if res := (Bash{}).Run(OutsideScript(ctx), env, json.RawMessage(`{"command":"echo hi"}`)); res.Data != nil {
		t.Fatalf("data outside a script: %+v", res.Data)
	}
}

func TestJSName(t *testing.T) {
	for in, want := range map[string]string{"read": "read", "mcp__a-b__c.d": "mcp__a_b__c_d", "9x": "_x", "a9$": "a9$"} {
		if got := jsName(in); got != want {
			t.Errorf("jsName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadInScriptReturnsData(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\ntwo\nthree\nfour\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "empty.txt"), nil, 0o644)
	env := NewEnv(dir)
	ctx := context.WithValue(context.Background(), scriptKey{}, true)

	res := (Read{}).Run(ctx, env, json.RawMessage(`{"path":"a.txt","offset":2,"limit":2}`))
	d, _ := res.Data.(map[string]any)
	if res.IsError || d["content"] != "two\nthree\n" || d["start_line"] != 2 || d["end_line"] != 3 || d["more"] != true || d["next_offset"] != 4 || d["path"] != "a.txt" {
		t.Fatalf("data: %+v", d)
	}
	if !strings.Contains(res.Content, "     2\ttwo") {
		t.Fatalf("the text keeps its line numbers for the transcript: %q", res.Content)
	}
	d, _ = (Read{}).Run(ctx, env, json.RawMessage(`{"path":"a.txt"}`)).Data.(map[string]any)
	if d["content"] != "one\ntwo\nthree\nfour\n" || d["end_line"] != 4 || d["more"] != false || d["next_offset"] != nil {
		t.Fatalf("whole file: %+v", d)
	}
	d, _ = (Read{}).Run(ctx, env, json.RawMessage(`{"path":"empty.txt"}`)).Data.(map[string]any)
	if d["content"] != "" || d["more"] != false {
		t.Fatalf("empty file: %+v", d)
	}
	if res := (Read{}).Run(context.Background(), env, json.RawMessage(`{"path":"a.txt"}`)); res.Data != nil {
		t.Fatalf("data outside a script: %+v", res.Data)
	}
}

func TestReadInScriptHasMoreRoom(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("x", 100) + "\n"
	os.WriteFile(filepath.Join(dir, "big.txt"), []byte(strings.Repeat(line, 1500)), 0o644) // ~150 KB
	env := NewEnv(dir)
	ctx := context.WithValue(context.Background(), scriptKey{}, true)
	d, _ := (Read{}).Run(ctx, env, json.RawMessage(`{"path":"big.txt"}`)).Data.(map[string]any)
	if d["end_line"] != 1500 || d["more"] != false {
		t.Fatalf("a script should get past the model's %d-byte budget: end_line %v, more %v", readOutputBytes, d["end_line"], d["more"])
	}
	if res := (Read{}).Run(context.Background(), NewEnv(dir), json.RawMessage(`{"path":"big.txt"}`)); !strings.Contains(res.Content, "output limit reached") {
		t.Fatal("the model's read keeps its budget")
	}
}

func TestSearchInScriptReturnsData(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n// TODO: one\n"), 0o644)
	os.MkdirAll(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "sub", "b.go"), []byte("package b\n\n// TODO: two: with colons\n"), 0o644)
	env := NewEnv(dir)
	ctx := context.WithValue(context.Background(), scriptKey{}, true)

	d, _ := (Grep{}).Run(ctx, env, json.RawMessage(`{"pattern":"TODO"}`)).Data.(map[string]any)
	matches, _ := d["matches"].([]map[string]any)
	got := map[string]bool{}
	for _, m := range matches {
		got[fmt.Sprintf("%v:%v:%v", m["path"], m["line"], m["text"])] = true
	}
	if len(matches) != 2 || !got["a.go:2:// TODO: one"] || !got[filepath.Join("sub", "b.go")+":3:// TODO: two: with colons"] || d["truncated"] != false {
		t.Fatalf("grep data: %+v", d)
	}
	d, _ = (Grep{}).Run(ctx, env, json.RawMessage(`{"pattern":"nowhere"}`)).Data.(map[string]any)
	if m, _ := d["matches"].([]map[string]any); len(m) != 0 || d["truncated"] != false {
		t.Fatalf("no matches: %+v", d)
	}

	d, _ = (Glob{}).Run(ctx, env, json.RawMessage(`{"pattern":"**/*.go"}`)).Data.(map[string]any)
	if paths, _ := d["paths"].([]string); len(paths) != 2 || d["truncated"] != false {
		t.Fatalf("glob data: %+v", d)
	}
	d, _ = (Glob{}).Run(ctx, env, json.RawMessage(`{"pattern":"*.rs"}`)).Data.(map[string]any)
	if paths, _ := d["paths"].([]string); paths == nil || len(paths) != 0 {
		t.Fatalf("no files should still give an empty list: %+v", d)
	}
	for _, res := range []Result{(Grep{}).Run(context.Background(), env, json.RawMessage(`{"pattern":"TODO"}`)), (Glob{}).Run(context.Background(), env, json.RawMessage(`{"pattern":"*.go"}`))} {
		if res.Data != nil {
			t.Fatalf("data outside a script: %+v", res.Data)
		}
	}
}

func TestCodeDescriptionDescribesCoreTools(t *testing.T) {
	desc := specOf(t, Default().ForExecution(ExecCode), CodeToolName).Description
	for _, want := range []string{
		"- multi_edit({edits: [{new_string, old_string, replace_all?}], path})",
		"- read({path, limit?, offset?}) → {path, content, start_line, end_line, more, next_offset?}",
		"old_string must match the file exactly",
		"timeout_s: Timeout in seconds",
		"Read exact output from a previous bash or run_code call",
		"content is the lines as they are, without line numbers",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("code description lacks %q:\n%s", want, desc)
		}
	}
	if strings.Contains(desc, WriteFilesToolName) {
		t.Errorf("scripts can't call write_files, so write's entry shouldn't point to it:\n%s", desc)
	}
	// Hybrid has the schemas already, but still learns what scripts get.
	hybrid := specOf(t, Default().ForExecution(ExecHybrid), CodeToolName).Description
	if !strings.Contains(hybrid, "tools.grep → {matches") || strings.Contains(hybrid, "- read(") {
		t.Errorf("hybrid description:\n%s", hybrid)
	}
}

func TestDescribeSaysWhatAToolReturns(t *testing.T) {
	tool, _ := NewRegistry(Read{}, Edit{}).ForExecution(ExecCode).Get(CodeToolName)
	in, _ := json.Marshal(map[string]any{"code": `[tools.describe("read").returns, tools.describe("edit").returns]`})
	res := tool.Run(WithCaller(context.Background(), &fakeCaller{}), nil, in)
	if res.IsError || !strings.Contains(res.Content, "{path, content") || !strings.Contains(res.Content, "null") {
		t.Fatalf("describe: %s", res.Content)
	}
}

// Models write a tool's name the way their provider listed it, or with the
// tools object in front; those resolve, and an unknown name lists the real
// ones so the script can be fixed without calling tools.list().
func TestScriptToolNamePrefixes(t *testing.T) {
	c := &scriptCaller{}
	res := runScript(t, context.Background(), nil, c, `
const rs = tools.parallel([
  {name: "tools.echo", args: {text: "a"}},
  {name: "mcp__functions__echo", args: {text: "b"}},
  {name: "functions.echo", args: {text: "c"}},
  {name: "tools.nope"},
]);
rs.map(r => r.ok ? r.value : "error: " + r.error).join("\n") + "\n" + tools.describe("tools.exit").name`)
	if res.IsError {
		t.Fatalf("unexpected error:\n%s", res.Content)
	}
	for _, want := range []string{`got {"text":"a"}`, `got {"text":"b"}`, `got {"text":"c"}`, `error: no tool named "tools.nope"; the tools are `, "echo, exit", "\nexit"} {
		if !strings.Contains(res.Content, want) {
			t.Errorf("missing %q in:\n%s", want, res.Content)
		}
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"larik-rook/internal/agent"
	"larik-rook/internal/auth"
	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/sandbox"
	"larik-rook/internal/session"
	"larik-rook/internal/setup"
	"larik-rook/internal/subagents"
)

type liveRow struct {
	Task               string           `json:"task"`
	Arm                string           `json:"arm"`
	Repetition         int              `json:"repetition"`
	Seconds            float64          `json:"seconds"`
	Correct            bool             `json:"correct"`
	Error              string           `json:"error,omitempty"`
	Reply              string           `json:"reply"`
	ModelRequests      int              `json:"model_requests"`
	BashCalls          int              `json:"bash_calls"`
	FindCalls          int              `json:"find_calls"`
	ToolResultBytes    int              `json:"tool_result_bytes"`
	InputTokens        int              `json:"input_tokens"`
	CachedTokens       int              `json:"cached_tokens"`
	OutputTokens       int              `json:"output_tokens"`
	EstimatedUSD       *float64         `json:"estimated_usd"`
	Commands           []string         `json:"commands"`
	FindExecuted       int              `json:"find_executed"`
	ToolResults        []liveToolResult `json:"tool_results"`
	WorkspaceUnchanged bool             `json:"workspace_unchanged"`
	FirstInPair        bool             `json:"first_in_pair"`
}

type liveToolResult struct {
	CallID   string `json:"call_id"`
	Text     string `json:"text"`
	ToolName string `json:"tool_name"`
}

// Live provider records observable calls/results; actual Agent loop executes tools.
type liveProvider struct {
	provider.Provider
	mu                               sync.Mutex
	requests, findCalls, resultBytes int
	findExecuted                     int
	results                          []liveToolResult
	callNames                        map[string]string
	commands                         []string
}

func (p *liveProvider) Send(ctx context.Context, r provider.Request, f func(string)) (*provider.Response, error) {
	p.mu.Lock()
	p.requests++
	p.mu.Unlock()
	out, err := p.Provider.Send(ctx, r, f)
	if out != nil {
		p.mu.Lock()
		if p.callNames == nil {
			p.callNames = map[string]string{}
		}
		for _, c := range out.Calls {
			p.callNames[c.ID] = c.Name
			if c.Name == "find_files" {
				p.findCalls++
			}
			p.commands = append(p.commands, c.Name+": "+c.Arguments)
		}
		p.mu.Unlock()
	}
	return out, err
}
func (p *liveProvider) ToolResult(id, text string) provider.Item {
	p.mu.Lock()
	p.resultBytes += len(text)
	p.results = append(p.results, liveToolResult{CallID: id, Text: text, ToolName: p.callNames[id]})
	p.mu.Unlock()
	return p.Provider.ToolResult(id, text)
}

func liveFindTool() provider.Tool {
	return provider.Tool{Name: "find_files", Description: "Find filenames containing a case-sensitive substring in a workspace subtree. Optional extension and explicit directory exclusions. Returns relative paths and completeness metadata. Does not search file contents or apply gitignore. Bounded to 200 matches; existing listing protections and limits apply.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "extension": map[string]any{"type": "string"}, "exclude_dirs": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []string{"name"}, "additionalProperties": false}}
}
func attachLiveFinder(a *agent.Agent, w *subagents.Workspace, p *liveProvider) {
	value := reflect.ValueOf(a).Elem()
	tools := value.FieldByName("BenchmarkTools")
	run := value.FieldByName("BenchmarkRun")
	if !tools.IsValid() || !run.IsValid() {
		panic("live benchmark needs overlay build: python3 scripts/bench/discovery/build_live.py")
	}
	tools.Set(reflect.ValueOf([]provider.Tool{liveFindTool()}))
	hook := func(ctx context.Context, c provider.Call) (string, bool) {
		if c.Name != "find_files" {
			return "", false
		}
		p.mu.Lock()
		p.findExecuted++
		p.mu.Unlock()
		var args struct {
			Path      string   `json:"path"`
			Name      string   `json:"name"`
			Extension string   `json:"extension"`
			Exclude   []string `json:"exclude_dirs"`
		}
		if err := json.Unmarshal([]byte(c.Arguments), &args); err != nil {
			return "invalid find_files arguments", true
		}
		o := discoveryDefaults()
		if args.Path != "" {
			o.Scope = args.Path
		}
		o.Name = args.Name
		o.Extension = args.Extension
		o.Exclude = args.Exclude
		out := discover(ctx, w, o)
		data, _ := json.Marshal(out)
		return string(data), true
	}
	run.Set(reflect.ValueOf(hook))
}
func canonicalReply(s string) (string, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		lines := strings.Split(s, "\n")
		if len(lines) >= 3 {
			s = strings.Join(lines[1:len(lines)-1], "\n")
		}
	}
	var obj any
	if err := json.Unmarshal([]byte(s), &obj); err != nil {
		return "", err
	}
	data, err := json.Marshal(obj)
	return string(data), err
}
func runLiveSuite(reps int, output, model, suite string, seed int64) {
	confidence := suite == "confidence"
	if suite != "pilot" && !confidence {
		panic("suite must be pilot or confidence")
	}
	limit := 3
	if confidence {
		limit = 6
	}
	if reps < 1 || reps > limit || (confidence && reps%2 != 0) {
		panic("pilot supports 1-3 reps; confidence supports 2,4,6 balanced reps (max 72 tasks)")
	}

	if output == "" {
		panic("live benchmark requires -out for incremental results")
	}
	// Require overlay even if the first randomized arm is Bash-only.
	if !reflect.ValueOf(&agent.Agent{}).Elem().FieldByName("BenchmarkTools").IsValid() {
		panic("build with build_live.py first")
	}
	cfg, err := config.Load(config.Home())
	must(err)
	cfg.Mode = "build"
	cfg.Provider = "openai"
	cfg.Model = model
	cfg.APIType = "responses"
	cfg.Auth = "chatgpt"
	cfg.APIBase = auth.Resource
	cfg.ReasoningEffort = "medium"
	cfg.Subagents.Enabled = false
	cfg.MaxTurns = 8
	cfg.TaskTimeoutS = 120
	cfg.RequestTimeoutS = 90
	cfg.StreamIdleTimeoutS = 60
	cfg.RequestMaxRetries = 0
	cfg.ConnectionMaxRetries = 0
	cfg.ToolOutputMaxChars = 12000
	cfg.MaxCostUSD = nil
	cfg.RequestExtra = nil
	built, err := setup.Build(&cfg, &auth.Store{Root: config.Home()})
	must(err)
	if !built.Plan {
		panic("live pilot requires ChatGPT sign-in; no API-key billing fallback")
	}
	tmp, err := os.MkdirTemp("", "rook-agent-ab-")
	must(err)
	defer os.RemoveAll(tmp)
	fixture := filepath.Join(tmp, "fixture")
	must(os.MkdirAll(filepath.Join(fixture, ".git"), 0700))
	var expected []string
	for i := 0; i < 800; i++ {
		dir := fmt.Sprintf("pkg%02d", i/100)
		name := fmt.Sprintf("module%04d.go", i)
		if i%50 == 0 {
			name = fmt.Sprintf("session%04d.go", i)
			expected = append(expected, dir+"/"+name)
		}
		must(os.MkdirAll(filepath.Join(fixture, dir), 0700))
		must(os.WriteFile(filepath.Join(fixture, dir, name), []byte("package fixture\n// unrelated fixture component\n"), 0600))
	}
	must(os.MkdirAll(filepath.Join(fixture, "generated"), 0700))
	must(os.WriteFile(filepath.Join(fixture, "generated/session_decoy.go"), []byte("package generated\n"), 0600))
	must(os.WriteFile(filepath.Join(fixture, "pkg06/restore_settings.go"), []byte("package fixture\nconst RetryLimit = 37\n"), 0600))
	must(os.WriteFile(filepath.Join(fixture, "pkg02/restore_settings.txt"), []byte("RetryLimit=999\n"), 0600))
	pathsJSON, _ := json.Marshal(expected)
	type liveTask struct{ name, prompt, want, fixture string }
	tasks := []liveTask{
		{"filename-inventory", "Return a JSON array of every relative .go file path whose basename contains the case-sensitive substring session. Exclude the generated directory. Sort paths. No explanation.", string(pathsJSON), fixture},
		{"discover-and-read", "Find the .go file whose basename contains restore_settings, read it, and return exactly a JSON object with path (relative file path) and value (numeric RetryLimit constant). Ignore similarly named non-Go files. No explanation.", `{"path":"pkg06/restore_settings.go","value":37}`, fixture},
		{"absent-filename", "Find every .go file whose basename contains the case-sensitive substring reconnect_policy. Exclude the generated directory. Return a JSON array of relative paths, or [] if none exist. No explanation.", `[]`, fixture},
	}
	if confidence {
		must(os.WriteFile(filepath.Join(fixture, "pkg04/module0444.go"), []byte("package fixture\n// DISCOVERY_OWNER_MARKER owner=sync-daemon\n"), 0600))
		wide := filepath.Join(tmp, "wide-fixture")
		must(copyLiveFixture(fixture, wide))
		must(os.MkdirAll(filepath.Join(wide, "wide"), 0700))
		var wideExpected []string
		for i := 0; i < 240; i++ {
			name := fmt.Sprintf("chunk%03d.go", i)
			if i%80 == 0 {
				name = fmt.Sprintf("partition%03d.go", i)
				wideExpected = append(wideExpected, "wide/"+name)
			}
			must(os.WriteFile(filepath.Join(wide, "wide", name), []byte("package fixture\n"), 0600))
		}
		wideJSON, _ := json.Marshal(wideExpected)
		tasks = append(tasks,
			liveTask{"known-path-read", "Read pkg06/restore_settings.go and return exactly a JSON object with value (numeric RetryLimit constant). The path is already known; no explanation.", `{"value":37}`, fixture},
			liveTask{"content-search", "Find the .go file containing the literal DISCOVERY_OWNER_MARKER in its contents and read the owner value on that line. Return exactly a JSON object with path (relative path) and owner (string). No explanation.", `{"path":"pkg04/module0444.go","owner":"sync-daemon"}`, fixture},
			liveTask{"listing-limit-recovery", "Search only the wide directory. Return a sorted JSON array of every relative .go file path whose basename contains the case-sensitive substring partition. Ensure the result is complete; no explanation.", string(wideJSON), wide},
		)
	}
	template, err := os.ReadFile("cmd/larik-rook/prompt.md")
	must(err)
	var rows []liveRow
	startAll := time.Now()
	write := func() {
		data, e := json.MarshalIndent(map[string]any{"suite": suite, "schedule_seed": seed, "model": cfg.Model, "provider": cfg.Provider, "auth": "ChatGPT plan quota", "reasoning_effort": cfg.ReasoningEffort, "repetitions": reps, "max_requests_per_task": 8, "task_timeout_s": 120, "started_at": startAll.UTC().Format(time.RFC3339), "prices": built.Prices, "rows": rows}, "", "  ")
		must(e)
		must(os.WriteFile(output+".tmp", append(data, '\n'), 0600))
		must(os.Rename(output+".tmp", output))
	}
	write()
	budget := 12 * time.Minute
	if confidence {
		budget = 25 * time.Minute
	}
	allCtx, stopAll := context.WithTimeout(context.Background(), budget)
	defer stopAll()
	for _, pair := range liveSchedule(len(tasks), reps, confidence, seed) {
		rep, ti := pair.rep, pair.task
		t := tasks[ti]
		for k := 0; k < 2; k++ {
			if allCtx.Err() != nil {
				panic("live wall-time budget exhausted; partial results saved")
			}
			arm := []string{"bash-only", "bash-plus-find"}[(k+pair.firstArm)%2]
			runDir := filepath.Join(tmp, fmt.Sprintf("run-%d-%d-%d", rep, ti, k))
			root := filepath.Join(runDir, "workspace")
			must(copyLiveFixture(t.fixture, root))
			s, err := session.Open(filepath.Join(runDir, "session"))
			must(err)
			cfg.Workdir = root
			p := &liveProvider{Provider: built.Provider}
			prompt := strings.NewReplacer("{transcript_path}", filepath.Join(s.Dir, "transcript.json"), "{workdir}", root, "{os}", "macOS").Replace(string(template))
			a := agent.New(cfg, p, s, prompt)
			a.Prices = built.Prices
			// Same existing configured confinement for both arms; all data is synthetic.
			a.Confine, err = sandbox.New(cfg.Sandbox, cfg.BashEnv, config.Home())
			must(err)
			w, err := subagents.NewWorkspace(root, nil)
			must(err)
			if arm == "bash-plus-find" {
				attachLiveFinder(a, w, p)
			}
			user := "Read-only benchmark. Work only inside the current workspace. Do not modify files or use network commands. Available CLI utilities include rg and awk; do not install tools. Choose your own inspection strategy. " + t.prompt
			ctx, cancel := context.WithTimeout(allCtx, 120*time.Second)
			before, err := liveFingerprint(root)
			must(err)
			start := time.Now()
			reply, runErr := a.Submit(ctx, user)
			elapsed := time.Since(start).Seconds()
			cancel()
			w.Close()
			after, err := liveFingerprint(root)
			must(err)
			actual, parseErr := canonicalReply(reply)
			want, _ := canonicalReply(t.want)
			row := liveRow{Task: t.name, Arm: arm, Repetition: rep + 1, Seconds: elapsed, Correct: runErr == nil && parseErr == nil && actual == want && before == after, Reply: reply, ModelRequests: p.requests, BashCalls: s.Meta.BashCalls, FindCalls: p.findCalls, ToolResultBytes: p.resultBytes, InputTokens: s.Meta.InputTokens, CachedTokens: s.Meta.CachedTokens, OutputTokens: s.Meta.OutputTokens, Commands: p.commands, FindExecuted: p.findExecuted, ToolResults: p.results, WorkspaceUnchanged: before == after, FirstInPair: k == 0}
			if runErr != nil {
				row.Error = runErr.Error()
			}
			if s.Meta.CostKnown {
				cost := s.Meta.CostUSD
				row.EstimatedUSD = &cost
			}
			rows = append(rows, row)
			write()
			fmt.Fprintf(os.Stderr, "%s rep=%d %s correct=%v %.1fs requests=%d bash=%d find=%d\n", t.name, rep+1, arm, row.Correct, row.Seconds, row.ModelRequests, row.BashCalls, row.FindCalls)
			if runErr != nil {
				panic("stopping on first live provider/task error; partial results saved")
			}
		}
	}
}
func copyLiveFixture(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(src, p)
		if e != nil {
			return e
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0700)
		}
		b, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		return os.WriteFile(target, b, 0600)
	})
}

// Pair schedules retain adjacency while randomizing task/repetition order. For
// even confidence repetitions, every task has equal A-first/B-first exposure.
type livePair struct{ task, rep, firstArm int }

func liveSchedule(tasks, reps int, shuffle bool, seed int64) []livePair {
	var pairs []livePair
	for rep := 0; rep < reps; rep++ {
		for task := 0; task < tasks; task++ {
			pairs = append(pairs, livePair{task, rep, (rep + task) % 2})
		}
	}
	if shuffle {
		rng := rand.New(rand.NewSource(seed))
		rng.Shuffle(len(pairs), func(i, j int) { pairs[i], pairs[j] = pairs[j], pairs[i] })
	}
	return pairs
}

// Content/type/path fingerprint checks workspace immutability, not permissions or mtimes.
func liveFingerprint(root string) ([32]byte, error) {
	h := sha256.New()
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		fmt.Fprintf(h, "%d:%s:%s;", len(rel), rel, d.Type())
		if d.Type()&os.ModeSymlink != 0 {
			target, e := os.Readlink(p)
			if e != nil {
				return e
			}
			fmt.Fprintf(h, "link:%q;", target)
			return nil
		}
		if d.Type().IsRegular() {
			b, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			fmt.Fprintf(h, "%d:", len(b))
			h.Write(b)
		}
		return nil
	})
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum, err
}

// Command discovery benchmarks existing read-only tools against installed CLI tools.
// It uses temporary synthetic workspaces, no API calls or user configuration.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"larik-rook/internal/agent"
	"larik-rook/internal/provider"
	"larik-rook/internal/subagents"
)

type result struct {
	Corpus    string  `json:"corpus"`
	Task      string  `json:"task"`
	Variant   string  `json:"variant"`
	MedianMS  float64 `json:"median_ms"`
	P95MS     float64 `json:"p95_ms"`
	Correct   int     `json:"correct_runs"`
	Runs      int     `json:"runs"`
	Bytes     int     `json:"returned_bytes"`
	Calls     int     `json:"tool_calls"`
	Truncated bool    `json:"truncated"`
	Status    string  `json:"status"`
}
type sample struct {
	text         string
	bytes, calls int
	truncated    bool
}
type variant struct {
	name string
	run  func() sample
}

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'" }
func main() {
	reps := flag.Int("reps", 15, "measured repetitions after one warmup")
	output := flag.String("out", "", "JSON output path (stdout when empty)")
	prototype := flag.Bool("prototype", false, "benchmark bounded filename batching prototype")
	live := flag.Bool("live", false, "run bounded live agent A/B (uses ChatGPT quota; overlay build required)")
	model := flag.String("model", "gpt-6-luna", "live benchmark model")
	suite := flag.String("suite", "pilot", "live suite: pilot or confidence")
	seed := flag.Int64("seed", 20261222, "confidence schedule seed")
	flag.Parse()
	if *reps < 1 {
		panic("reps must be positive")
	}
	if *live {
		runLiveSuite(*reps, *output, *model, *suite, *seed)
		return
	}
	if *prototype {
		runPrototype(*reps, *output)
		return
	}
	rg, err := exec.LookPath("rg")
	must(err)
	fzf, _ := exec.LookPath("fzf")
	tmp, err := os.MkdirTemp("", "rook-discovery-")
	must(err)
	defer os.RemoveAll(tmp)
	var results []result
	for _, corpus := range []struct {
		name           string
		files, ignored int
	}{{"small", 100, 0}, {"large", 800, 0}, {"ignored-tree", 100, 600}} {
		root := filepath.Join(tmp, corpus.name)
		must(os.MkdirAll(root, 0700))
		// rg honors repository .gitignore rules only in a detected Git worktree.
		must(os.MkdirAll(filepath.Join(root, ".git"), 0700))
		count := corpus.files + corpus.ignored
		var target, scope string
		var names []string
		for i := 0; i < count; i++ {
			dir := fmt.Sprintf("pkg%02d", i/100)
			if i >= corpus.files {
				dir = fmt.Sprintf("generated/pkg%02d", i/100)
			}
			name := fmt.Sprintf("file%04d.go", i)
			if i%50 == 0 {
				name = fmt.Sprintf("session%04d.go", i)
			}
			rel := dir + "/" + name
			must(os.MkdirAll(filepath.Join(root, dir), 0700))
			text := "package fixture\n" + strings.Repeat("// ordinary fixture content for navigation benchmarks\n", 40)
			if i == corpus.files-1 {
				text += "// ROOK_UNIQUE_NEEDLE\n"
				target = rel
				scope = dir
			}
			must(os.WriteFile(filepath.Join(root, rel), []byte(text), 0600))
			if i < corpus.files && strings.Contains(name, "session") {
				names = append(names, rel)
			}
		}
		if corpus.ignored > 0 {
			must(os.WriteFile(filepath.Join(root, ".gitignore"), []byte("generated/\n"), 0600))
		}
		w, err := subagents.NewWorkspace(root, nil)
		must(err)
		call := func(name string, args any) sample {
			data, _ := json.Marshal(args)
			text := w.Execute(context.Background(), provider.Call{Name: name, Arguments: string(data)})
			return sample{text, len(text), 1, strings.Contains(text, "truncated") || strings.Contains(text, "scan limit reached")}
		}
		shell := func(cmd string) func() sample {
			return func() sample {
				text, err := agent.RunBash(context.Background(), cmd, root, filepath.Join(tmp, "bash-output"), 10*time.Second, 12000)
				must(err)
				return sample{text, len(text), 1, strings.Contains(text, "truncated") || strings.Contains(text, "scan limit reached")}
			}
		}
		// Locale and tool-specific config are disabled; these are warm-cache trials.
		prefix := "LC_ALL=C " + quote(rg) + " --no-config --no-ignore-global --no-ignore-parent "
		search := func(path string) func() sample {
			return func() sample {
				return call("search_files", map[string]string{"path": path, "query": "ROOK_UNIQUE_NEEDLE"})
			}
		}
		nativeNames := func() sample {
			var all []string
			bytes, calls := 0, 0
			truncated := false
			var walk func(string)
			walk = func(dir string) {
				s := call("list_files", map[string]string{"path": dir})
				bytes += s.bytes
				truncated = truncated || s.truncated
				calls++
				for _, name := range strings.Split(strings.TrimSpace(s.text), "\n") {
					if name == "" || strings.HasPrefix(name, "[") {
						continue
					}
					rel := strings.TrimPrefix(dir+"/"+strings.TrimSuffix(name, "/"), "./")
					if strings.HasSuffix(name, "/") {
						walk(rel)
					} else if strings.Contains(name, "session") {
						all = append(all, rel)
					}
				}
			}
			walk(".")
			sort.Strings(all)
			return sample{strings.Join(all, "\n"), bytes, calls, truncated}
		}
		type task struct {
			name     string
			variants []variant
			check    func(string) bool
		}
		found := func(s string) bool {
			return strings.Contains(s, target+":42:") && strings.Contains(s, "ROOK_UNIQUE_NEEDLE")
		}
		expected := strings.Join(names, "\n")
		clean := func(s string) string {
			var lines []string
			for _, l := range strings.Split(s, "\n") {
				if l != "" && !strings.HasPrefix(l, "[exit ") {
					lines = append(lines, l)
				}
			}
			sort.Strings(lines)
			return strings.Join(lines, "\n")
		}
		tasks := []task{
			{"search-broad", []variant{{"native", search(".")}, {"bash-rg", shell(prefix + "-n -F --case-sensitive --color never -- ROOK_UNIQUE_NEEDLE .")}}, func(s string) bool { return found(strings.ReplaceAll(s, "./", "")) }},
			{"search-scoped", []variant{{"native", search(scope)}, {"bash-rg", shell(prefix + "-n -F --case-sensitive --color never -- ROOK_UNIQUE_NEEDLE " + quote(scope))}}, found},
			{"search-absent", []variant{{"native", func() sample {
				return call("search_files", map[string]string{"path": ".", "query": "NO_SUCH_ROOK_MARKER"})
			}}, {"bash-rg", shell(prefix + "-n -F --case-sensitive --color never -- NO_SUCH_ROOK_MARKER .")}}, func(s string) bool {
				return !strings.Contains(s, "truncated") && (strings.Contains(s, "No matches found") || strings.TrimSpace(s) == "[exit 1, 0.0s]" || strings.HasPrefix(strings.TrimSpace(s), "[exit 1,"))
			}},
			{"read-20-lines", []variant{{"native", func() sample { return call("read_file", map[string]any{"path": target, "start_line": 20, "lines": 20}) }}, {"bash-awk", shell("awk 'NR>=20 && NR<=39 {printf \"%d: %s\\n\",NR,$0} NR>=39 {exit}' " + quote(target))}}, func(s string) bool {
				return strings.Contains(s, "20: // ordinary") && strings.Contains(s, "39: // ordinary") && !strings.Contains(s, "40: ")
			}},
			{"discover-session", []variant{{"native-recursive-list", nativeNames}, {"bash-rg-files", shell(prefix + "--files -g '*session*'")}}, func(s string) bool { return clean(s) == expected }},
		}
		if fzf != "" {
			tasks[4].variants = append(tasks[4].variants, variant{"bash-rg-fzf", shell("set -o pipefail; " + prefix + "--files | FZF_DEFAULT_OPTS= FZF_DEFAULT_OPTS_FILE= " + quote(fzf) + " --no-sort --filter=" + quote("'session"))})
		}
		for _, t := range tasks {
			for _, v := range t.variants {
				v.run()
			}
			rows := make([]result, len(t.variants))
			times := make([][]float64, len(t.variants))
			for i, v := range t.variants {
				rows[i] = result{Corpus: corpus.name, Task: t.name, Variant: v.name, Runs: *reps}
			}
			// Rotate execution order to reduce fixed ordering bias.
			for n := 0; n < *reps; n++ {
				for k := 0; k < len(t.variants); k++ {
					i := (k + n) % len(t.variants)
					start := time.Now()
					s := t.variants[i].run()
					times[i] = append(times[i], float64(time.Since(start).Nanoseconds())/1e6)
					r := &rows[i]
					if t.check(s.text) {
						r.Correct++
					}
					r.Bytes = s.bytes
					r.Calls = s.calls
					r.Truncated = r.Truncated || s.truncated
				}
			}
			for i := range rows {
				sort.Float64s(times[i])
				rows[i].MedianMS = median(times[i])
				rows[i].Status = "complete"
				if rows[i].Correct != *reps {
					rows[i].Status = "validation-failed"
					if rows[i].Truncated {
						rows[i].Status = "incomplete"
					}
					if corpus.ignored > 0 && t.name == "discover-session" && rows[i].Variant == "native-recursive-list" {
						rows[i].Status = "ignore-policy-mismatch"
					}
				}
				rows[i].P95MS = times[i][(len(times[i])*95-1)/100]
				results = append(results, rows[i])
			}
		}
		must(w.Close())
	}
	versions := map[string]string{"go": strings.TrimSpace(runVersion("go", "version")), "rg": strings.TrimSpace(runVersion(rg, "--version")), "fzf": strings.TrimSpace(runVersion(fzf, "--version"))}
	data, err := json.MarshalIndent(map[string]any{"versions": versions, "runtime": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "cpu_count": runtime.NumCPU(), "timestamp": time.Now().UTC().Format(time.RFC3339), "warmups": 1, "repetitions": *reps, "results": results}, "", "  ")
	must(err)
	if *output == "" {
		fmt.Println(string(data))
	} else {
		must(os.WriteFile(*output, append(data, '\n'), 0600))
	}
}
func runVersion(cmd string, args ...string) string {
	if cmd == "" {
		return "unavailable"
	}
	b, e := exec.Command(cmd, args...).CombinedOutput()
	if e != nil {
		return e.Error()
	}
	return string(b)
}

// median expects sorted, nonempty samples.
func median(xs []float64) float64 {
	n := len(xs)
	if n%2 == 0 {
		return (xs[n/2-1] + xs[n/2]) / 2
	}
	return xs[n/2]
}

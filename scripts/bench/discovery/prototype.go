package main

// Benchmark-only batching prototype: all filesystem access remains behind the
// existing Workspace tools. This is not a production tool or a new security boundary.
import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"larik-rook/internal/agent"
	"larik-rook/internal/provider"
	"larik-rook/internal/subagents"
)

type discoveryOptions struct {
	Scope, Name, Extension                      string
	Exclude                                     []string // Explicit relative directory exclusions; NOT gitignore rules.
	MaxListings, MaxMatches, MaxDepth, MaxBytes int
}
type discoveryOutput struct {
	Paths             []string `json:"paths"`
	Complete          bool     `json:"complete"`
	StopReason        string   `json:"stop_reason,omitempty"`
	Listings          int      `json:"internal_listings"`
	IntermediateBytes int      `json:"-"`
}

func discoveryDefaults() discoveryOptions {
	return discoveryOptions{Scope: ".", Name: "session", Extension: ".go", MaxListings: 1000, MaxMatches: 200, MaxDepth: 16, MaxBytes: 12000}
}
func discover(ctx context.Context, w *subagents.Workspace, o discoveryOptions) discoveryOutput {
	out := discoveryOutput{Paths: []string{}, Complete: true}
	stop := func(reason string) { out.Complete = false; out.StopReason = reason }
	if o.MaxListings < 1 || o.MaxMatches < 1 || o.MaxDepth < 0 || o.MaxBytes < 128 {
		stop("invalid_limits")
		return out
	}
	var walk func(string, int)
	walk = func(dir string, depth int) {
		if !out.Complete {
			return
		}
		if ctx.Err() != nil {
			stop("cancelled")
			return
		}
		if depth > o.MaxDepth {
			stop("depth_limit")
			return
		}
		if out.Listings >= o.MaxListings {
			stop("listing_limit")
			return
		}
		args, _ := json.Marshal(map[string]string{"path": dir})
		text := w.Execute(ctx, provider.Call{Name: "list_files", Arguments: string(args)})
		out.Listings++
		out.IntermediateBytes += len(text)
		if strings.HasPrefix(text, "read-only tool:") || strings.HasPrefix(text, "worker file request") {
			stop("listing_error")
			return
		}
		// Underlying tools have no pagination. Never silently treat partial data as complete.
		if strings.Contains(text, "[listing truncated]") || strings.Contains(text, "[directory scan limit reached]") || strings.Contains(text, "[truncated]") {
			stop("underlying_listing_limit")
			return
		}
		for _, name := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
			if name == "" {
				continue
			}
			if ctx.Err() != nil {
				stop("cancelled")
				return
			}
			rel := path.Join(dir, strings.TrimSuffix(name, "/"))
			excluded := false
			for _, ex := range o.Exclude {
				if rel == ex || strings.HasPrefix(rel, ex+"/") {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
			if strings.HasSuffix(name, "/") {
				walk(rel, depth+1)
				if !out.Complete {
					return
				}
				continue
			}
			if !strings.Contains(name, o.Name) || (o.Extension != "" && !strings.HasSuffix(name, o.Extension)) {
				continue
			}
			if len(out.Paths) >= o.MaxMatches {
				stop("match_limit")
				return
			}
			out.Paths = append(out.Paths, rel)
			encoded, _ := json.Marshal(out)
			// Reserve room for stop metadata; deliberately conservative bound.
			if len(encoded) > o.MaxBytes-128 {
				out.Paths = out.Paths[:len(out.Paths)-1]
				stop("output_limit")
				return
			}
		}
	}
	walk(o.Scope, 0)
	sort.Strings(out.Paths)
	return out
}

type prototypeMeasurement struct {
	Corpus           string  `json:"corpus"`
	Task             string  `json:"task"`
	Variant          string  `json:"variant"`
	MedianMS         float64 `json:"median_ms"`
	P95MS            float64 `json:"p95_ms"`
	Passed           int     `json:"passed"`
	Runs             int     `json:"runs"`
	ReturnedBytes    int     `json:"returned_bytes"`
	LogicalCalls     int     `json:"logical_calls"`
	InternalListings int     `json:"internal_listings"`
}
type discoverySample struct {
	paths                  []string
	complete               bool
	bytes, calls, listings int
}

func runPrototype(reps int, output string) {
	rg, err := exec.LookPath("rg")
	must(err)
	tmp, err := os.MkdirTemp("", "rook-discovery-prototype-")
	must(err)
	defer os.RemoveAll(tmp)
	var rows []prototypeMeasurement
	for _, fixture := range []struct {
		name             string
		files, generated int
	}{{"small", 100, 0}, {"large", 800, 0}, {"wide", 8000, 0}, {"generated-heavy", 100, 6000}} {
		root := filepath.Join(tmp, fixture.name)
		must(os.MkdirAll(filepath.Join(root, ".git"), 0700))
		for i := 0; i < fixture.files+fixture.generated; i++ {
			dir := fmt.Sprintf("pkg%03d", i/100)
			if i >= fixture.files {
				dir = "generated/" + dir
			}
			name := fmt.Sprintf("file%05d.go", i)
			if i%50 == 0 {
				name = fmt.Sprintf("session%05d.go", i)
			}
			must(os.MkdirAll(filepath.Join(root, dir), 0700))
			must(os.WriteFile(filepath.Join(root, dir, name), []byte("package fixture\n"), 0600))
		}
		w, err := subagents.NewWorkspace(root, nil)
		must(err)
		for _, task := range []string{"all-files", "exclude-generated", "scoped", "absent"} {
			o := discoveryDefaults()
			if task == "exclude-generated" {
				o.Exclude = []string{"generated"}
			}
			if task == "scoped" {
				o.Scope = "pkg000"
			}
			if task == "absent" {
				o.Name = "no-such-file"
			}
			var expected []string
			for i := 0; i < fixture.files+fixture.generated; i++ {
				if i%50 != 0 || task == "absent" {
					continue
				}
				dir := fmt.Sprintf("pkg%03d", i/100)
				if i >= fixture.files {
					dir = "generated/" + dir
				}
				if task == "exclude-generated" && i >= fixture.files {
					continue
				}
				if task == "scoped" && dir != o.Scope {
					continue
				}
				expected = append(expected, dir+fmt.Sprintf("/session%05d.go", i))
			}
			sort.Strings(expected)
			native := func() discoverySample {
				d := discover(context.Background(), w, o)
				b, _ := json.Marshal(d)
				return discoverySample{d.Paths, d.Complete, len(b), 1, d.Listings}
			}
			// Same safe listing composition, but count all intermediate tool responses as
			// visible to an agent. No claim about actual model round trips is made.
			baseline := func() discoverySample {
				d := discover(context.Background(), w, o)
				return discoverySample{d.Paths, d.Complete, d.IntermediateBytes, d.Listings, d.Listings}
			}
			cmd := "LC_ALL=C " + quote(rg) + " --no-config --no-ignore --hidden --files -g '!.git/**' -g " + quote("*"+o.Name+"*"+o.Extension)
			if len(o.Exclude) > 0 {
				cmd += " -g '!generated/**'"
			}
			cmd += " -- " + quote(o.Scope)
			shell := func() discoverySample {
				text, err := agent.RunBash(context.Background(), cmd, root, filepath.Join(tmp, "output"), 10*time.Second, 12000)
				must(err)
				var paths []string
				for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
					if l != "" && !strings.HasPrefix(l, "[exit ") {
						paths = append(paths, strings.TrimPrefix(l, "./"))
					}
				}
				sort.Strings(paths)
				ok := strings.Contains(text, "[exit 0,") || strings.Contains(text, "[exit 1,")
				return discoverySample{paths, ok && !strings.Contains(text, "omitted"), len(text), 1, 0}
			}
			variants := []struct {
				name string
				run  func() discoverySample
			}{{"native-list-composition", baseline}, {"native-batched-prototype", native}, {"bash-rg-files", shell}}
			times := make([][]float64, len(variants))
			measurements := make([]prototypeMeasurement, len(variants))
			for i, v := range variants {
				v.run()
				measurements[i] = prototypeMeasurement{Corpus: fixture.name, Task: task, Variant: v.name, Runs: reps}
			}
			for n := 0; n < reps; n++ {
				for k := range variants {
					i := (n + k) % len(variants)
					start := time.Now()
					s := variants[i].run()
					times[i] = append(times[i], float64(time.Since(start).Nanoseconds())/1e6)
					r := &measurements[i]
					if s.complete && strings.Join(s.paths, "\n") == strings.Join(expected, "\n") {
						r.Passed++
					}
					r.ReturnedBytes = s.bytes
					r.LogicalCalls = s.calls
					r.InternalListings = s.listings
				}
			}
			for i := range variants {
				sort.Float64s(times[i])
				measurements[i].MedianMS = median(times[i])
				measurements[i].P95MS = times[i][(reps*95-1)/100]
				rows = append(rows, measurements[i])
			}
		}
		must(w.Close())
	}
	data, err := json.MarshalIndent(map[string]any{"runtime": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "repetitions": reps, "warmups": 1, "timestamp": time.Now().UTC().Format(time.RFC3339), "rg": strings.TrimSpace(runVersion(rg, "--version")), "results": rows}, "", "  ")
	must(err)
	if output == "" {
		fmt.Println(string(data))
	} else {
		must(os.WriteFile(output, append(data, '\n'), 0600))
	}
	for _, r := range rows {
		if r.Passed != r.Runs {
			panic("prototype benchmark correctness failure; inspect results")
		}
	}
}

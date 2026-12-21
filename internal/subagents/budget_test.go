package subagents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"larik-rook/internal/config"
	"larik-rook/internal/provider"
	"larik-rook/internal/telemetry"
)

func inspectedResponse(reply string) *provider.Response {
	return &provider.Response{
		Reply: reply,
		Items: []provider.Item{json.RawMessage(`{"role":"assistant","opaque":"OPAQUE-DO-NOT-RETURN"}`)},
		Calls: []provider.Call{{ID: "read", Name: "read_file", Arguments: `{"path":"source.go","start_line":2,"lines":1}`}},
		Usage: provider.Usage{Input: 10, Output: 2},
	}
}

func TestWorkerReservesFinalCallForFindingsWithinExistingBudget(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxTurns = 3
	calls := 0
	rec := telemetry.New("worker-budget-test")
	ctx := telemetry.With(context.Background(), rec)
	batch, err := Run(ctx, []Task{{"audit", "inspect source.go:2"}}, Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(_ context.Context, req provider.Request) (*provider.Response, error) {
			calls++
			for _, want := range []string{fmt.Sprintf("call %d of 3", calls), fmt.Sprintf("%d calls remaining including this one", 4-calls)} {
				if !strings.Contains(req.Instructions, want) {
					t.Errorf("missing budget %q", want)
				}
			}
			if calls < 3 {
				if len(req.Tools) != 3 {
					t.Errorf("inspection tool count %d", len(req.Tools))
				}
				return inspectedResponse("Interim observation: source.go contains evidence; still checking."), nil
			}
			if len(req.Tools) != 0 || !strings.Contains(req.Instructions, "FINAL CALL") {
				t.Error("last call was not findings-only")
			}
			if !strings.Contains(string(req.Items[len(req.Items)-1]), "needle evidence") {
				t.Error("last inspection result missing from synthesis")
			}
			return &provider.Response{Reply: "source.go:2: evidence found; no changes made.", Usage: provider.Usage{Input: 10, Output: 2}}, nil
		}, nil
	}})
	if err != nil || calls != 3 || batch.Requests != 3 || batch.Usage.Input != 30 || batch.Usage.Output != 6 {
		t.Fatal(batch, err)
	}
	r := batch.Results[0]
	if r.Status != "ok" || r.PartialOutput != "" || !strings.Contains(r.Output, "source.go:2") {
		t.Fatal(r)
	}
	if rec.Report().Totals["subagent_file"].Count != 2 {
		t.Fatal("final call dispatched a file operation")
	}
	if strings.Contains(batch.JSON(), "partial_output") {
		t.Fatal("successful final findings mislabeled as partial")
	}
}

func TestWorkerOneCallBudgetCannotInspectFiles(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	settings := config.DefaultSubagents()
	settings.MaxTurns = 1
	calls := 0
	batch, err := Run(context.Background(), []Task{{"audit", "state the available evidence and limitations"}}, Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(_ context.Context, req provider.Request) (*provider.Response, error) {
			calls++
			if len(req.Tools) != 0 || !strings.Contains(req.Instructions, "FINAL CALL") {
				t.Error("single-call budget allowed exploration")
			}
			return &provider.Response{Reply: "No files inspected: the one-call budget permits a summary only."}, nil
		}, nil
	}})
	if err != nil || calls != 1 || batch.Results[0].Status != "ok" {
		t.Fatal(batch, err)
	}
}

func TestFinalCallToolRequestsNeverExecuteAndKeepLabeledInterimText(t *testing.T) {
	for _, limit := range []int{1, 2, 6} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			w, root := fixtureWorkspace(t)
			settings := config.DefaultSubagents()
			settings.MaxTurns = limit
			calls := 0
			rec := telemetry.New("final-call-rejection")
			batch, err := Run(telemetry.With(context.Background(), rec), []Task{{"audit", "inspect source.go"}}, Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
				return fakeProvider{}, func(_ context.Context, req provider.Request) (*provider.Response, error) {
					calls++
					if calls < limit {
						return inspectedResponse("Visible interim evidence; coverage is not complete."), nil
					}
					if len(req.Tools) != 0 {
						t.Error("final call still offered tools")
					}
					return &provider.Response{Reply: "Visible interim evidence; still missing other files.", Calls: []provider.Call{
						{ID: "bad-shell", Name: "bash", Arguments: `{"command":"touch forbidden.txt"}`},
						{ID: "bad-read", Name: "read_file", Arguments: `{"path":"source.go"}`},
					}}, nil
				}, nil
			}})
			if err != nil || calls != limit || batch.Requests != limit {
				t.Fatal(batch, err)
			}
			r := batch.Results[0]
			if r.Status != "step_limit" || !strings.Contains(r.Output, "not executed") || !strings.Contains(r.PartialOutput, "Unverified partial") || !strings.Contains(r.PartialOutput, "Visible interim") {
				t.Fatal(r)
			}
			if rec.Report().Totals["subagent_file"].Count != limit-1 {
				t.Fatal("unexpected final tool dispatch")
			}
			if _, err := os.Stat(filepath.Join(root, "forbidden.txt")); !os.IsNotExist(err) {
				t.Fatal("worker obtained shell access")
			}
			if strings.Contains(r.PartialOutput, "OPAQUE-DO-NOT-RETURN") || strings.Contains(r.PartialOutput, "needle evidence") {
				t.Fatal("raw tool output or opaque content leaked into partial result")
			}
		})
	}
}

func TestFailedWorkersPreserveOnlyBoundedVisibleInterimText(t *testing.T) {
	cases := []struct {
		name, status string
		response     *provider.Response
		err          error
		keep         bool
	}{
		{"request error", "error", nil, errors.New("PRIVATE-ERROR-DO-NOT-EXPOSE"), true},
		{"deadline", "deadline", nil, context.DeadlineExceeded, true},
		{"cancelled", "cancelled", nil, context.Canceled, true},
		{"incomplete", "incomplete", &provider.Response{Incomplete: true, Reply: "Latest visible incomplete finding."}, nil, true},
		{"empty", "error", &provider.Response{}, nil, true},
		{"refused", "refused", &provider.Response{Refusal: "no", Reply: "REFUSED-TEXT-DO-NOT-EXPOSE"}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w, _ := fixtureWorkspace(t)
			settings := config.DefaultSubagents()
			settings.MaxTurns = 3
			calls := 0
			batch, err := Run(context.Background(), []Task{{"audit", "inspect source.go"}}, Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
				return fakeProvider{}, func(context.Context, provider.Request) (*provider.Response, error) {
					calls++
					if calls == 1 {
						return inspectedResponse(strings.Repeat("visible evidence 🙂; ", 500)), nil
					}
					return tc.response, tc.err
				}, nil
			}})
			if err != nil || calls != 2 || batch.Results[0].Status != tc.status {
				t.Fatal(batch, err)
			}
			r := batch.Results[0]
			if (r.PartialOutput != "") != tc.keep {
				t.Fatal(r)
			}
			if len(r.Output)+len(r.PartialOutput) > maxResultBytes {
				t.Fatal("failure result exceeded bounds")
			}
			for _, sentinel := range []string{"OPAQUE-DO-NOT-RETURN", "PRIVATE-ERROR-DO-NOT-EXPOSE", "REFUSED-TEXT-DO-NOT-EXPOSE", "needle evidence"} {
				if strings.Contains(batch.JSON(), sentinel) {
					t.Fatalf("unexpected content: %s", sentinel)
				}
			}
		})
	}
}

func TestContextLimitKeepsInterimTextWithoutAnotherRequest(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	calls := 0
	batch, err := Run(context.Background(), []Task{{"audit", "inspect source.go"}}, Options{Settings: config.DefaultSubagents(), Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(context.Context, provider.Request) (*provider.Response, error) {
			calls++
			r := inspectedResponse("Visible partial evidence before the context limit.")
			r.Items = []provider.Item{fakeProvider{}.User(strings.Repeat("x", maxContextBytes))}
			return r, nil
		}, nil
	}})
	if err != nil || calls != 1 || batch.Results[0].Status != "context_limit" || !strings.Contains(batch.Results[0].PartialOutput, "Visible partial evidence") {
		t.Fatal(batch, err)
	}
}

func TestToolDescriptionExposesBudgetAndFocusedDelegationGuidance(t *testing.T) {
	spec := Spec(2, 6)
	for _, want := range []string{"narrow", "concrete paths", "at most 6 model calls", "reserved final", "at most 2 worker(s)", "partial_output"} {
		if !strings.Contains(spec.Description, want) {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestCostStopDoesNotSpendReservedFinalCall(t *testing.T) {
	w, _ := fixtureWorkspace(t)
	remaining := .1
	calls := 0
	batch, err := Run(context.Background(), []Task{{"audit", "inspect source.go"}}, Options{Settings: config.DefaultSubagents(), Workspace: w, FirstID: 1, RemainingCost: &remaining, Cost: func(provider.Usage) float64 { return .2 }, NewSender: func(int) (provider.Provider, Sender, error) {
		return fakeProvider{}, func(context.Context, provider.Request) (*provider.Response, error) {
			calls++
			return inspectedResponse("Interim visible finding before the cost stop."), nil
		}, nil
	}})
	if err != nil || calls != 1 || !batch.CostLimited || batch.Results[0].Status != "cost_limit" || batch.Results[0].PartialOutput == "" {
		t.Fatal(batch, err)
	}
}

func TestFileOperationLimitIsAdvertisedAndEnforced(t *testing.T) {
	if maxFileCallsPerStep != 8 {
		t.Fatal("existing eight-operation limit changed")
	}
	want := fmt.Sprintf("at most %d file operations", maxFileCallsPerStep)
	for _, guidance := range []string{Spec(4, 6).Description, workerInstructions(1, 6), workerInstructions(6, 6)} {
		if !strings.Contains(guidance, want) {
			t.Fatalf("missing %q in guidance", want)
		}
	}
	for _, count := range []int{maxFileCallsPerStep, maxFileCallsPerStep + 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			w, _ := fixtureWorkspace(t)
			settings := config.DefaultSubagents()
			settings.MaxTurns = 2
			calls := 0
			rec := telemetry.New("worker-file-limit")
			batch, err := Run(telemetry.With(context.Background(), rec), []Task{{"audit", "inspect source.go"}}, Options{Settings: settings, Workspace: w, FirstID: 1, NewSender: func(int) (provider.Provider, Sender, error) {
				return fakeProvider{}, func(context.Context, provider.Request) (*provider.Response, error) {
					calls++
					if calls > 1 {
						return &provider.Response{Reply: "source.go:2: evidence."}, nil
					}
					resp := inspectedResponse("Interim visible evidence.")
					for len(resp.Calls) < count {
						call := resp.Calls[0]
						call.ID = fmt.Sprintf("read-%d", len(resp.Calls)+1)
						resp.Calls = append(resp.Calls, call)
					}
					return resp, nil
				}, nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			r := batch.Results[0]
			dispatched := rec.Report().Totals["subagent_file"].Count
			if count == maxFileCallsPerStep {
				if r.Status != "ok" || calls != 2 || dispatched != count {
					t.Fatal(r, calls, dispatched)
				}
			} else if r.Status != "error" || calls != 1 || dispatched != 0 || !strings.Contains(r.Output, fmt.Sprintf("maximum %d", maxFileCallsPerStep)) {
				t.Fatal(r, calls, dispatched)
			}
		})
	}
}

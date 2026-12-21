package team

import (
	"strings"
	"testing"
)

func TestPromptTellsAReopenedTaskItsWorkIsOnTheBranch(t *testing.T) {
	cfg := DefaultConfig()
	role, _ := cfg.Role("engineer")
	task := Task{ID: 3, Title: "Fix it", Role: "engineer", Dir: "/repo", Branch: "larik/task-3-fix-it", Base: "main"}
	const line = "Your earlier work is already committed on this branch"
	if p := Prompt(cfg, role, task, "larik desktop control"); strings.Contains(p, line) {
		t.Errorf("a first run is told of earlier work:\n%s", p)
	}
	task.Rounds = 1
	if p := Prompt(cfg, role, task, "larik desktop control"); !strings.Contains(p, line) {
		t.Errorf("a reopened task is not told its work is on the branch:\n%s", p)
	}
}

func TestDefaultRolePromptsFitAndValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatal(err)
	}
}

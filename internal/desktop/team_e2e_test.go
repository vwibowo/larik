//go:build !windows

package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"larik/internal/desktop/team"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// An engineer task runs as a real worker session: the wrapper reports its
// start and end, the agent gets its prompt and commits on the task branch,
// the repository goes back to main, and the tech lead reviews the branch.
func TestTeamRunsAWorkerInARealSession(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	client := startTestServer(t)
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	gitIn(t, repo, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "README"), []byte("v1\n"), 0o644)
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "first")

	// A stand-in for a CLI agent: it keeps its prompt, changes a file and
	// commits, as told.
	env := `GIT_CONFIG_GLOBAL=/dev/null GIT_AUTHOR_NAME=a GIT_AUTHOR_EMAIL=a@example.com GIT_COMMITTER_NAME=a GIT_COMMITTER_EMAIL=a@example.com`
	engineer := `printf '%s' "$LARIK_TASK_PROMPT" > "$TMPDIR_PROMPT"; echo v2 > README; ` + env + ` git commit -qam "Bump to v2"`
	promptFile := filepath.Join(t.TempDir(), "prompt")
	t.Setenv("TMPDIR_PROMPT", promptFile)
	cfg := team.Config{Roles: []team.Role{
		{Name: "Engineer", Handle: "engineer", Command: engineer, Branch: true},
		{Name: "Tech Lead", Handle: "techlead", Command: `git log --oneline -1 > "$TMPDIR_PROMPT.review"`, Reviews: true},
	}}
	board, err := team.OpenBoard(filepath.Join(t.TempDir(), "board.json"))
	if err != nil {
		t.Fatal(err)
	}
	d := team.NewDispatcher(team.Options{Board: board, Config: func(string) team.Config { return cfg }, Control: "larik desktop control --agent team"})
	d.SetRunner(teamRunner{client})
	task, err := d.Add(team.NewTask{Title: "Bump version", Role: "engineer", Dir: repo, Instructions: "make it v2"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; board: %+v", what, board.Snapshot())
			}
			d.Tick()
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitFor("the engineer's task to reach review", func() bool {
		got, _ := board.Get(task.ID)
		return got.State == team.Review && got.Settled
	})
	got, _ := board.Get(task.ID)
	if !strings.Contains(got.Summary, "Bump to v2") {
		t.Fatalf("summary = %q", got.Summary)
	}
	prompt, _ := os.ReadFile(promptFile)
	if !strings.Contains(string(prompt), "Task #1: Bump version") || !strings.Contains(string(prompt), "make it v2") {
		t.Fatalf("the agent's prompt:\n%s", prompt)
	}
	if log := gitIn(t, repo, "log", "--oneline", "main.."+got.Branch); !strings.Contains(log, "Bump to v2") {
		t.Fatalf("branch %s holds %q", got.Branch, log)
	}
	waitFor("the review to finish", func() bool {
		for _, o := range board.Snapshot() {
			if o.ReviewOf == task.ID && o.State == team.Done && o.Settled {
				return true
			}
		}
		return false
	})
	review, _ := os.ReadFile(promptFile + ".review")
	if !strings.Contains(string(review), "Bump to v2") {
		t.Fatalf("the reviewer saw %q, not the task branch", review)
	}
	if cur := gitIn(t, repo, "branch", "--show-current"); cur != "main" {
		t.Fatalf("repository left on %q", cur)
	}
	if data, _ := os.ReadFile(filepath.Join(repo, "README")); string(data) != "v1\n" {
		t.Fatalf("main's README = %q; the work belongs on the branch", data)
	}
}

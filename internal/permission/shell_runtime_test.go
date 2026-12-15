package permission

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeShellModes(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct {
		mode    Mode
		command string
		want    Decision
	}{
		{ModePlan, "cat main.go | head -n 5", Allow},
		{ModeChat, "echo hello > file", Deny},
		{ModePlan, "python3 -c 'print(1)'", Deny},
		{ModeBuild, "echo hello > file", Allow},
		{ModeBuild, "rm -rf src", Ask},
		{ModeBuild, "git push origin main", Ask},
		{ModeBuild, "cat ~/.ssh/id_rsa", Ask},
		{ModeBuild, "rg --pre=sh x", Ask},
		{ModePlan, "echo $(touch file)", Deny},
	} {
		c := NewChecker(tc.mode, Rules{}, dir)
		in, _ := json.Marshal(map[string]string{"command": tc.command})
		got, _ := c.Decide(Call{Tool: "bash", Input: in})
		if got != tc.want {
			t.Errorf("%s %s: %v want %v", tc.mode, tc.command, got, tc.want)
		}
	}
}
func TestSessionGrantResume(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "grants.json")
	call := Call{Tool: "bash", Input: json.RawMessage(`{"command":"python3 -c 'print(1)'"}`)}
	c := strictChecker(ModeBuild, Rules{}, dir)
	if err := c.SetGrantFile(path); err != nil {
		t.Fatal(err)
	}
	if err := c.Remember(call); err != nil {
		t.Fatal(err)
	}
	resumed := strictChecker(ModeBuild, Rules{}, dir)
	if err := resumed.SetGrantFile(path); err != nil {
		t.Fatal(err)
	}
	if d, _ := resumed.Decide(call); d != Allow {
		t.Fatal("grant lost on resume")
	}
	resumed.SetMode(ModePlan)
	if d, _ := resumed.Decide(call); d != Deny {
		t.Fatal("grant bypassed plan")
	}
	fresh := strictChecker(ModeBuild, Rules{}, dir)
	if d, _ := fresh.Decide(call); d != Ask {
		t.Fatal("grant leaked to fresh session")
	}
}

func TestChangedQuotedScriptInvalidatesGrant(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "my script.py")
	if e := os.WriteFile(script, []byte("print(1)"), 0600); e != nil {
		t.Fatal(e)
	}
	input, _ := json.Marshal(map[string]string{"command": "python3 'my script.py'"})
	call := Call{Tool: "bash", Input: input}
	c := strictChecker(ModeBuild, Rules{}, dir)
	if e := c.Remember(call); e != nil {
		t.Fatal(e)
	}
	if d, _ := c.Decide(call); d != Allow {
		t.Fatal("approval lost")
	}
	os.WriteFile(script, []byte("print(2)"), 0600)
	if d, _ := c.Decide(call); d != Ask {
		t.Fatal("changed script reused approval")
	}
}
func TestReadOnlyCannotExecuteSearchPreprocessor(t *testing.T) {
	c := NewChecker(ModeChat, Rules{}, t.TempDir())
	in, _ := json.Marshal(map[string]string{"command": "rg --pre sh pattern"})
	if d, _ := c.Decide(Call{Tool: "bash", Input: in}); d != Deny {
		t.Fatal("read-only search executed shell")
	}
}

func TestPrivateMemoryAndScratchStayAgentLocal(t *testing.T) {
	root := t.TempDir()
	scratch := t.TempDir()
	c := NewChecker(ModePlan, Rules{}, root)
	c.SetScratchPath(scratch)
	c.SetContextPath(filepath.Join(scratch, "context.json"))
	command := func(c *Checker, path string) Decision {
		in, _ := json.Marshal(map[string]string{"command": "printf test > " + path})
		d, _ := c.Decide(Call{Tool: "bash", Input: in})
		return d
	}
	if command(c, filepath.Join(scratch, "notes")) != Allow {
		t.Fatal("scratch denied")
	}
	child := c.WithCwd(root).Restricted(ModePlan)
	child.SetContextPath(filepath.Join(root, "child-memory"))
	if command(c, filepath.Join(scratch, "context.json")) != Allow {
		t.Fatal("child changed parent's memory policy")
	}
	if command(child, filepath.Join(scratch, "context.json")) != Deny {
		t.Fatal("child can edit parent memory")
	}
	if command(c, filepath.Join(root, "file")) != Deny {
		t.Fatal("scratch exception widened project access")
	}
}

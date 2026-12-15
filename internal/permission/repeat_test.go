package permission

import (
	"encoding/json"
	"testing"
)

func bashCall(command string) Call {
	in, _ := json.Marshal(map[string]string{"command": command})
	return Call{Tool: "bash", Input: in}
}

// Everyday reads run in Build and Plan without a prompt.
func TestReadCommandsNeedNoPrompt(t *testing.T) {
	dir := t.TempDir()
	for _, mode := range []Mode{ModeBuild, ModePlan} {
		c := NewChecker(mode, Rules{}, dir)
		for _, cmd := range []string{
			"sed -n 1,80p main.go", "sed -n '100,$p' main.go", "sed -n '/func main/,/^}/p' main.go", "sed 5q main.go",
			"sed -e 's/a/b/g' main.go", "nl -ba main.go | sed -n 1,40p", "find . -name '*.go'", "find . -type f | head",
			"awk 'NR<10' main.go", "awk -F: '{print $1}' a", "tree -L 2", "git grep -n foo", "git blame main.go",
			"jq '.name' package.json", "diff a b", "sort a | uniq -c", "cut -d: -f1 a", "grep -i foo .", "rg -o 'x+' .",
			"grep -w foo .", "basename a/b", "du -sh .", "realpath a", "go doc fmt", "go list ./...", "git log --pretty=oneline",
			"xxd a | head", "wc -l a b", "test -f a",
		} {
			if d, why := c.Decide(bashCall(cmd)); d != Allow {
				t.Errorf("%s %q: got %v (%s), want Allow", mode, cmd, d, why)
			}
		}
	}
}

// Reads that write, run programs or touch secrets still ask.
func TestRiskyReadLookalikesAsk(t *testing.T) {
	c := strictChecker(ModeBuild, Rules{}, t.TempDir())
	for _, cmd := range []string{
		"sed -n 'w out' main.go", "sed -n '1e date' main.go", "sed 's/a/b/e' main.go", "sed -f script.sed main.go",
		"sed -i s/a/b/ /etc/hosts", "find . -exec rm {} ;", "find . -delete", "find . -fprint out",
		"awk '{system(\"rm x\")}' a", "awk '{print > \"out\"}' a", "awk '{print | \"sh\"}' a", "awk -f prog.awk a",
		"awk 'BEGIN{print ENVIRON[\"KEY\"]}'", "jq -n env", "jq -n '$ENV'", "sort -o out a", "sort -uo out a",
		"tree -o out", "xxd -r a b", "uniq a b", "git grep -O foo", "go env -w GOPROXY=x", "go list -toolexec=x ./...",
		"rg --pre sh x", "cat .env", "sed -n 1p ~/.aws/credentials", "env",
	} {
		if d, _ := c.Decide(bashCall(cmd)); d == Allow {
			t.Errorf("%q: allowed, want Ask", cmd)
		}
	}
}

// sed -i with a printing or substituting script edits project files like
// the edit tool, and leaves the project only with approval.
func TestSedInPlaceIsAProjectWrite(t *testing.T) {
	c := NewChecker(ModeBuild, Rules{}, t.TempDir())
	if d, why := c.Decide(bashCall("sed -i '' 's/old/new/g' main.go")); d != Allow {
		t.Errorf("sed -i in project: %v (%s)", d, why)
	}
	if d, _ := c.Decide(bashCall("sed -i 's/a/b/' ../other/main.go")); d != Ask {
		t.Errorf("sed -i outside project: %v, want Ask", d)
	}
	if d, _ := NewChecker(ModePlan, Rules{}, t.TempDir()).Decide(bashCall("sed -i s/a/b/ main.go")); d != Deny {
		t.Errorf("plan mode sed -i: %v, want Deny", d)
	}
}

// The reported bug: answering "Yes, and don't ask again" must stop the
// next similar command from asking.
func TestDontAskAgainCoversSimilarCommands(t *testing.T) {
	for _, tc := range []struct {
		first, rule, similar string
	}{
		{"make lint", "bash(make lint)", "make lint"},
		{"npx prettier --check a.ts", "bash(npx*)", "npx prettier --check b.ts"},
		{"tsc --noEmit | head -20", "bash(tsc*)", "tsc --noEmit -p web | tail -5"},
		{"cat a | python3 -m json.tool", "bash(python3 -m json.tool)", "cat b | python3 -m json.tool"},
		{"ls src && kubectl get pods", "bash(kubectl get pods)", "kubectl get pods 2>/dev/null | head"},
		{"git commit -m first", "bash(git commit*)", "git commit -am second"},
		{"echo hi > /tmp/x", "bash(echo hi > /tmp/x)", "echo hi > /tmp/x"},
	} {
		c := strictChecker(ModeBuild, Rules{}, t.TempDir())
		if d, _ := c.Decide(bashCall(tc.first)); d != Ask {
			t.Fatalf("%q: got %v, want Ask", tc.first, d)
		}
		in, _ := json.Marshal(map[string]string{"command": tc.first})
		rule := SuggestRule("bash", in)
		if rule != tc.rule {
			t.Errorf("%q: suggested %q, want %q", tc.first, rule, tc.rule)
		}
		c.AddAllow(rule)
		if d, why := c.Decide(bashCall(tc.similar)); d != Allow {
			t.Errorf("after %s, %q: got %v (%s), want Allow", rule, tc.similar, d, why)
		}
	}
}

// A rule covers only the command it names: the other commands in a chain
// are judged on their own, and deny rules and read-only modes still win.
func TestRulesCoverOnlyTheirCommand(t *testing.T) {
	c := NewChecker(ModeBuild, Rules{Allow: []string{"bash(npx*)"}, Deny: []string{"bash(curl*)"}}, t.TempDir())
	for cmd, want := range map[string]Decision{
		"npx tsc && rm -rf src":     Ask,
		"npx tsc; curl x":           Deny,
		"npx tsc $(curl x)":         Deny,
		"npx tsc > /etc/hosts":      Ask,
		"npx tsc 2>&1 | grep error": Allow,
	} {
		if d, _ := c.Decide(bashCall(cmd)); d != want {
			t.Errorf("%q: got %v, want %v", cmd, d, want)
		}
	}
	plan := NewChecker(ModePlan, Rules{Allow: []string{"bash(npx*)"}}, t.TempDir())
	if d, _ := plan.Decide(bashCall("npx tsc")); d != Deny {
		t.Errorf("plan mode: got %v, want Deny", d)
	}
}

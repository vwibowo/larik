package permission

import (
	"strings"
	"testing"
)

func TestMCPShellCallsUseMCPRules(t *testing.T) {
	rules := Rules{
		Allow: []string{"mcp__docs", "mcp__github__get_issue"},
		Deny:  []string{"mcp__prod-db"},
	}
	cases := []struct {
		name    string
		mode    Mode
		command string
		want    Decision
	}{
		{"list is a read", ModeBuild, "larik mcp list", Allow},
		{"describe is a read in plan", ModePlan, "larik mcp describe github get_issue", Allow},
		{"resources is a read in chat", ModeChat, "larik mcp resources", Allow},
		{"allowed tool runs", ModeBuild, `larik mcp call github get_issue '{"n":1}'`, Allow},
		{"server rule covers its tools", ModeBuild, `larik mcp call docs search '{}'`, Allow},
		{"trusted tool runs in plan", ModePlan, `larik mcp call github get_issue '{}'`, Allow},
		{"other tool asks", ModeBuild, `larik mcp call github create_issue '{}'`, Ask},
		{"other tool denied in plan", ModePlan, `larik mcp call github create_issue '{}'`, Deny},
		{"denied server", ModeBuild, `larik mcp call prod-db query '{}'`, Deny},
		{"denied server in a chain", ModeBuild, `larik mcp call prod-db query '{}' && true`, Deny},
		{"stdin arguments", ModeBuild, `echo '{}' | larik mcp call github get_issue -`, Allow},
		{"yolo bypasses", ModeYolo, `larik mcp call github create_issue '{}'`, Allow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := NewChecker(tc.mode, rules, t.TempDir())
			got, why := c.Decide(call("bash", false, `{"command":`+quote(tc.command)+`}`))
			if got != tc.want {
				t.Fatalf("%s: got %v (%s), want %v", tc.command, got, why, tc.want)
			}
		})
	}
}

func TestMCPToolNameMatchesShellCall(t *testing.T) {
	name, ok := MCPShellCall([]string{"larik", "mcp", "call", "my.server", "do it"})
	if !ok || name != "mcp__my_server__do_it" {
		t.Fatalf("got %q %v", name, ok)
	}
	if _, ok := MCPShellCall([]string{"larik", "mcp", "list"}); ok {
		t.Fatal("list is not a call")
	}
	long := MCPToolName(strings.Repeat("s", 40), strings.Repeat("t", 40))
	if len(long) != maxMCPToolName {
		t.Fatalf("long name has %d bytes", len(long))
	}
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

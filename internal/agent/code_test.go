package agent

import (
	"encoding/json"
	"strings"

	"larik/internal/llm"
	"larik/internal/tools"
)

// codeDeclared is what code execution declares over tools.Default():
// run_code, the whole-file writes and the conversation-level tools it has
// (plan mode adds exit_plan_mode).
const codeDeclared = "run_code,write,write_files,todo_write"

func declaredNames(specs []llm.ToolSpec) string {
	names := make([]string, len(specs))
	for i, sp := range specs {
		names[i] = sp.Name
	}
	return strings.Join(names, ",")
}

func runCodeUse(id, code string) llm.Block {
	in, _ := json.Marshal(map[string]string{"code": code})
	return toolUse(id, tools.CodeToolName, string(in))
}

// strongCode gives "fake/strong" scripts only and every other model tools.
func strongCode(provider, model string) tools.Execution {
	if provider+"/"+model == "fake/strong" {
		return tools.ExecCode
	}
	return tools.ExecTools
}

package tools

import "fmt"

// Execution is how the model carries out actions. Only ExecTools runs:
// the run_code script runner is retired, and the other values remain so
// settings and benchmark flags that name them still parse (config refuses
// them with its own message).
type Execution string

const (
	// ExecTools offers the tools only.
	ExecTools Execution = "tools"
	// ExecHybrid offered the tools and run_code (retired).
	ExecHybrid Execution = "hybrid"
	// ExecCode offered run_code in place of most tools (retired).
	ExecCode Execution = "code"
)

// DefaultExecution is the execution of a model with no setting of its own.
const DefaultExecution = ExecTools

func ParseExecution(s string) (Execution, error) {
	switch e := Execution(s); e {
	case ExecTools, ExecHybrid, ExecCode:
		return e, nil
	case "":
		return DefaultExecution, nil
	}
	return "", fmt.Errorf("unknown execution %q (tools, hybrid, code)", s)
}

// CodeToolName is the retired script runner's name, kept to render the
// run_code calls of sessions recorded before it was removed.
const CodeToolName = "run_code"

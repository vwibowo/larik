package agent

import "larik/internal/tools"

func FreehandTools(addons tools.Addons) *tools.Registry {
	reg := tools.NewRegistry(tools.Bash{}, tools.Read{}, tools.Grep{}, tools.Glob{}, AskUserTool{}, ExitPlanTool{})
	if addons.Has(tools.AddonRawOutput) {
		reg = reg.With(tools.RawOutput{})
	}
	return reg
}

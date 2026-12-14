package agent

import "larik/internal/tools"

func CoreTools(addons tools.Addons) *tools.Registry {
	reg := tools.NewRegistry(tools.Bash{}, TaskTool{}, ContextTool{}, AskUserTool{})
	if addons.Has(tools.AddonRawOutput) {
		reg = reg.With(tools.RawOutput{})
	}
	return reg
}

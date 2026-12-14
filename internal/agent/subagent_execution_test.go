package agent

// namedExecutionProvider needs no live CLI: these tests inspect the child
// registry and model-change policy, never send a provider request.
type namedExecutionProvider struct {
	fakeProvider
	name string
}

func (p *namedExecutionProvider) Name() string { return p.name }

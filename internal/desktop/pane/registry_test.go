package pane

import "testing"

func TestRegistry(t *testing.T) {
	r, err := NewRegistry(Plugin{Kind: "terminal", Name: "Terminal", Default: true, Actions: []string{"read", "send"}}, Plugin{Kind: "browser", Name: "Browser", Actions: []string{"navigate"}})
	if err != nil {
		t.Fatal(err)
	}
	all := r.All()
	if len(all) != 2 || all[0].Kind != "terminal" || all[1].Kind != "browser" {
		t.Fatalf("registration order: %+v", all)
	}
	all[0].Kind = "changed"
	if got, _ := r.Get("terminal"); got.Kind != "terminal" {
		t.Fatal("All exposed registry storage")
	}
	if !r.Supports("terminal", "read") || r.Supports("browser", "read") || !r.KnownAction("navigate") {
		t.Fatal("action lookup did not use pane ownership")
	}
	all[0].Actions[0] = "changed"
	if !r.Supports("terminal", "read") {
		t.Fatal("All exposed action storage")
	}
	for _, plugins := range [][]Plugin{
		{{Kind: "x", Name: "X"}},
		{{Kind: "x", Name: "X", Default: true}, {Kind: "x", Name: "Y"}},
		{{Kind: "x", Name: "X", Default: true}, {Kind: "y", Name: "Y", Default: true}},
		{{Kind: "x", Name: "X", Default: true, Actions: []string{"read", "read"}}},
		{{Kind: "x", Name: "X", Default: true, ControlLane: "invalid"}},
	} {
		if _, err := NewRegistry(plugins...); err == nil {
			t.Fatalf("accepted invalid plugins: %+v", plugins)
		}
	}
}

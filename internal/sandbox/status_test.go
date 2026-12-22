package sandbox

import "testing"

func TestConstructedSummary(t *testing.T) {
	var nilPolicy *Confinement
	if s := nilPolicy.Summary(); s.Mode != "off" || s.Network != "" || s.Environment != "inherit" {
		t.Fatal(s)
	}
	c := &Confinement{s: Settings{Mode: "off", Network: "none"}, e: Env{Mode: "filter"}}
	if s := c.Summary(); s.Network != "" || s.Environment != "filter" {
		t.Fatal(s)
	}
	// A constructed test policy exercises formatting without launching Seatbelt (also works on Linux).
	c.s = Settings{Mode: "project", Write: []string{"/extra"}, AllowRead: []string{"/read"}, AllowSockets: []string{"/socket"}}
	s := c.Summary()
	if s.Mode != "project" || s.Network != "all" || s.Write[0] != "/extra" {
		t.Fatal(s)
	}
	s.Write[0] = "/changed"
	if c.s.Write[0] != "/extra" {
		t.Fatal("summary aliases active policy")
	}
	for _, network := range []string{"all", "local", "none"} {
		c.s.Network = network
		if c.Summary().Network != network {
			t.Fatal(c.Summary())
		}
	}
}

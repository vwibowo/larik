package app

import (
	"slices"
	"testing"

	"larik/internal/tools"
)

func TestNewSessionsTakeTheDefaultTools(t *testing.T) {
	cwd := telemetryEnv(t, `{`+localProvider+`,"default_tools":["skills","memory"]}`)
	a, err := Setup(cwd, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	open := func(o Options) tools.Addons {
		t.Helper()
		s, err := a.Open(o)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close("other")
		return s.ToolAddons
	}
	if got := open(Options{}); !slices.Equal(got, tools.Addons{"memory", "skills"}) {
		t.Errorf("none asked for: %v, want the default", got)
	}
	if got := open(Options{ToolAddons: tools.Addons{}}); len(got) != 0 {
		t.Errorf("--tools none: %v", got)
	}
	if got := open(Options{ToolAddons: tools.Addons{tools.AddonWeb}}); !slices.Equal(got, tools.Addons{tools.AddonWeb}) {
		t.Errorf("asked for web: %v", got)
	}

	// A resumed session keeps its own add-ons, even none.
	s, err := a.Open(Options{ToolAddons: tools.Addons{}})
	if err != nil {
		t.Fatal(err)
	}
	id := s.ID
	s.Close("other")
	if got := open(Options{ResumeID: id}); len(got) != 0 {
		t.Errorf("resumed: %v, want its own (none)", got)
	}
}

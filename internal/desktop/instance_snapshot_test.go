package desktop

import (
	"encoding/json"
	"testing"

	"larik/internal/desktop/pane"
	databaseplugin "larik/internal/desktop/plugins/database"
	filesplugin "larik/internal/desktop/plugins/files"
	terminalplugin "larik/internal/desktop/plugins/terminal"
)

func TestLayoutUsesPluginInstanceState(t *testing.T) {
	files := filesplugin.NewState(t.TempDir())
	defer files.Close()
	database := databaseplugin.NewState()
	defer database.Close()
	cases := []struct {
		kind, key string
		instance  pane.Instance
	}{
		{"terminal", "fontSize", &terminalplugin.State{FontSize: 15}},
		{"browser", "tabs", &browserPane{Tabs: []*browserTab{{URL: "https://example.com"}}}},
		{"files", "root", files},
		{"database", "version", database},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			p := &Pane{ID: 2, instance: tc.instance}
			tab := &Tab{ID: 1, Focus: p, Root: &Node{Pane: p}}
			a := &App{tabs: []*Tab{tab}}
			saved := a.snapshot().Tabs[0].Root
			if saved.Kind != tc.kind || len(saved.Data) == 0 {
				t.Fatalf("plugin state missing: %+v", saved)
			}
			var data map[string]any
			if err := json.Unmarshal(saved.Data, &data); err != nil {
				t.Fatal(err)
			}
			if _, ok := data[tc.key]; !ok {
				t.Fatalf("plugin state lacks %q: %s", tc.key, saved.Data)
			}
		})
	}
}

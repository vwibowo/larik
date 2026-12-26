package desktop

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	databasepane "larik/internal/desktop/plugins/database"
	database "larik/internal/desktop/plugins/database/data"
)

// databaseControlApp is a window-less App with a Database pane and two
// SQLite connections: "shared" allows agents and "private" does not. It
// returns the App, the pane's ID, and a granted request to copy from.
func databaseControlApp(t *testing.T) (*App, int, controlRequest) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	prefs = defaultSettings()
	path := filepath.Join(dir, "notes.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE notes(id INTEGER PRIMARY KEY, body TEXT); INSERT INTO notes(body) VALUES ('hello'), ('world')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	profiles := map[string]database.ConnectionConfig{
		"shared":  {Driver: "sqlite", Path: path, AgentAccess: true},
		"private": {Driver: "sqlite", Path: path},
	}
	b, _ := json.Marshal(profiles)
	if err := os.WriteFile(databaseStorePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeGrants(map[string]string{"db-agent": tokenDigest("secret")}); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.newTab(dir)
	if err := a.openDatabaseControlled(dir); err != nil {
		t.Fatal(err)
	}
	p := a.tab().Focus
	t.Cleanup(func() { p.databaseState().Close() })
	return a, p.ID, controlRequest{Agent: "db-agent", Token: "secret", Pane: p.ID}
}

// now runs UI work at once, under mu, which background work shares.
func now(mu *sync.Mutex) func(func()) {
	return func(fn func()) { mu.Lock(); defer mu.Unlock(); fn() }
}

func TestControlDatabaseDraftAndResults(t *testing.T) {
	a, id, base := databaseControlApp(t)
	var mu sync.Mutex
	p, _ := a.controlPane(id)
	d := p.databaseState()

	// The pane has no connection yet: results reveal nothing.
	req := base
	req.Op = "database.results"
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "agent access") {
		t.Fatalf("results without a connection: %+v", r)
	}

	// A draft may not pick a connection without agent access.
	req = base
	req.Op, req.SQL, req.Profile = "database.draft", "SELECT body FROM notes", "private"
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "not available") {
		t.Fatalf("draft on private: %+v", r)
	}
	req.Profile = "shared"
	r := a.controlDatabasePane(req, now(&mu))
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if out := r.Data.(databasepane.DraftResult); out.Profile != "shared" || out.Executed || d.Profile != "shared" || d.SQL.Buffer.String() != "SELECT body FROM notes" {
		t.Fatalf("draft: %+v, pane on %q with %q", out, d.Profile, d.SQL.Buffer.String())
	}

	// The user runs it; the agent reads what the pane shows.
	mu.Lock()
	d.QueryLoad.Start()
	mu.Unlock()
	go func() {
		time.Sleep(300 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		d.QueryLoad.Current(d.QueryLoad.Seq)
		v := &d.Results[databasepane.QueryResult]
		v.SQL = d.SQL.Buffer.String()
		v.Result = database.Result{Columns: []string{"body"}, Rows: [][]any{{"hello"}, {"world"}}}
	}()
	req = base
	req.Op, req.Timeout = "database.results", 5
	start := time.Now()
	r = a.controlDatabasePane(req, now(&mu))
	snap, ok := r.Data.(databasepane.ResultSnapshot)
	if r.Error != "" || !ok || snap.Running || snap.TimedOut || len(snap.Rows) != 2 || snap.SQL != "SELECT body FROM notes" || snap.Result != "query" {
		t.Fatalf("results: %+v %+v", r, snap)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("results waited past the query's end")
	}

	// A query that keeps running times the wait out.
	mu.Lock()
	d.QueryLoad.Start()
	mu.Unlock()
	req.Timeout = 1
	if snap := a.controlDatabasePane(req, now(&mu)).Data.(databasepane.ResultSnapshot); !snap.Running || !snap.TimedOut {
		t.Fatalf("running query: %+v", snap)
	}
	req = base
	req.Op, req.SQL = "database.draft", "SELECT 1"
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "running") {
		t.Fatalf("draft over a running query: %+v", r)
	}
	mu.Lock()
	d.QueryLoad.Abandon()
	mu.Unlock()

	// The user switches the pane to a connection agents may not use.
	mu.Lock()
	a.databaseSwitchProfile(p, "private")
	mu.Unlock()
	req = base
	req.Op = "database.results"
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "agent access") || r.Data != nil {
		t.Fatalf("results on private: %+v", r)
	}
	req.Op, req.SQL = "database.draft", "SELECT 2"
	if r := a.controlDatabasePane(req, now(&mu)); r.Error == "" {
		t.Fatal("draft into a private connection's editor")
	}
	req = base
	req.Op, req.Timeout = "database.results", 241
	if r := a.controlDatabasePane(req, now(&mu)); r.Error == "" {
		t.Fatal("unbounded wait accepted")
	}
}

func TestControlDatabaseNeedsDatabasePaneAndGrant(t *testing.T) {
	a, id, base := databaseControlApp(t)
	var mu sync.Mutex
	a.newTab(t.TempDir())
	other := a.tab().Focus
	req := base
	req.Op, req.Pane = "database.results", other.ID
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "not Database") {
		t.Fatalf("empty pane: %+v", r)
	}
	req.Pane, req.Token = id, "wrong"
	if r := a.controlDatabasePane(req, now(&mu)); r.Error == "" {
		t.Fatal("wrong token accepted")
	}
}

// A draft into a pane with no connection connects it to the only
// connection agents may use, and names them when there are several.
func TestControlDatabaseDraftConnectsAnEmptyPane(t *testing.T) {
	a, id, base := databaseControlApp(t)
	var mu sync.Mutex
	p, _ := a.controlPane(id)
	req := base
	req.Op, req.SQL = "database.draft", "SELECT body FROM notes"
	r := a.controlDatabasePane(req, now(&mu))
	if r.Error != "" || p.databaseState().Profile != "shared" || p.databaseState().SQL.Buffer.String() != req.SQL {
		t.Fatalf("draft: %+v, pane on %q", r, p.databaseState().Profile)
	}

	a.newTab(t.TempDir())
	if err := a.openDatabaseControlled(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	second := a.tab().Focus
	defer second.databaseState().Close()
	path := filepath.Join(t.TempDir(), "x.db")
	if err := a.dbStore.Manager().Replace(map[string]database.ConnectionConfig{
		"shared": {Driver: "sqlite", Path: path, AgentAccess: true}, "other": {Driver: "sqlite", Path: path, AgentAccess: true},
	}); err != nil {
		t.Fatal(err)
	}
	req.Pane = second.ID
	if r := a.controlDatabasePane(req, now(&mu)); !strings.Contains(r.Error, "one of other, shared") || second.databaseState().Profile != "" {
		t.Fatalf("several connections: %+v", r)
	}
}

func TestControlOpenDatabaseWithProfile(t *testing.T) {
	a, _, _ := databaseControlApp(t)
	panes := len(a.tab().panes())
	if r := a.controlOpen(controlRequest{Op: "open", Kind: "database", Profile: "private"}); !strings.Contains(r.Error, "not available") || len(a.tab().panes()) != panes {
		t.Fatalf("private: %+v", r)
	}
	if r := a.controlOpen(controlRequest{Op: "open", Kind: "empty", Profile: "shared"}); !strings.Contains(r.Error, "only works with: pane open database") {
		t.Fatalf("empty pane with --profile: %+v", r)
	}
	r := a.controlOpen(controlRequest{Op: "open", Kind: "database", Profile: "shared"})
	if r.Error != "" {
		t.Fatal(r.Error)
	}
	if got := r.Data.(controlledPane).Profile; got != "shared" {
		t.Fatalf("open names %q", got)
	}
	p, err := a.controlPane(r.Data.(controlledPane).ID)
	if err != nil || p.databaseState() == nil || p.databaseState().Profile != "shared" {
		t.Fatalf("opened pane: %v", err)
	}
	p.databaseState().Close()
}

// workspace list names a Database pane's connection only when agents may
// use it.
func TestControlListNamesAgentConnections(t *testing.T) {
	a, id, _ := databaseControlApp(t)
	p, _ := a.controlPane(id)
	profileOf := func() string {
		b, _ := json.Marshal(a.controlList())
		var tabs []struct{ Panes []controlledPane }
		if err := json.Unmarshal(b, &tabs); err != nil {
			t.Fatal(err)
		}
		for _, tab := range tabs {
			for _, info := range tab.Panes {
				if info.ID == id {
					return info.Profile
				}
			}
		}
		t.Fatal("pane missing from the list")
		return ""
	}
	if got := profileOf(); got != "" {
		t.Fatalf("unconnected pane names %q", got)
	}
	a.databaseSwitchProfile(p, "shared")
	if got := profileOf(); got != "shared" {
		t.Fatalf("shared pane names %q", got)
	}
	a.databaseSwitchProfile(p, "private")
	if got := profileOf(); got != "" {
		t.Fatalf("private connection named: %q", got)
	}
}

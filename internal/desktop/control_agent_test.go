package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	database "larik/internal/desktop/plugins/database/data"
)

func TestAgentCredentialAndRevocation(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	if err := SaveAgentToken("other-agent", "secret"); err != nil {
		t.Fatal(err)
	}
	if got, err := AgentToken("other-agent"); err != nil || got != "secret" {
		t.Fatalf("saved credential: %q %v", got, err)
	}
	if info, err := os.Stat(agentTokenPath("other-agent")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("credential permissions: %v %v", info, err)
	}
	if err := writeGrants(map[string]string{"other-agent": tokenDigest("secret")}); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	for _, tc := range []struct {
		token string
		want  string
	}{
		{"secret", ""},
		{"wrong", "missing or revoked"},
		{"", "missing or revoked"},
	} {
		_, err := a.authorizeControl(controlRequest{Agent: "other-agent", Token: tc.token})
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("token %q: %v", tc.token, err)
		}
	}
	if err := revokeGrant("other-agent"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.authorizeControl(controlRequest{Agent: "other-agent", Token: "secret"}); err == nil || !strings.Contains(err.Error(), "revoked") {
		t.Fatalf("revoked token: %v", err)
	}
	if err := RemoveAgentToken("other-agent"); err != nil {
		t.Fatal(err)
	}
	if got, err := AgentToken("other-agent"); err != nil || got != "" {
		t.Fatalf("removed credential: %q %v", got, err)
	}
}

func TestPaneControlChecksGrantBeforePaneID(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	if err := writeGrants(map[string]string{"test-agent": tokenDigest("secret")}); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	request := controlRequest{Op: "pane.read", Agent: "test-agent", Pane: 12345}
	if _, _, err := a.resolvePaneControl(request); err == nil || !strings.Contains(err.Error(), "grant") {
		t.Fatalf("pane lookup leaked before grant check: %v", err)
	}
	request.Token = "secret"
	if _, _, err := a.resolvePaneControl(request); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("authorized pane lookup: %v", err)
	}
	if got := controlLane("files.preview"); got != "worker" {
		t.Fatalf("Files control lane: %q", got)
	}
	if got := controlLane("browser.snapshot"); got != "page" {
		t.Fatalf("Browser control lane: %q", got)
	}
}

func TestControlPaneIDsStayStableAcrossFocus(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	prefs = defaultSettings()
	a := &App{}
	first := a.controlOpen(controlRequest{Op: "open", Kind: "files", Dir: t.TempDir()})
	if first.Error != "" {
		t.Fatal(first.Error)
	}
	p1 := first.Data.(controlledPane)
	second := a.controlOpen(controlRequest{Op: "open", Kind: "empty", Tab: p1.Tab, Dir: t.TempDir()})
	if second.Error != "" {
		t.Fatal(second.Error)
	}
	p2 := second.Data.(controlledPane)
	if p1.ID == p2.ID || p1.Tab != p2.Tab {
		t.Fatalf("pane IDs: %+v %+v", p1, p2)
	}
	if result := a.runControl(controlRequest{Op: "focus", Pane: p1.ID}); result.Error != "" {
		t.Fatal(result.Error)
	}
	if got := a.tab().Focus.ID; got != p1.ID {
		t.Fatalf("focused %d, want %d", got, p1.ID)
	}
	if got, err := a.controlPane(p2.ID); err != nil || got.ID != p2.ID {
		t.Fatalf("other pane moved: %v %v", got, err)
	}
	if result := a.runControl(controlRequest{Op: "close", Pane: p2.ID}); result.Error != "" {
		t.Fatal(result.Error)
	}
	if _, err := a.controlPane(p2.ID); err == nil {
		t.Fatal("closed pane remained addressable")
	}
}

func TestControlFilesRootAndDatabaseBound(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := safeControlFilesPath(root, "escape/secret.txt"); err == nil {
		t.Fatal("symlink escaped Files root")
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := safeControlFilesPath(root, "."); err != nil || got != resolvedRoot {
		t.Fatalf("root: %q %v", got, err)
	}
	for _, tc := range []struct{ in, want int }{{0, database.DefaultRows}, {-1, database.DefaultRows}, {25, 25}, {database.MaxRows + 1, database.DefaultRows}} {
		if got := boundedControlRows(tc.in); got != tc.want {
			t.Errorf("limit %d: got %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestControlProfilesInitializeWithoutPane(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("LARIK_DESKTOP_DIR", dir)
	profile := map[string]database.ConnectionConfig{"smoke": {Driver: "sqlite", Path: filepath.Join(dir, "smoke.db"), AgentAccess: true}}
	b, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(databaseStorePath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	a.ensureDatabaseStore()
	if a.dbStore == nil || len(a.dbStore.Manager().List(true)) != 1 {
		t.Fatal("agent profile listing needs a Database pane")
	}
}

// TestControlOpenOnRemoteMachineUsesItsFolders: the folder of a pane opened
// on another machine is a path there, not one on this computer's disk.
func TestControlOpenOnRemoteMachineUsesItsFolders(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	prefs = defaultSettings()
	box := machine{ID: "manual:box", Name: "box", Target: "box"}
	prefs.Machines = []machine{box}
	a := &App{current: box.ID, hosts: map[string]*hostConn{box.ID: {m: box, state: connReady}}}
	remoteDir := "/home/nobody-larik-test/project"
	for _, kind := range []string{"browser", "empty"} {
		resp := a.controlOpen(controlRequest{Op: "open", Kind: kind, Dir: remoteDir + "/../project/"})
		if resp.Error != "" {
			t.Fatalf("open %s on box: %s", kind, resp.Error)
		}
		if p, err := a.controlPane(resp.Data.(controlledPane).ID); err != nil || p.startDir != remoteDir {
			t.Fatalf("open %s on box: folder %q, %v", kind, p.startDir, err)
		}
	}
	// A relative folder is relative to the focused pane's folder on box,
	// not to where the command ran on this computer.
	resp := a.controlOpen(controlRequest{Op: "open", Kind: "empty", Dir: "sub/../app", Base: t.TempDir()})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	if p, _ := a.controlPane(resp.Data.(controlledPane).ID); p == nil || p.startDir != "/home/nobody-larik-test/project/app" {
		t.Fatalf("relative folder on box: %+v", resp.Data)
	}
}

func TestControlOpenRelativeFolderHere(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	prefs = defaultSettings()
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	resp := a.controlOpen(controlRequest{Op: "open", Kind: "empty", Dir: "app", Base: base})
	if resp.Error != "" {
		t.Fatal(resp.Error)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(base, "app"))
	if p, _ := a.controlPane(resp.Data.(controlledPane).ID); p == nil || p.startDir != want {
		t.Fatalf("relative folder here: %+v, want %s", resp.Data, want)
	}
}

// A grant must reach the agent even when its command was stopped while the
// person decided: Desktop saves the credential where the CLI reads it.
func TestIssueGrantSavesCredential(t *testing.T) {
	t.Setenv("LARIK_DESKTOP_DIR", t.TempDir())
	grants := map[string]string{}
	token, err := issueGrant(grants, "late-agent")
	if err != nil || token == "" {
		t.Fatalf("issue: %q %v", token, err)
	}
	if saved, err := AgentToken("late-agent"); err != nil || saved != token {
		t.Fatalf("saved credential: %q %v", saved, err)
	}
	a := &App{}
	if _, err := a.authorizeControl(controlRequest{Agent: "late-agent", Token: token}); err != nil {
		t.Fatalf("saved credential is not accepted: %v", err)
	}
	if _, err := a.authorizeControl(controlRequest{Agent: "late-agent"}); err == nil || !strings.Contains(err.Error(), "access revoke") {
		t.Fatalf("missing credential should name the revoke command: %v", err)
	}
}

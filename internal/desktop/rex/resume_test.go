package rex

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testToken = "dummy-token-replace-me"

// signed adds the mac a program computes with token to a body.
func signed(body, token string) string {
	sum := sha256.Sum256([]byte(body + ":" + token))
	return body + ":mac=" + hex.EncodeToString(sum[:])
}

func noLast(int) int64 { return 0 }

func TestResumeMacMatchesTheSpecVector(t *testing.T) {
	body := "pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93"
	if got := signed("pid=74877:time=1795543200:clear=1", testToken); got != body {
		t.Fatalf("signed = %q", got)
	}
	r, verdict := parseResume(body, testToken, time.Unix(1795543200, 0), noLast)
	if verdict != resumeAccept || !r.clear || r.pid != 74877 {
		t.Fatalf("verdict %v, report %+v", verdict, r)
	}
}

func TestParseResume(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	at := fmt.Sprint(now.Unix())
	argv := b64("claude") + "," + b64("--resume") + "," + b64("abc 123")
	good := signed("pid=42:time="+at+":argv="+argv+":cwd="+b64("/work/app"), testToken)
	r, verdict := parseResume(good, testToken, now, noLast)
	if verdict != resumeAccept || r.cwd != "/work/app" || strings.Join(r.argv, "|") != "claude|--resume|abc 123" {
		t.Fatalf("good report: %v %+v", verdict, r)
	}
	// Padding is optional, but must be right when present.
	unpadded := strings.TrimRight(b64("ls"), "=")
	if _, v := parseResume(signed("pid=42:time="+at+":argv="+unpadded, testToken), testToken, now, noLast); v != resumeAccept {
		t.Errorf("unpadded argv: %v", v)
	}

	for name, tc := range map[string]struct {
		body string
		want resumeVerdict
	}{
		"wrong token":       {signed("pid=42:time="+at+":argv="+b64("ls"), "another-token-entirely"), resumeIgnore},
		"no mac":            {"pid=42:time=" + at + ":argv=" + b64("ls"), resumeIgnore},
		"mac not last":      {signed("pid=42:time="+at+":argv="+b64("ls"), testToken) + ":x=1", resumeIgnore},
		"old time":          {signed("pid=42:time="+fmt.Sprint(now.Unix()-120)+":argv="+b64("ls"), testToken), resumeIgnore},
		"no time":           {signed("pid=42:argv="+b64("ls"), testToken), resumeIgnore},
		"no pid":            {signed("time="+at+":argv="+b64("ls"), testToken), resumeIgnore},
		"query":             {"?", resumeIgnore},
		"repeated key":      {signed("pid=42:time="+at+":argv="+b64("ls")+":argv="+b64("ls"), testToken), resumeReject},
		"relative program":  {signed("pid=42:time="+at+":argv="+b64("bin/ls"), testToken), resumeReject},
		"dash program":      {signed("pid=42:time="+at+":argv="+b64("-ls"), testToken), resumeReject},
		"relative cwd":      {signed("pid=42:time="+at+":argv="+b64("ls")+":cwd="+b64("work"), testToken), resumeReject},
		"unknown need":      {signed("pid=42:time="+at+":argv="+b64("ls")+":need=env", testToken), resumeReject},
		"argv and clear":    {signed("pid=42:time="+at+":argv="+b64("ls")+":clear=1", testToken), resumeReject},
		"neither":           {signed("pid=42:time="+at, testToken), resumeReject},
		"empty argv":        {signed("pid=42:time="+at+":argv=", testToken), resumeReject},
		"bad base64":        {signed("pid=42:time="+at+":argv=@@", testToken), resumeReject},
		"control character": {signed("pid=42:time="+at+":argv="+b64("ls\n"), testToken), resumeReject},
		"bad padding":       {signed("pid=42:time="+at+":argv=bHM===", testToken), resumeReject},
	} {
		if _, got := parseResume(tc.body, testToken, now, noLast); got != tc.want {
			t.Errorf("%s: verdict %v, want %v", name, got, tc.want)
		}
	}
	// A report older than the owner's last is ignored.
	older := signed("pid=42:time="+fmt.Sprint(now.Unix()-5)+":argv="+b64("ls"), testToken)
	if _, v := parseResume(older, testToken, now, func(int) int64 { return now.Unix() }); v != resumeIgnore {
		t.Errorf("older report: %v", v)
	}
	// Known needs are fine.
	if _, v := parseResume(signed("pid=42:time="+at+":argv="+b64("ls")+":need=cwd,argv", testToken), testToken, now, noLast); v != resumeAccept {
		t.Errorf("known need: %v", v)
	}
}

func TestResumeStoreKeepsTakesAndForgets(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	at := fmt.Sprint(now.Unix())
	alive := map[int]bool{7: true, 8: true}
	st := loadResumeStore(dir)
	st.alive = func(pid int) bool { return alive[pid] }

	st.report("s1", "tok-one", signed("pid=7:time="+at+":argv="+b64("vim")+":cwd="+b64("/work"), "tok-one"), now)
	st.report("s1", "tok-one", signed("pid=8:time="+at+":argv="+b64("less"), "tok-one"), now)
	st.report("s2", "tok-two", signed("pid=9:time="+at+":argv="+b64("top"), "tok-one"), now) // the wrong session's token
	if !st.has("s1") || st.has("s2") {
		t.Fatalf("has s1=%v s2=%v", st.has("s1"), st.has("s2"))
	}
	info, err := os.Stat(filepath.Join(dir, resumeFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("saved file: %v %v", info, err)
	}

	// An owner gone past the grace loses its record; within it, not.
	alive[8] = false
	st.prune(now)
	st.prune(now.Add(time.Second))
	if len(st.live["s1"]) != 2 {
		t.Fatal("dropped a record within the grace")
	}
	st.prune(now.Add(resumeOwnerGrace + time.Second))
	if len(st.live["s1"]) != 1 {
		t.Fatalf("records = %+v", st.live["s1"])
	}

	// The next server finds the record saved, and takes it once.
	next := loadResumeStore(dir)
	rec, ok := next.take("s1")
	if !ok || rec.PID != 7 || rec.Cwd != "/work" || rec.Argv[0] != "vim" {
		t.Fatalf("take = %+v, %v", rec, ok)
	}
	if _, ok := next.take("s1"); ok {
		t.Fatal("took the same record twice")
	}
	if _, ok := loadResumeStore(dir).take("s1"); ok {
		t.Fatal("a taken record was still saved")
	}

	// Clearing, closing the pane, and ending all sessions forget.
	st.report("s3", "tok-three", signed("pid=10:time="+at+":argv="+b64("htop"), "tok-three"), now)
	st.report("s3", "tok-three", signed("pid=10:time="+at+":clear=1", "tok-three"), now)
	if st.has("s3") {
		t.Fatal("clear kept the record")
	}
	st.report("s4", "tok-four", signed("pid=11:time="+at+":argv="+b64("htop"), "tok-four"), now)
	st.forget("s4")
	if st.has("s4") {
		t.Fatal("forget kept the record")
	}
	st.forgetAll()
	if _, err := os.Stat(filepath.Join(dir, resumeFile)); !os.IsNotExist(err) {
		t.Fatalf("forgetAll left the file: %v", err)
	}
}

func TestStatusOSCFindsResumeReports(t *testing.T) {
	var s statusOSC
	if got := s.scan([]byte("x\x1b]7577;pid=1:ti")); len(got) != 0 {
		t.Fatalf("early event: %q", got)
	}
	got := s.scan([]byte("me=2:clear=1:mac=ab\x1b\\"))
	if len(got) != 1 || got[0].kind != 'K' || got[0].payload != "pid=1:time=2:clear=1:mac=ab" {
		t.Fatalf("events %+v", got)
	}
}

func TestSessionEnvGivesItsOwnToken(t *testing.T) {
	env := sessionEnv("t", []string{ResumeTokenEnv + "=inherited", "A=1"}, "own-token")
	var tokens []string
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, ResumeTokenEnv+"="); ok {
			tokens = append(tokens, v)
		}
	}
	if len(tokens) != 1 || tokens[0] != "own-token" {
		t.Fatalf("tokens = %q", tokens)
	}
	if newResumeToken() == newResumeToken() || len(newResumeToken()) != 32 {
		t.Fatal("tokens must be random, 32 characters")
	}
}

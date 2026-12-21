package termproto

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"
	"time"
)

const token = "dummy-token-replace-me"

func TestResumeClearMatchesTheSpecTestVector(t *testing.T) {
	got := ResumeClear(token, 74877, time.Unix(1795543200, 0))
	want := "\x1b]7577;pid=74877:time=1795543200:clear=1:mac=c30603369f98fef581a4098be889175b0c74f0641e49f8b25f4326cb38f97c93\x1b\\"
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestResumeEncodesArgvAndCwdAndEndsWithMac(t *testing.T) {
	got, err := Resume(token, 90412, time.Unix(1795543200, 0), []string{"/usr/local/bin/larik-rook", "-r", "a b;$(x)"}, "/home/user/src")
	if err != nil {
		t.Fatal(err)
	}
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	body := "pid=90412:time=1795543200:argv=" + b64("/usr/local/bin/larik-rook") + "," + b64("-r") + "," + b64("a b;$(x)") +
		":cwd=" + b64("/home/user/src")
	if want := sign(token, body); got != want || !strings.HasPrefix(got, "\x1b]7577;"+body+":mac=") {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

func TestResumeRefusesWhatTheProtocolCannotCarry(t *testing.T) {
	now := time.Now()
	for _, argv := range [][]string{nil, {"./run.sh"}, {"bin/x"}, {"-x"}, {""}, {"/bin/x", "two\nlines"}} {
		if _, err := Resume(token, 1, now, argv, ""); err == nil {
			t.Errorf("argv %q was accepted", argv)
		}
	}
	if _, err := Resume(token, 1, now, []string{"nvim"}, "project"); err == nil {
		t.Error("a relative cwd was accepted")
	}
	if _, err := Resume(token, 1, now, []string{"nvim", ""}, ""); err != nil {
		t.Errorf("a bare name with an empty argument: %v", err)
	}
}

func TestTakeTokenRemovesItFromTheEnvironment(t *testing.T) {
	t.Setenv(TokenEnv, "abcdefghijklmnopqrstuv_-12")
	if got := TakeToken(); got != "abcdefghijklmnopqrstuv_-12" {
		t.Fatalf("token %q", got)
	}
	if _, ok := os.LookupEnv(TokenEnv); ok {
		t.Fatal("token still in the environment")
	}
	for _, bad := range []string{"short", "has space in it 1234567890", strings.Repeat("a", 65)} {
		t.Setenv(TokenEnv, bad)
		if got := TakeToken(); got != "" {
			t.Errorf("%q taken as a token", bad)
		}
	}
}

func TestStatusSeq(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	p := 40
	cases := []struct {
		s    Status
		want string
	}{
		{Status{State: Idle, App: "larik-rook"}, "state=idle:app=larik-rook"},
		{Status{State: Working, App: "x", Msg: "Installing updates", Progress: &p}, "state=working:progress=40:app=x:msg=" + b64("Installing updates")},
		{Status{State: Blocked, Kind: KindPermission, App: "x", Msg: "wants\nto\trun"}, "state=blocked:kind=permission:app=x:msg=" + b64("wants to run")},
		{Status{State: Done, Kind: KindPermission, Progress: &p, App: "x"}, "state=done:app=x"}, // kind and progress only where they mean something
		{Status{State: Clear, ID: "us-east", App: "x", Msg: "gone"}, "state=clear:id=us-east"},
	}
	for _, c := range cases {
		if got := c.s.Seq(); got != "\x1b]7501;"+c.want+"\x1b\\" {
			t.Errorf("%+v: got %q, want %q", c.s, got, c.want)
		}
	}
}

func TestTextIsOneLineWithinTheLimit(t *testing.T) {
	if got := Text("a\x00b\u0085c\x7fd  \n e", 100); got != "a b c d e" {
		t.Fatalf("got %q", got)
	}
	long := strings.Repeat("é", 2000) // 4000 bytes
	got := Text(long, maxMsg)
	if len(got) > maxMsg || !strings.HasSuffix(got, "…") || !strings.HasPrefix(got, "éé") {
		t.Fatalf("len %d, suffix %q", len(got), got[len(got)-6:])
	}
}

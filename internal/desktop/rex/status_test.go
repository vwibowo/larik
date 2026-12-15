package rex

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"larik/internal/status"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestParseStatus(t *testing.T) {
	now := time.Unix(100, 0)
	rec, clear, ok := ParseStatus("id=larik:app=larik:state=blocked:kind=permission:title="+b64("fix bug")+":msg="+b64("needs your\npermission"), now)
	if !ok || clear {
		t.Fatalf("ok=%v clear=%v", ok, clear)
	}
	want := ProgramStatus{ID: "larik", App: "larik", State: status.Blocked, Kind: status.Permission, Title: "fix bug", Msg: "needs your permission", Updated: now}
	if rec != want {
		t.Errorf("got %+v, want %+v", rec, want)
	}

	if rec, _, ok := ParseStatus("state=working:kind=permission", now); !ok || rec.ID != defaultStatusID || rec.Kind != "" {
		t.Errorf("default id and kind only when blocked: %+v %v", rec, ok)
	}
	if _, clear, ok := ParseStatus("id=x:state=clear", now); !ok || !clear {
		t.Error("state=clear should clear")
	}
	for _, bad := range []string{"", "id=x", "state=sleeping", "state", "msg=" + b64("x")} {
		if _, _, ok := ParseStatus(bad, now); ok {
			t.Errorf("%q should be ignored", bad)
		}
	}
	if rec, _, _ := ParseStatus("state=done:msg=!!notbase64!!", now); rec.Msg != "" {
		t.Errorf("undecodable msg = %q", rec.Msg)
	}
	long := strings.Repeat("é", 2000)
	rec, _, _ = ParseStatus("state=done:msg="+b64(long)+":title="+b64(long), now)
	if len(rec.Msg) > maxStatusMsg || len(rec.Title) > maxStatusTitle || !strings.HasSuffix(rec.Msg, "é") {
		t.Errorf("limits: msg %d title %d", len(rec.Msg), len(rec.Title))
	}
}

func TestStatusBook(t *testing.T) {
	var b statusBook
	t0 := time.Unix(10, 0)
	b.apply("id=a:state=working", t0)
	b.apply("id=b:state=done", t0.Add(time.Second))
	b.apply("id=a:state=blocked:kind=question", t0.Add(2*time.Second))
	got := b.list(true)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" || got[1].State != status.Blocked {
		t.Fatalf("list = %+v", got)
	}
	if got := b.list(false); len(got) != 1 || got[0].ID != "b" {
		t.Errorf("without live = %+v", got)
	}
	b.dropLive()
	if got := b.list(true); len(got) != 1 || got[0].State != status.Done {
		t.Errorf("after the prompt = %+v", got)
	}
	b.apply("id=b:state=clear", t0)
	if len(b.list(true)) != 0 {
		t.Error("clear did not remove")
	}
	b.apply("id=c:state=error", t0)
	b.reset()
	if len(b.list(true)) != 0 {
		t.Error("reset did not remove")
	}
	for i := 0; i < maxStatusRecords+5; i++ {
		b.apply("id="+strings.Repeat("x", i+1)+":state=working", t0)
	}
	if n := len(b.list(true)); n != maxStatusRecords {
		t.Errorf("kept %d records, want %d", n, maxStatusRecords)
	}
}

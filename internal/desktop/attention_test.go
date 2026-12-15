package desktop

import (
	"encoding/base64"
	"testing"
	"time"

	"larik/internal/desktop/rex"
	ps "larik/internal/status"
)

type shown struct{ title, body string }

// attentionApp has two tabs of one terminal pane each, the first in front
// and in a focused window, and records the notifications Desktop shows.
func attentionApp(t *testing.T) (a *App, front, back *Pane, notes *[]shown) {
	t.Helper()
	old := prefs
	t.Cleanup(func() { prefs = old })
	prefs = defaultSettings()
	var got []shown
	oldShow := showNotification
	showNotification = func(title, body string) { got = append(got, shown{title, body}) }
	t.Cleanup(func() { showNotification = oldShow })

	front, back = &Pane{ID: 1, SID: "s1"}, &Pane{ID: 2, SID: "s2"}
	t1 := &Tab{ID: 1, Root: &Node{ID: 10, Pane: front}, Focus: front}
	t2 := &Tab{ID: 2, Root: &Node{ID: 11, Pane: back}, Focus: back}
	front.Tab, front.Node = t1, t1.Root
	back.Tab, back.Node = t2, t2.Root
	back.info = rex.SessionInfo{Program: "claude", Dir: "/work/app"}
	return &App{tabs: []*Tab{t1, t2}, focusedWin: true}, front, back, &got
}

func rec(id string, state ps.State, msg string, at int) rex.ProgramStatus {
	return rex.ProgramStatus{ID: id, App: "larik", State: state, Kind: map[bool]ps.Kind{true: ps.Permission}[state == ps.Blocked], Msg: msg, Updated: time.Unix(int64(at), 0)}
}

func TestUrgentStatusPicksWhatNeedsYouFirst(t *testing.T) {
	got, ok := urgentStatus([]rex.ProgramStatus{rec("a", ps.Done, "", 3), rec("b", ps.Working, "", 4), rec("c", ps.Blocked, "old", 1), rec("d", ps.Blocked, "new", 2), rec("e", ps.Error, "", 9)})
	if !ok || got.ID != "d" {
		t.Fatalf("got %+v", got)
	}
	if _, ok := urgentStatus(nil); ok {
		t.Fatal("no records, yet a status")
	}
	if got, _ := urgentStatus([]rex.ProgramStatus{rec("a", ps.Done, "", 1), rec("b", ps.Error, "", 0)}); got.State != ps.Error {
		t.Errorf("a failure outranks a result: %+v", got)
	}
}

func TestBlockedPaneOutOfSightNeedsYou(t *testing.T) {
	a, front, back, notes := attentionApp(t)
	a.setStatuses(back, nil) // what was there at the start
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "needs your permission to use bash", 5)})

	if !back.attention || !back.blocked() || !a.needsYou(back) || a.needsYou(front) {
		t.Fatalf("attention=%v blocked=%v needsYou=%v/%v", back.attention, back.blocked(), a.needsYou(back), a.needsYou(front))
	}
	if n := a.attentionCount(); n != 1 {
		t.Errorf("count = %d, want 1", n)
	}
	if n := a.tabAttention(back.Tab); n != 1 {
		t.Errorf("tab count = %d", n)
	}
	if got := a.paneBorder(&darkColors, back.Tab, back); got != darkColors.attention {
		t.Errorf("a waiting pane's border = %#v, want the attention ring", got)
	}
	if _, detail := back.label(); detail != "needs your permission to use bash" {
		t.Errorf("detail = %q", detail)
	}
	if a.statusOf(nil, back) != statusBlocked {
		t.Error("statusOf should say blocked")
	}
	if len(*notes) != 0 {
		t.Errorf("window in front: notified %v", *notes)
	}
}

func TestStatusAlreadyThereAtStartIsNotNews(t *testing.T) {
	a, _, back, notes := attentionApp(t)
	a.focusedWin = false
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "x", 1)})
	if back.attention || len(*notes) != 0 {
		t.Errorf("attention=%v notes=%v", back.attention, *notes)
	}
	if !back.blocked() {
		t.Error("it still waits, and shows it")
	}
}

func TestBlockedPaneInViewRingsButIsNotUnread(t *testing.T) {
	a, front, _, _ := attentionApp(t)
	a.setStatuses(front, nil)
	a.setStatuses(front, []rex.ProgramStatus{rec("larik", ps.Blocked, "has a question for you", 5)})
	if front.attention || a.needsYou(front) || a.attentionCount() != 0 {
		t.Errorf("in view: attention=%v needsYou=%v count=%d", front.attention, a.needsYou(front), a.attentionCount())
	}
	if !front.blocked() || a.paneBorder(&darkColors, front.Tab, front) != darkColors.attention {
		t.Error("it still waits, and the ring says so")
	}
	a.focusedWin = false
	if !a.needsYou(front) {
		t.Error("the window went to the background: the waiting pane needs you")
	}
}

func TestNotificationSettings(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		focused bool
		want    int
	}{
		{"default, window in front", agentNotifyInactive, true, 0},
		{"default, window behind", agentNotifyInactive, false, 1},
		{"always, window in front but pane out of sight", agentNotifyAlways, true, 1},
		{"off", agentNotifyOff, false, 0},
	}
	for _, c := range cases {
		a, _, back, notes := attentionApp(t)
		prefs.AgentNotify, a.focusedWin = c.mode, c.focused
		a.setStatuses(back, nil)
		a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "needs your permission to use bash", 2)})
		if len(*notes) != c.want {
			t.Errorf("%s: %d notifications, want %d", c.name, len(*notes), c.want)
			continue
		}
		if c.want == 1 {
			n := (*notes)[0]
			if n.title != "Larik needs you" || n.body != "needs your permission to use bash · /work/app" {
				t.Errorf("%s: notification %+v", c.name, n)
			}
		}
	}
}

func TestFinishedNotifiesUnlessYouJustTyped(t *testing.T) {
	a, _, back, notes := attentionApp(t)
	a.focusedWin = false
	a.setStatuses(back, nil)
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Working, "", 1)})
	back.info.LastInput = time.Now().Add(-time.Minute)
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Done, "", 2)})
	if !back.attention || len(*notes) != 1 || (*notes)[0].title != "Larik finished" {
		t.Fatalf("attention=%v notes=%v", back.attention, *notes)
	}
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Working, "", 3)})
	back.info.LastInput = time.Now()
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Done, "again", 4)})
	if len(*notes) != 1 {
		t.Errorf("finished a moment after the user typed: %v", *notes)
	}
}

func TestSameStatusSaidAgainIsQuiet(t *testing.T) {
	a, _, back, notes := attentionApp(t)
	a.focusedWin = false
	a.setStatuses(back, nil)
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "x", 1)})
	back.attention = false
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "x", 2)}) // only the time moved
	if back.attention || len(*notes) != 1 {
		t.Errorf("attention=%v notes=%d", back.attention, len(*notes))
	}
	a.setStatuses(back, []rex.ProgramStatus{rec("larik", ps.Blocked, "another question", 3)})
	if !back.attention || len(*notes) != 2 {
		t.Errorf("a new request: attention=%v notes=%d", back.attention, len(*notes))
	}
}

func TestJumpToLatestUnread(t *testing.T) {
	a, front, back, _ := attentionApp(t)
	third := &Pane{ID: 3}
	t3 := &Tab{ID: 3, Root: &Node{ID: 12, Pane: third}, Focus: third}
	third.Tab, third.Node = t3, t3.Root
	a.tabs = append(a.tabs, t3)

	a.jumpToLatestUnread()
	if a.active != 0 {
		t.Fatal("nothing needs you: stay")
	}
	third.attention, third.attentionAt = true, time.Unix(50, 0)
	back.attention, back.attentionAt = true, time.Unix(40, 0)
	if _, p := a.latestUnread(); p != third {
		t.Fatalf("latest unread = %v, want the newest", p)
	}
	back.statuses = []rex.ProgramStatus{rec("larik", ps.Blocked, "x", 1)}
	if _, p := a.latestUnread(); p != back {
		t.Fatalf("a waiting pane comes first, got %v", p)
	}
	a.jumpToLatestUnread()
	if a.active != 1 || back.Tab.Focus != back || back.attention {
		t.Errorf("active=%d focus=%v attention=%v", a.active, back.Tab.Focus == back, back.attention)
	}
	_ = front
}

func TestStatusFromThePanesOwnTerminal(t *testing.T) {
	a, _, back, _ := attentionApp(t)
	a.setStatuses(back, nil)
	payload := "id=x:app=codex:state=blocked:kind=permission:msg=" + base64.StdEncoding.EncodeToString([]byte("approve edit"))
	a.localStatusPayload(back, payload)
	if !back.blocked() || back.waitingText() != "approve edit" || !back.attention {
		t.Fatalf("statuses=%+v attention=%v", back.statuses, back.attention)
	}
	a.localStatusEnd(back, false) // the shell is back
	if back.blocked() || len(back.statuses) != 0 {
		t.Errorf("a prompt ends what a program was doing: %+v", back.statuses)
	}
	back.info.StatusTracked = true
	a.localStatusPayload(back, "id=y:state=blocked")
	if back.blocked() {
		t.Error("a server that tracks records is the source, not the terminal")
	}
}

func TestControlListShowsStatus(t *testing.T) {
	_, _, back, _ := attentionApp(t)
	back.statuses = []rex.ProgramStatus{rec("larik", ps.Blocked, "has a question for you", 1)}
	info := paneInfo(back)
	if info.Status == nil || info.Status.State != "blocked" || info.Status.Kind != "permission" || info.Status.Msg == "" || !info.Attention {
		t.Errorf("paneInfo = %+v %+v", info, info.Status)
	}
	back.statuses, back.attention = nil, false
	if info := paneInfo(back); info.Status != nil || info.Attention {
		t.Errorf("quiet pane = %+v", info)
	}
}

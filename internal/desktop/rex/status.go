package rex

import (
	"encoding/base64"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"larik/internal/status"
)

// ProgramStatus is one OSC 7501 record a program in a session reported: what
// it is doing, and for a blocked one what it waits for.
type ProgramStatus struct {
	// ID names the record, so one terminal can carry several programs'
	// statuses; App is the program's own name for itself.
	ID      string       `json:"id"`
	App     string       `json:"app,omitempty"`
	State   status.State `json:"state"`
	Kind    status.Kind  `json:"kind,omitempty"`
	Title   string       `json:"title,omitempty"`
	Msg     string       `json:"msg,omitempty"`
	Updated time.Time    `json:"updated"`
}

// Limits of OSC 7501 on a decoded title and message, and on how many
// records a session keeps, so a program can't grow the book without bound.
const (
	maxStatusTitle   = 192
	maxStatusMsg     = 2048
	maxStatusRecords = 16
)

// defaultStatusID names the record of a program that sent no id.
const defaultStatusID = "default"

// ParseStatus reads the payload of an OSC 7501 sequence: fields joined by
// colons, each key=value, with title and msg in base64. clear is true for
// state=clear, which removes the record. ok is false for a payload that
// names no state or an unknown one, which a terminal ignores.
func ParseStatus(payload string, now time.Time) (rec ProgramStatus, clear, ok bool) {
	rec = ProgramStatus{ID: defaultStatusID, Updated: now}
	state := ""
	for _, field := range strings.Split(payload, ":") {
		key, value, found := strings.Cut(field, "=")
		if !found {
			continue
		}
		switch key {
		case "id":
			if value != "" && len(value) <= 64 {
				rec.ID = value
			}
		case "app":
			if len(value) <= 64 {
				rec.App = value
			}
		case "state":
			state = value
		case "kind":
			rec.Kind = status.Kind(value)
		case "title":
			rec.Title = decodeStatusText(value, maxStatusTitle)
		case "msg":
			rec.Msg = decodeStatusText(value, maxStatusMsg)
		}
	}
	switch status.State(state) {
	case status.Idle, status.Working, status.Done, status.Blocked, status.Error:
		rec.State = status.State(state)
	case "clear":
		return rec, true, true
	default:
		return rec, false, false
	}
	switch rec.Kind {
	case status.Permission, status.Question, status.Auth:
	default:
		rec.Kind = "" // only a blocked program waits for something named
	}
	if rec.State != status.Blocked {
		rec.Kind = ""
	}
	return rec, false, true
}

// decodeStatusText is a base64 field of OSC 7501 as one line of text, cut
// to max bytes on a rune boundary. A field that doesn't decode is empty.
func decodeStatusText(value string, max int) string {
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil || !utf8.Valid(raw) {
		return ""
	}
	s := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, string(raw))), " ")
	if len(s) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		s = s[:cut]
	}
	return s
}

// statusBook is the OSC 7501 records of one session. It has its own lock
// because the emulator calls into it while the session's lock is held.
type statusBook struct {
	mu   sync.Mutex
	recs map[string]ProgramStatus
}

// apply takes the payload of an OSC 7501 sequence.
func (b *statusBook) apply(payload string, now time.Time) {
	rec, clear, ok := ParseStatus(payload, now)
	if !ok {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if clear {
		delete(b.recs, rec.ID)
		return
	}
	if b.recs == nil {
		b.recs = map[string]ProgramStatus{}
	}
	if _, known := b.recs[rec.ID]; !known && len(b.recs) >= maxStatusRecords {
		return
	}
	b.recs[rec.ID] = rec
}

// dropLive forgets the records that only mean something while their program
// runs, working and blocked, as OSC 7501 asks of a terminal when the shell
// comes back to its prompt or the program ends. Done and error stay.
func (b *statusBook) dropLive() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, rec := range b.recs {
		if rec.State.Live() {
			delete(b.recs, id)
		}
	}
}

// reset forgets every record, as a full terminal reset does.
func (b *statusBook) reset() {
	b.mu.Lock()
	b.recs = nil
	b.mu.Unlock()
}

// list is the records, oldest first so a caller sees them in the order they
// were reported. live false leaves out working and blocked ones.
func (b *statusBook) list(live bool) []ProgramStatus {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []ProgramStatus
	for _, rec := range b.recs {
		if live || !rec.State.Live() {
			out = append(out, rec)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.Before(out[j].Updated)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

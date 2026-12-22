package status

import "testing"

func TestLive(t *testing.T) {
	for s, want := range map[State]bool{Idle: false, Working: true, Done: false, Blocked: true, Error: false} {
		if s.Live() != want {
			t.Errorf("%s.Live() = %v", s, !want)
		}
	}
}

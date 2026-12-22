package agent

import (
	"larik-rook/internal/session"
	"testing"
)

func TestRebindResetsSessionSpecificCompactionAndPendingState(t *testing.T) {
	a, _ := newAgent(t, &fake{})
	a.failedCompactSize, a.failedCompactTurn = 100000, 12
	a.Steer("old queued prompt")
	a.Note("old pending note")
	a.notes = []string{"old notice"}
	next, err := session.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.Rebind(next, "new system prompt", nil)
	if a.failedCompactSize != 0 || a.failedCompactTurn != 0 || len(a.pending) != 0 || len(a.pendingNotes) != 0 || len(a.notes) != 0 {
		t.Fatal("session-specific state survived rebinding")
	}
}

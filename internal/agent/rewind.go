package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"larik-rook/internal/compaction"
	"larik-rook/internal/provider"
	"larik-rook/internal/snapshots"
)

func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

// Turn is a message from the person that the conversation can be taken back to.
type Turn struct {
	Item   int    // index of its transcript item
	Text   string // what was written
	Commit string // the files-before checkpoint of the turn it started; empty when there is none to restore
}

// checkpoints is what rewinding needs from the snapshot store.
type checkpoints interface {
	Entries() []snapshots.Entry
	UndoFrom(commit string) (*snapshots.Result, error)
}

// Turns lists the person's messages in the transcript, oldest first. The transcript is the model's to edit and
// compaction replaces its start, so this reads what is there now rather than keeping a list.
func (a *Agent) Turns() []Turn {
	var out []Turn
	for i, it := range a.Sess.Items {
		role, text := a.Prov.Text(it)
		if role != "user" || strings.TrimSpace(text) == "" || strings.HasPrefix(text, provider.SummaryPrefix) ||
			(a.Sess.Info.ContextSum != "" && sum(text) == a.Sess.Info.ContextSum) {
			continue
		}
		out = append(out, Turn{Item: i, Text: text})
	}
	cp, ok := a.Snap.(checkpoints)
	if !ok {
		return out
	}
	// A turn's checkpoint is labelled with its message. Match from the newest, since the oldest turns may have been
	// compacted away or edited out of the transcript.
	byLabel := map[string][]snapshots.Entry{}
	for _, e := range cp.Entries() {
		byLabel[e.Label] = append(byLabel[e.Label], e)
	}
	for i := len(out) - 1; i >= 0; i-- {
		label := out[i].Text
		if len(label) > 200 {
			label = label[:200]
		}
		list := byLabel[label]
		if len(list) == 0 {
			continue
		}
		e := list[len(list)-1]
		byLabel[label] = list[:len(list)-1]
		if e.End != "" && !e.Undone {
			out[i].Commit = e.Commit
		}
	}
	return out
}

// Rewind takes the conversation back to just before t, as if it had not been sent. With files, the file changes of
// that turn and every later one are undone too (around any edits the person made since). The model is told what it
// cannot see for itself.
func (a *Agent) Rewind(t Turn, files bool) (*snapshots.Result, error) {
	if a.delegating() {
		return nil, fmt.Errorf("rewind is %w", ErrDelegated)
	}
	if t.Item < 0 || t.Item >= len(a.Sess.Items) {
		return nil, errors.New("that message is no longer in the transcript")
	}
	var res *snapshots.Result
	if files && t.Commit != "" {
		cp, ok := a.Snap.(checkpoints)
		if !ok {
			return nil, errors.New("files cannot be restored here")
		}
		var err error
		if res, err = cp.UndoFrom(t.Commit); err != nil {
			return res, err
		}
	}
	a.Sess.Items = append([]provider.Item(nil), a.Sess.Items[:t.Item]...)
	a.Sess.Meta.LastContext = compaction.Estimate(a.Sess.Items)
	a.Sess.Meta.ContextSource, a.Sess.Meta.ContextTurn = "estimated", a.Sess.Meta.Turn
	if err := a.Sess.Save(); err != nil {
		return res, err
	}
	_ = a.Sess.MarkGood()
	a.mu.Lock()
	a.pending, a.pendingNotes = nil, nil
	a.mu.Unlock()
	switch {
	case res == nil && files:
		// asked for files but there was nothing to restore: no note needed
	case res == nil:
		a.Note("[harness] the person took the conversation back to before “" + clip(t.Text, 60) + "”. Files are as " +
			"the removed turns left them, so they may differ from what you remember.")
	case len(res.Conflicts)+len(res.Kept) > 0:
		a.Note(fmt.Sprintf("[harness] the person took the conversation and files back to before “%s”. Files "+
			"they changed afterwards were left as they are: %s", clip(t.Text, 60),
			strings.Join(append(append([]string(nil), res.Conflicts...), res.Kept...), ", ")))
	}
	return res, nil
}

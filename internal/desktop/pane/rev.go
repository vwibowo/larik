package pane

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Rev is the Desktop's revision: a counter that changes whenever the host's
// or a plugin's plain Go state changes. Desktop keeps its state in plain
// fields, written by handlers, page callbacks and goroutines (through the
// window's thread), so views follow it by tracking the revision in their
// bindings: Live, Bool and Attr make bindings that run again on each Bump,
// and change their element only when what they return changed.
type Rev struct{ sig *ui.Signal[uint64] }

// NewRev makes a revision. It may be made outside a view, as the model's.
func NewRev() *Rev { return &Rev{sig: ui.NewSignal[uint64](0)} }

// Track makes what is running (a binding, memo, effect or Dynamic) follow
// the revision.
func (r *Rev) Track() {
	if r != nil {
		r.sig.Get()
	}
}

// Get returns the revision, followed where Track would be.
func (r *Rev) Get() uint64 {
	if r == nil {
		return 0
	}
	return r.sig.Get()
}

// Bump changes the revision. It runs on the window's thread: in a handler,
// a Watch's apply, or a function posted with Post or Window.Update.
func (r *Rev) Bump() {
	if r != nil {
		r.sig.Update(func(n uint64) uint64 { return n + 1 })
	}
}

// Live is a binding of f's value that follows the revision.
func Live[T any](r *Rev, f func() T) func() T {
	return func() T {
		r.Track()
		return f()
	}
}

// Bool is Live for a condition, as ui.Show and Disabled take.
func Bool(r *Rev, f func() bool) func() bool { return Live(r, f) }

// Attr is a style that follows the revision: f runs again on each Bump and
// the element takes the attributes it returns.
func Attr(r *Rev, f func() s.Attr) s.Attr {
	return s.Dynamic(func() s.Attr {
		r.Track()
		return f()
	})
}

// When is the style on while cond holds, following the revision.
func When(r *Rev, cond func() bool, on s.Attr) s.Attr {
	return Attr(r, func() s.Attr {
		if cond() {
			return on
		}
		return s.Attr{}
	})
}

// Field is a signal mirroring a plain field both ways, for a widget that
// edits a value of Desktop's plain state (ui.TextInput, ui.Select,
// ui.Switch): the signal follows the field as the revision changes, and an
// edit writes the field with set and bumps the revision. Call it while a
// view is made; it goes with the component.
//
// The edit is written as the widget sets the signal, before the widget's
// OnChange runs, so that a handler saving the field saves the new value:
// a Watch would run only once the event's batch is done. Signal.Set asks
// equal of the old and the new value as it is set.
func Field[T comparable](r *Rev, get func() T, set func(T)) *ui.Signal[T] {
	sig := ui.NewSignalFunc(get(), func(old, v T) bool {
		if old == v {
			return true
		}
		if get() != v {
			set(v)
			r.Bump()
		}
		return false
	})
	ui.Watch(Live(r, get), func(v, _ T) { sig.Set(v) })
	return sig
}

// Float is Field for a float32 field shown by a widget of float64, as
// ui.Slider.
func Float(r *Rev, field *float32) *ui.Signal[float64] {
	return Field(r, func() float64 { return float64(*field) }, func(v float64) { *field = float32(v) })
}

// Ptr is Field for a field reached by its pointer.
func Ptr[T comparable](r *Rev, field *T) *ui.Signal[T] {
	return Field(r, func() T { return *field }, func(v T) { *field = v })
}

// Modal shows a dialog while key returns other than nil, as the host's
// state says (a pending edit, a conflict), and makes its content with fn
// each time it opens. key follows the revision; a new key while the dialog
// shows opens it anew. When the user dismisses the dialog (Escape, a click
// outside), dismiss runs, for the host to drop its state.
func Modal(r *Rev, key func() any, dismiss func(), fn func(panel ui.Element)) {
	open := ui.NewSignal[any](nil)
	ui.Watch(Live(r, key), func(k, _ any) { open.Set(k) })
	ui.Watch(open.Get, func(k, prev any) {
		if k == nil && prev != nil && key() != nil {
			if dismiss != nil {
				dismiss()
			}
			r.Bump()
		}
	})
	c := ui.Current()
	ui.DialogFor(open, func(_ any, panel ui.Element) {
		// The window's root does not see what goes to a dialog: what the
		// user does in it bumps the revision, after the event.
		panel.ObserveInput(func(ui.InputEvent) { c.Post(r.Bump) })
		fn(panel)
	})
}

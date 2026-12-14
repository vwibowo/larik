package agent

import (
	"larik/internal/permission"
	"time"
)

// SetMode is the user-driven transition. Tightening cancels in-flight work
// before the new mode becomes visible, while preserving the task event stream.
func (a *Agent) SetMode(mode permission.Mode) {
	if mode == permission.ModePlan || mode == permission.ModeChat {
		a.mu.Lock()
		cancel := a.turnCancel
		h := a.bg
		a.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if h != nil {
			h.mu.Lock()
			var done []chan struct{}
			for _, t := range h.tasks {
				if t.Status == BgRunning {
					t.Status = BgStopped
					t.delivered = true
					t.cancel()
					done = append(done, t.done)
				}
			}
			h.mu.Unlock()
			deadline := time.NewTimer(3 * time.Second)
			defer deadline.Stop()
			for _, d := range done {
				select {
				case <-d:
				case <-deadline.C:
					goto stopped
				}
			}
		}
	}
stopped:
	if a.opts.Perms != nil {
		a.opts.Perms.SetMode(mode)
		a.AddNote("The user selected " + string(mode) + " mode. Apply its runtime permissions.")
	}
}

package main

import (
	"os"

	"larik-rook/internal/agent"
	"larik-rook/internal/provider"
	"larik-rook/internal/session"
	"larik-rook/internal/snapshots"
)

// freshSession creates a separate, empty conversation without rebuilding the
// provider or reverting runtime model/mode/settings. The old session is left
// untouched and remains resumable. Call only between tasks.
func freshSession(home string, a *agent.Agent, render func(string) string, firstContext func() string) (_ *snapshots.Snapshots, err error) {
	dir, err := session.NewDir(home)
	if err != nil {
		return nil, err
	}
	next, err := session.Open(dir)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err = next.Lock(); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			next.Unlock()
			_ = os.RemoveAll(dir)
		}
	}()
	old := a.Sess
	next.Info.Workdir = a.Cfg.Workdir
	next.Info.APIType, next.Info.Provider, next.Info.Model = old.Info.APIType, old.Info.Provider, old.Info.Model
	if err = next.Save(); err != nil {
		return nil, err
	}
	snap := snapshots.New(home, dir, a.Cfg.Workdir)
	prompt := render(dir)
	context := firstContext()
	a.Rebind(next, prompt, snap)
	a.FirstContext = context
	// Delegated agents must not resume their old remote conversation after /clear.
	if binder, ok := a.Prov.(provider.SessionBinder); ok {
		binder.BindSession(dir)
	}
	old.Unlock()
	return snap, nil
}

package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAuthLockWaitIsCancellableWithoutChangingCredentials(t *testing.T) {
	store := &Store{Root: t.TempDir()}
	original := &file{Active: "fixture", Accounts: map[string]*Account{"fixture": {Subject: "fixture", AccessToken: "synthetic-old", RefreshToken: "synthetic-refresh", ExpiresAt: now() - 1}}}
	if e := store.save(original); e != nil {
		t.Fatal(e)
	}
	unlock, e := store.lock()
	if e != nil {
		t.Fatal(e)
	}
	defer func() { unlock() }()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, e = store.AccessToken(ctx, false)
	if !errors.Is(e, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("lock did not honor request cancellation: %v", e)
	}
	saved, e := store.load()
	if e != nil || saved.Accounts["fixture"].AccessToken != "synthetic-old" || saved.Accounts["fixture"].RefreshToken != "synthetic-refresh" {
		t.Fatal("cancelled waiter changed credential state")
	}
	unlock()
	unlock = func() {}
	next, e := store.lockContext(context.Background())
	if e != nil {
		t.Fatal("cancelled waiter leaked a lock")
	}
	next()
}

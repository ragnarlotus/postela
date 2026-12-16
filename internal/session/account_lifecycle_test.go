package session

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAccountLifecycleSerializesOnlySameAccount(t *testing.T) {
	var lifecycle AccountLifecycle
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := lifecycle.Acquire(ctx, "one@example.com")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	// A second lease for this account must wait, but another account
	// must be able to acquire and release independently.
	sameCtx, sameCancel := context.WithCancel(ctx)
	result := make(chan error, 1)
	go func() {
		done, err := lifecycle.Acquire(sameCtx, "one@example.com")
		if err == nil {
			done()
		}
		result <- err
	}()
	other, err := lifecycle.Acquire(ctx, "two@example.com")
	if err != nil {
		sameCancel()
		t.Fatal("unrelated account blocked:", err)
	}
	other()
	sameCancel()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal("same-account acquisition was not cancelled:", err)
	}
	release()

	again, err := lifecycle.Acquire(ctx, "one@example.com")
	if err != nil {
		t.Fatal("cancelled waiter consumed lease:", err)
	}
	again()
	if len(lifecycle.accounts) != 0 {
		t.Fatal("unused account lifecycle entries retained")
	}
}

func TestAccountLifecycleConcurrentTransitions(t *testing.T) {
	var lifecycle AccountLifecycle
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var active, completed atomic.Int64
	start := make(chan struct{})
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			release, err := lifecycle.Acquire(ctx, "one@example.com")
			if err != nil {
				t.Error(err)
				return
			}
			defer release()
			if active.Add(1) != 1 {
				t.Error("overlapping transitions for the same account")
			}
			completed.Add(1)
			active.Add(-1)
		}()
	}
	close(start)
	wg.Wait()
	if completed.Load() != 32 || active.Load() != 0 || len(lifecycle.accounts) != 0 {
		t.Fatal("lifecycle transitions or entry cleanup incomplete")
	}
}

func TestAccountLifecycleReleaseIsIdempotent(t *testing.T) {
	var lifecycle AccountLifecycle
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := lifecycle.Acquire(ctx, "one@example.com")
	if err != nil {
		t.Fatal(err)
	}
	first()
	second, err := lifecycle.Acquire(ctx, "one@example.com")
	if err != nil {
		t.Fatal(err)
	}
	first() // stale release must not affect the replacement lease
	if len(lifecycle.accounts) != 1 {
		t.Fatal("stale release removed current account entry")
	}
	second()
	second()
	if len(lifecycle.accounts) != 0 {
		t.Fatal("released account retained")
	}
}

func TestAccountLifecycleRejectsInvalidOrCancelledAcquisition(t *testing.T) {
	var lifecycle AccountLifecycle
	if release, err := lifecycle.Acquire(context.Background(), ""); err == nil || release != nil {
		t.Fatal("empty account accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if release, err := lifecycle.Acquire(ctx, "one@example.com"); !errors.Is(err, context.Canceled) || release != nil {
		t.Fatal("cancelled context accepted")
	}
	if len(lifecycle.accounts) != 0 {
		t.Fatal("failed acquisition allocated an account entry")
	}
}

func TestAccountLifecyclePreservesExactAccountIdentity(t *testing.T) {
	var lifecycle AccountLifecycle
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	first, err := lifecycle.Acquire(ctx, "User@example.com")
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	second, err := lifecycle.Acquire(ctx, "user@example.com")
	if err != nil {
		t.Fatal("distinct resolved account identifiers share a lease:", err)
	}
	second()
}

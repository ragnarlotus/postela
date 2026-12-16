package session

import (
	"context"
	"fmt"
	"sync"
)

// AccountLifecycle serializes exclusive lifecycle transitions for the same
// authenticated account, including first admission and monitoring ownership.
// Different accounts proceed independently. Keys are resolved email addresses,
// not raw login identifiers or protocol-specific usernames.
//
// Hold a lease only across the transition that must be atomic. Never wait for
// monitoring recovery or drain operations that need this same lease while
// holding it. Ordinary operation execution and account deletion's drain
// barrier are separate responsibilities of the service.
//
// The zero value is ready to use. Do not copy after first use.
type AccountLifecycle struct {
	mu sync.Mutex
	accounts map[string]*accountLease
}

type accountLease struct {
	available chan struct{}
	references int // holders and waiters, protected by AccountLifecycle.mu
}

// Acquire waits for exclusive ownership of an account's lifecycle transition.
// Cancellation while waiting does not consume the lease. Call the returned
// release function when finished, normally with defer. Release is idempotent.
// An unused account entry is removed as soon as its final reference is gone.
func (l *AccountLifecycle) Acquire(ctx context.Context, email string) (release func(), err error) {
	if email == "" {
		return nil, fmt.Errorf("resolved account email is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	l.mu.Lock()
	if l.accounts == nil {
		l.accounts = make(map[string]*accountLease)
	}
	entry := l.accounts[email]
	if entry == nil {
		entry = &accountLease{available: make(chan struct{}, 1)}
		entry.available <- struct{}{}
		l.accounts[email] = entry
	}
	entry.references++
	l.mu.Unlock()

	select {
	case <-ctx.Done():
		l.dropReference(email, entry)
		return nil, ctx.Err()
	case <-entry.available:
		// If cancellation and availability became ready concurrently, do
		// not return an acquired lease for an already cancelled context.
		if err := ctx.Err(); err != nil {
			entry.available <- struct{}{}
			l.dropReference(email, entry)
			return nil, err
		}
	}

	return sync.OnceFunc(func() {
		entry.available <- struct{}{}
		l.dropReference(email, entry)
	}), nil
}

func (l *AccountLifecycle) dropReference(email string, entry *accountLease) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry.references--
	if entry.references == 0 {
		delete(l.accounts, email)
	}
}

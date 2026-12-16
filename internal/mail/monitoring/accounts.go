package monitoring

import (
	"context"
	"fmt"
	"sync"

	"github.com/kiliant/go-imap/imapclient"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/session"
)

// Accounts owns the persistent monitoring connections by resolved email.
// All transitions for an email must be coordinated with the service's
// AccountLifecycle lease. The mutex only protects the shared map; unrelated
// accounts never wait for each other's IMAP commands or transport closure.
// The zero value is usable. Do not copy after first use.
type Accounts struct {
	mu       sync.Mutex
	monitors map[string]Account
}

// Account is a credential-free snapshot of a monitor and the session whose
// credentials can be used for recovery. Owner is zero until first admission.
type Account struct {
	Client *imapclient.Client
	Owner  session.ID
}

// Snapshot returns the current account monitor without transferring ownership.
func (a *Accounts) Snapshot(email string) (Account, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	return monitor, ok
}

// Ensure reuses an operational monitor or opens the first one for an account.
// open must establish the authenticated CONDSTORE/NOTIFY subscription and
// return an owned client only on success. A disconnected existing monitor is
// not replaced here: its existing recovery process must be coordinated by the
// caller before admission. Recovery itself is a separate lifecycle transition.
// The caller must hold the account lease and reconcile ownership after
// successful admission, or remove a newly created monitor if admission fails.
func (a *Accounts) Ensure(ctx context.Context, email string, open func(context.Context) (*imapclient.Client, error)) (created bool, err error) {
	if email == "" || open == nil {
		return false, fmt.Errorf("invalid monitoring admission")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if monitor, ok := a.Snapshot(email); ok {
		if monitor.Client.State() != imapclient.StateAuthenticated {
			return false, mailimap.ErrMonitoringFailed
		}
		return false, nil
	}

	client, err := open(ctx)
	if err != nil {
		return false, err
	}
	if client == nil {
		return false, mailimap.ErrMonitoringFailed
	}
	if err := ctx.Err(); err != nil {
		_ = client.Close()
		return false, err
	}
	if client.State() != imapclient.StateAuthenticated {
		_ = client.Close()
		return false, mailimap.ErrMonitoringFailed
	}
	a.mu.Lock()
	if a.monitors == nil {
		a.monitors = make(map[string]Account)
	}
	a.monitors[email] = Account{Client: client}
	a.mu.Unlock()
	return true, nil
}

// Reconcile updates credential ownership using a current snapshot of valid
// sessions for this account, including disconnected retained sessions. Keep
// the current owner if still valid; otherwise choose another valid session.
// No password is copied into monitoring state. With no valid sessions, remove
// and close the connection. The caller must hold the same account lease
// across session admission or invalidation and reconciliation.
func (a *Accounts) Reconcile(email string, sessions []session.Session) {
	a.mu.Lock()
	monitor, ok := a.monitors[email]
	if !ok {
		a.mu.Unlock()
		return
	}
	var next session.ID
	for _, s := range sessions {
		if s.Email != email {
			continue
		}
		if s.ID == monitor.Owner {
			next = s.ID
			break
		}
		if next == (session.ID{}) {
			next = s.ID
		}
	}
	if next != (session.ID{}) {
		monitor.Owner = next
		a.monitors[email] = monitor
		a.mu.Unlock()
		return
	}
	delete(a.monitors, email)
	a.mu.Unlock()
	_ = monitor.Client.Close()
}

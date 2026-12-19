package monitoring

import (
	"context"
	"fmt"
	"errors"
	"sync"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/session"
)

// Accounts owns the persistent monitoring connections and authenticated
// capability caches by resolved email.
// Admission, ownership and recovery transitions for an email require the
// service's AccountLifecycle lease. Capability observations affect only
// existing cache entries and are serialized by the map mutex. Unrelated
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
	Recovering bool
	outcome *recoveryOutcome
	capabilities *mailimap.CapabilityCache
	capabilitiesObservedAt time.Time
}

// A connection generation carries its own completion signal. The outcome is
// written once, before closing done, and remains readable by old snapshots.
type recoveryOutcome struct {
	done chan struct{}
	err error
}

func newRecoveryOutcome() *recoveryOutcome {
	return &recoveryOutcome{done: make(chan struct{})}
}

func (o *recoveryOutcome) finish(err error) {
	o.err = err
	close(o.done)
}

// Unavailable reports whether admission must wait for this generation's
// replacement, including the gap before its recovery worker claims it.
func (a Account) Unavailable() bool {
	return a.Recovering || a.Client.State() != imapclient.StateAuthenticated
}

// WaitRecovery waits for the observed generation, not a later login's
// monitor. The caller must not hold the account lifecycle lease.
func (a Account) WaitRecovery(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.outcome.done:
		return a.outcome.err
	}
}

// RecoveryFailed reports a completed unsuccessful outcome even if the
// account has since been removed or replaced while admission waited.
func (a Account) RecoveryFailed() bool {
	select {
	case <-a.outcome.done:
		return a.outcome.err != nil
	default:
		return false
	}
}

// Snapshot returns the current account monitor without transferring ownership.
func (a *Accounts) Snapshot(email string) (Account, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	return monitor, ok
}

// Capabilities returns the last authenticated capability snapshot for the
// account, including while its monitor is recovering. The map is independent
// of the cache and does not require an IMAP command. The caller must enforce
// session validity before accessing account state.
func (a *Accounts) Capabilities(email string) (map[string]bool, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	if !ok {
		return nil, false
	}
	return monitor.capabilities.Snapshot(), true
}

// ObserveCapabilities records an independently authenticated connection's
// advertised set for an existing account. The caller captures observedAt
// immediately before reading the authenticated client's capabilities. Ignore
// late observations that predate newer information or a new account lifetime.
// This never creates an account or affects monitoring/session ownership, so
// independent authentication need not wait for an account lifecycle lease.
// Return true only if the advertised set changed.
func (a *Accounts) ObserveCapabilities(email string, observedAt time.Time, advertised map[string]bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	if !ok || !observedAt.After(monitor.capabilitiesObservedAt) {
		return false
	}
	changed := monitor.capabilities.Update(advertised)
	// Advance the observation time even when the advertised set is unchanged.
	monitor.capabilitiesObservedAt = observedAt
	a.monitors[email] = monitor
	return changed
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
		if monitor.Unavailable() {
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
	capabilities := &mailimap.CapabilityCache{}
	observedAt := time.Now()
	capabilities.Update(client.Capabilities())
	if a.monitors == nil {
		a.monitors = make(map[string]Account)
	}
	a.monitors[email] = Account{Client: client, outcome: newRecoveryOutcome(), capabilities: capabilities, capabilitiesObservedAt: observedAt}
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
	// Intentional retirement of a healthy monitor permits a fresh login.
	// Retirement of an unavailable generation fails its pending logins.
	if monitor.Unavailable() {
		monitor.outcome.finish(mailimap.ErrMonitoringFailed)
	} else {
		monitor.outcome.finish(nil)
	}
	a.mu.Unlock()
	_ = monitor.Client.Close()
}

// BeginRecovery claims recovery of the exact disconnected client. The
// caller holds the account lease. A stale termination or duplicate worker
// cannot claim a different connection or restart an active recovery.
func (a *Accounts) BeginRecovery(email string, failed *imapclient.Client) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	if !ok || monitor.Client != failed || monitor.Recovering || monitor.Client.State() == imapclient.StateAuthenticated {
		return false
	}
	monitor.Recovering = true
	a.monitors[email] = monitor
	return true
}

// Restore replaces the failed client with a successfully subscribed client.
// The caller holds the account lease and owns closing next if not accepted.
func (a *Accounts) Restore(email string, failed, next *imapclient.Client) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	if !ok || monitor.Client != failed || !monitor.Recovering || next == nil || next.State() != imapclient.StateAuthenticated {
		return false
	}
	// The account survives recovery, so replace the advertised set in the
	// same cache before waking admission waiters for this generation.
	monitor.capabilitiesObservedAt = time.Now()
	monitor.capabilities.Update(next.Capabilities())
	monitor.outcome.finish(nil)
	monitor.Client = next
	monitor.outcome = newRecoveryOutcome()
	monitor.Recovering = false
	a.monitors[email] = monitor
	return true
}

// CancelRecovery releases a recovery claim on service cancellation, not on
// individual attempt failures. Match the exact failed client so cancellation
// cannot affect a newer monitor. This is safe without the lifecycle lease;
// it only clears the claim and never changes ownership or the connection.
func (a *Accounts) CancelRecovery(email string, failed *imapclient.Client) {
	a.mu.Lock()
	defer a.mu.Unlock()
	monitor, ok := a.monitors[email]
	if ok && monitor.Client == failed && monitor.Recovering {
		monitor.outcome.finish(mailimap.ErrMonitoringFailed)
		monitor.outcome = newRecoveryOutcome()
		monitor.Recovering = false
		a.monitors[email] = monitor
	}
}

// CloseAll retires every remaining monitor, including unowned monitors.
// The service must first stop admission and join recovery workers. Complete
// outstanding recovery outcomes and remove map entries before transport I/O.
func (a *Accounts) CloseAll() error {
	a.mu.Lock()
	clients := make([]*imapclient.Client, 0, len(a.monitors))
	for email, monitor := range a.monitors {
		delete(a.monitors, email)
		monitor.outcome.finish(mailimap.ErrMonitoringFailed)
		clients = append(clients, monitor.Client)
	}
	a.mu.Unlock()
	// Close independent transports concurrently; one slow peer must not
	// delay initiating closure of all the others.
	var workers sync.WaitGroup
	results := make(chan error, len(clients))
	for _, client := range clients {
		workers.Add(1)
		go func(client *imapclient.Client) {
			defer workers.Done()
			results <- client.Close()
		}(client)
	}
	workers.Wait()
	close(results)
	var failures []error
	for err := range results {
		if err != nil { failures = append(failures, err) }
	}
	return errors.Join(failures...)
}

package server

import (
	"context"
	"fmt"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/session"
)

// recoverMonitoredAccount handles one unexpected termination of the exact
// monitored client. The caller supplies the service lifetime context and
// resolved positive interval/timeout, and invokes open with the currently
// valid owner's credentials. open must perform the complete bounded
// authentication and subscription via imap.OpenMonitoring. A successful
// result returns the exact restored client and no revoked sessions;
// exhaustion returns the invalidated
// sessions for definitive WebSocket closure (4002). The caller must handle
// restored-state refresh and socket closure; this is not yet a supervisor.
func recoverMonitoredAccount(ctx context.Context, registry *session.Registry, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts, owner session.Session, failed *imapclient.Client,
	interval, timeout time.Duration, open func(context.Context, string) (*imapclient.Client, error)) (*imapclient.Client, []session.Session, error) {
	if interval <= 0 || timeout <= 0 || failed == nil || open == nil {
		return nil, nil, fmt.Errorf("invalid monitoring recovery parameters")
	}
	email := owner.Email
	release, err := lifecycle.Acquire(ctx, email)
	if err != nil {
		return nil, nil, err
	}
	claimed := monitors.BeginRecovery(email, failed)
	release()
	if !claimed {
		return nil, nil, nil
	}
	defer monitors.CancelRecovery(email, failed)

	for attempt := 1; attempt <= 3; attempt++ {
		if attempt > 1 {
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, nil, ctx.Err()
			case <-timer.C:
			}
		}

		release, err := lifecycle.Acquire(ctx, email)
		if err != nil {
			return nil, nil, err
		}
		current, ok := monitors.Snapshot(email)
		if !ok || current.Client != failed || !current.Recovering {
			release()
			return nil, nil, nil
		}
		// Expired or revoked credentials cannot be reused. Reconcile before
		// every attempt; last-session cleanup may already have removed it.
		monitors.Reconcile(email, registry.AccountSessions(owner.AccountID))
		current, ok = monitors.Snapshot(email)
		if !ok {
			release()
			return nil, nil, nil
		}
		password, err := registry.Password(current.Owner)
		if err != nil {
			// A disconnected session can expire between snapshot and read.
			// Recheck without charging an IMAP attempt that never started.
			monitors.Reconcile(email, registry.AccountSessions(owner.AccountID))
			current, ok = monitors.Snapshot(email)
			if !ok {
				release()
				return nil, nil, nil
			}
			password, err = registry.Password(current.Owner)
		}
		var next *imapclient.Client
		if err == nil {
			attemptCtx, cancel := context.WithTimeout(ctx, timeout)
			next, err = open(attemptCtx, password)
			if err == nil {
				err = attemptCtx.Err()
			}
			cancel()
		}
		password = ""
		if ctx.Err() != nil {
			if next != nil {
				_ = next.Close()
			}
			release()
			return nil, nil, ctx.Err()
		}
		// While the attempt was running a retained session may have reached
		// its expiry deadline, even though invalidation holds this lease.
		monitors.Reconcile(email, registry.AccountSessions(owner.AccountID))
		if _, ok := monitors.Snapshot(email); !ok {
			if next != nil {
				_ = next.Close()
			}
			release()
			return nil, nil, nil
		}
		if err == nil && monitors.Restore(email, failed, next) {
			release()
			return next, nil, nil
		}
		if next != nil {
			_ = next.Close()
		}
		if attempt == 3 {
			revoked := registry.InvalidateAccount(owner.AccountID)
			monitors.Reconcile(email, nil)
			release()
			return nil, revoked, mailimap.ErrMonitoringFailed
		}
		release()
	}
	return nil, nil, mailimap.ErrMonitoringFailed
}

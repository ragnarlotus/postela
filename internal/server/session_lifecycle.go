package server

import (
	"context"
	"time"

	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/session"
)

// invalidateMonitoredSession revokes a session and reconciles its monitor
// under the same account lease used by admission. The supplied session is a
// trusted registry snapshot, never an identity supplied by a client.
// The caller owns WebSocket closure and cancellation of session operations.
func invalidateMonitoredSession(ctx context.Context, registry *session.Registry, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts, s session.Session) (bool, error) {
	release, err := lifecycle.Acquire(ctx, s.Email)
	if err != nil {
		return false, err
	}
	defer release()
	removed, ok := registry.Invalidate(s.ID)
	if !ok {
		return false, nil
	}
	monitors.Reconcile(removed.Email, registry.AccountSessions(removed.AccountID))
	return true, nil
}

// expireMonitoredSession processes the exact deadline supplied by the
// registry timer. Serialize removal and monitor reconciliation with account
// admission and recovery; an outdated callback cannot revoke a valid session.
func expireMonitoredSession(ctx context.Context, registry *session.Registry, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts, candidate session.Session, deadline time.Time) (session.Session, bool) {
	release, err := lifecycle.Acquire(ctx, candidate.Email)
	if err != nil {
		return session.Session{}, false
	}
	defer release()
	if ctx.Err() != nil {
		return session.Session{}, false
	}
	removed, ok := registry.Expire(candidate.ID, deadline)
	if ok {
		monitors.Reconcile(removed.Email, registry.AccountSessions(removed.AccountID))
	}
	return removed, ok
}

// finalizeSessions releases the service's remaining session and IMAP state
// after admission, operation execution, maintenance, WebSocket handlers and
// monitoring recovery have stopped. The shutdown coordinator must join
// those workers first. This method does not initiate or await their drain.
func (s *httpService) finalizeSessions() ([]session.Session, error) {
	removed := s.registry.InvalidateAll()
	return removed, s.monitors.CloseAll()
}

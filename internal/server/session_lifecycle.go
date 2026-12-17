package server

import (
	"context"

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

// expireMonitoredSessions performs one maintenance pass. Discovery does not
// mutate registry state. Recheck expiry under the account lease, and reconcile
// only accounts for which entries were actually removed. An older candidate
// must not affect a replacement account with the same email. A cancelled
// pass returns the identities already removed; a later pass can resume.
func expireMonitoredSessions(ctx context.Context, registry *session.Registry, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts) ([]session.Session, error) {
	seen := make(map[int64]bool)
	var removed []session.Session
	for _, candidate := range registry.ExpiredSessions() {
		if seen[candidate.AccountID] {
			continue
		}
		seen[candidate.AccountID] = true
		release, err := lifecycle.Acquire(ctx, candidate.Email)
		if err != nil {
			return removed, err
		}
		expired := registry.ExpireAccount(candidate.AccountID)
		if len(expired) != 0 {
			monitors.Reconcile(candidate.Email, registry.AccountSessions(candidate.AccountID))
			removed = append(removed, expired...)
		}
		release()
	}
	return removed, nil
}

// finalizeSessions releases the service's remaining session and IMAP state
// after admission, operation execution, maintenance, WebSocket handlers and
// monitoring recovery have stopped. The shutdown coordinator must join
// those workers first. This method does not initiate or await their drain.
func (s *httpService) finalizeSessions() ([]session.Session, error) {
	removed := s.registry.InvalidateAll()
	return removed, s.monitors.CloseAll()
}

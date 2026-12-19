package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

const loginPruneInterval = 10 * time.Minute

// startRuntimeMaintenance installs session deadline callbacks and starts
// the independent, low-frequency login IP cleanup before accepting requests.
// No periodic session scan is performed.
func (s *httpService) startRuntimeMaintenance(onExpired func([]session.Session)) error {
	if onExpired == nil {
		return fmt.Errorf("missing expired-session cleanup callback")
	}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if err := s.workerCtx.Err(); err != nil {
		return err
	}
	if s.maintenanceDone != nil {
		return fmt.Errorf("runtime maintenance already started")
	}
	if err := s.registry.StartExpiration(func(candidate session.Session, deadline time.Time) {
		if removed, ok := expireMonitoredSession(s.workerCtx, s.registry, s.lifecycle, s.monitors, candidate, deadline); ok {
			onExpired([]session.Session{removed})
		}
	}); err != nil {
		return err
	}
	done := make(chan struct{})
	s.maintenanceDone = done
	go func() {
		defer close(done)
		s.protection.runPruning(s.workerCtx, loginPruneInterval)
	}()
	return nil
}

// runPruning only releases stale IP records that may never be accessed
// again. The limiter independently enforces expiry on each request.
func (p *loginProtection) runPruning(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.Prune()
		}
	}
}

// cleanupInactiveClientPreferences executes one RTDS040 maintenance pass.
// The initial scan is only a list of candidates. Take the exact account
// lifecycle lease before reading valid sessions and keep it through deletion,
// just as login and preference writes must do. Never hold multiple leases.
func cleanupInactiveClientPreferences(ctx context.Context, db *sql.DB, registry *session.Registry,
	lifecycle *session.AccountLifecycle, cutoff time.Time) (int64, error) {
	accounts, err := storage.InactiveClientPreferenceAccounts(ctx, db, cutoff)
	if err != nil {
		return 0, err
	}
	var total int64
	var failures error
	for _, account := range accounts {
		release, err := lifecycle.Acquire(ctx, account.Email)
		if err != nil {
			return total, errors.Join(failures, err)
		}
		protected := make(map[string]bool)
		for _, current := range registry.AccountSessions(account.ID) {
			if current.Email == account.Email && current.ClientID != "" {
				protected[current.ClientID] = true
			}
		}
		deleted, err := storage.DeleteInactiveClientPreferences(ctx, db, account, cutoff, protected)
		release()
		total += deleted
		// Independent accounts need not lose their cleanup opportunity when
		// a different account's deletion fails. Cancellation stops the pass.
		if err != nil {
			failures = errors.Join(failures, err)
		}
		if err := ctx.Err(); err != nil {
			return total, errors.Join(failures, err)
		}
	}
	return total, failures
}

package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

const (
	loginPruneInterval = 10 * time.Minute
	clientPreferenceCleanupInterval = 24 * time.Hour
)

// startRuntimeMaintenance installs session deadline callbacks and starts
// independent login IP and client preference cleanup and scheduled SQLite
// backups before accepting requests. The initialized backup manager shares
// the service's database pool. No periodic session scan is performed.
func (s *httpService) startRuntimeMaintenance(backups *storage.Backups, backupInterval time.Duration,
	onExpired func([]session.Session)) error {
	if onExpired == nil {
		return fmt.Errorf("missing expired-session cleanup callback")
	}
	if backups == nil || backupInterval <= 0 {
		return fmt.Errorf("scheduled backups require an initialized manager and positive interval")
	}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if err := s.workerCtx.Err(); err != nil {
		return err
	}
	if s.maintenanceDone != nil {
		return fmt.Errorf("runtime maintenance already started")
	}
	days := s.login.cfg.ClientPreferences.InactivityRetentionDays
	if days <= 0 || days > math.MaxInt64/int64(24*time.Hour) {
		return fmt.Errorf("invalid client_preferences.inactivity_retention_days")
	}
	retention := time.Duration(days) * 24 * time.Hour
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
		var workers sync.WaitGroup
		workers.Add(2)
		go func() {
			defer workers.Done()
			s.protection.runPruning(s.workerCtx, loginPruneInterval)
		}()
		go func() {
			defer workers.Done()
			s.runInactiveClientPreferenceCleanup(s.workerCtx, clientPreferenceCleanupInterval, retention)
		}()
		if err := backups.Run(s.workerCtx, backupInterval, s.protection.logger); err != nil {
			s.protection.logger.Error("scheduled database backup worker stopped",
				"subsystem", "storage", "operation", "backup", "error", err.Error())
		}
		workers.Wait()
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

// runInactiveClientPreferenceCleanup performs the daily RTDS040 pass on a
// separate worker. The interval stays internal; the administrator configures
// only the retention period. The first pass is due after one interval.
func (s *httpService) runInactiveClientPreferenceCleanup(ctx context.Context, interval, retention time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			deleted, err := cleanupInactiveClientPreferences(ctx, s.login.db, s.registry, s.lifecycle,
				time.Now().UTC().Add(-retention))
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				s.protection.logger.Error("inactive client preference cleanup failed",
					"subsystem", "storage", "operation", "client-preference-cleanup",
					"deleted", deleted, "error", err.Error())
				continue
			}
			s.protection.logger.Info("inactive client preference cleanup completed",
				"subsystem", "storage", "operation", "client-preference-cleanup", "deleted", deleted)
		}
	}
}

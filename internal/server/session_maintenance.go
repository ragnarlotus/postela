package server

import (
	"context"
	"fmt"
	"time"

	"github.com/ragnarlotus/postela/internal/session"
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

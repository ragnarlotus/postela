package server

import (
	"context"
	"fmt"
	"time"

	"github.com/ragnarlotus/postela/internal/session"
)

// runSessionMaintenance owns the periodic session and authentication cleanup.
// Run once per service, using its lifetime context, and join the worker
// before releasing shared resources. The caller supplies the maintenance
// cadence and a prompt callback for additional expired-session cleanup.
// This is not a new administrator setting or a session expiry extension.
func (s *httpService) runSessionMaintenance(ctx context.Context, interval time.Duration,
	onExpired func([]session.Session)) error {
	if ctx == nil || interval <= 0 || onExpired == nil {
		return fmt.Errorf("invalid session maintenance policy")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.protection.Prune()
		expired, err := expireMonitoredSessions(ctx, s.registry, s.lifecycle, s.monitors)
		// A cancelled pass may have removed some sessions before it
		// encountered cancellation. Never lose their cleanup callback.
		if len(expired) != 0 {
			onExpired(expired)
		}
		if err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// startSessionMaintenance starts the single service-owned periodic worker.
// The caller supplies the tested cadence before opening the listener.
func (s *httpService) startSessionMaintenance(interval time.Duration,onExpired func([]session.Session)) error {
	if interval<=0 || onExpired==nil {return fmt.Errorf("invalid session maintenance policy")}
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if err:=s.workerCtx.Err();err!=nil {return err}
	if s.maintenanceDone!=nil {return fmt.Errorf("session maintenance already started")}
	done:=make(chan struct{})
	s.maintenanceDone=done
	go func(){
		defer close(done)
		_ = s.runSessionMaintenance(s.workerCtx,interval,onExpired)
	}()
	return nil
}

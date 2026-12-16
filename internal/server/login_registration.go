package server

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

// registerAuthenticatedLogin is the final persistence/admission step after
// independent IMAP authentication, operational shared monitoring, preference
// resolution and other login prerequisites. The caller must coordinate the
// account lifecycle and must supply the resolved authenticated email, not
// the raw login identifier. No network operation belongs in this step.
func registerAuthenticatedLogin(ctx context.Context, db *sql.DB, cfg config.Config, registry *session.Registry,
	email string, request protocol.LoginRequest, at time.Time) (session.Session, string, error) {
	if request.ProtocolVersion != protocol.Version {
		return session.Session{}, "", fmt.Errorf("unvalidated protocol revision")
	}
	window, err := cfg.InitialConnectionWindow()
	if err != nil {
		return session.Session{}, "", err
	}
	identity := session.Identity{
		Email: email, ClientID: request.ClientID,
		Transport: session.Transport(request.SessionTransport),
		ProtocolVersion: request.ProtocolVersion,
	}
	return registry.Register(identity, request.Password, cfg.AccountSessionLimit(email), window, func() (int64, error) {
		return storage.RecordSuccessfulLogin(ctx, db, email, request.ClientID, at)
	})
}

// registerMonitoredLogin coordinates the initial shared-monitor admission
// with persistence and session publication. The caller has independently
// authenticated the login and verified the current IMAP capabilities.
// openMonitor establishes the dedicated subscription via imap.OpenMonitoring;
// it is invoked only when no account monitor exists. Unavailable monitors
// are awaited outside the lifecycle lease; this requires a service recovery
// worker. A non-nil supervisor starts exactly once after first admission;
// nil is used by tests that exercise the recovery transition directly.
// This is not yet complete HTTP login orchestration: preference
// reads and response delivery must participate in the same lifecycle.
func registerMonitoredLogin(ctx context.Context, db *sql.DB, cfg config.Config, registry *session.Registry,
	lifecycle *session.AccountLifecycle, monitors *monitoring.Accounts, email string, request protocol.LoginRequest,
	at time.Time, openMonitor func(context.Context) (*imapclient.Client, error), supervisor *monitorSupervisor) (session.Session, string, error) {
	for {
		// Observe the generation before waiting for a lease. An exhausted
		// recovery may remove its monitor before the lease becomes available.
		observed, existed := monitors.Snapshot(email)
		if existed && observed.Unavailable() {
			if err := observed.WaitRecovery(ctx); err != nil {
				return session.Session{}, "", err
			}
			continue
		}
		release, err := lifecycle.Acquire(ctx, email)
		if err != nil {
			return session.Session{}, "", err
		}
		if existed && observed.RecoveryFailed() {
			release()
			return session.Session{}, "", mailimap.ErrMonitoringFailed
		}
		if current, ok := monitors.Snapshot(email); ok && current.Unavailable() {
			release()
			if err := current.WaitRecovery(ctx); err != nil {
				return session.Session{}, "", err
			}
			continue
		}
		created, err := monitors.Ensure(ctx, email, openMonitor)
		if err != nil {
			// A live client can terminate between the check and Ensure.
			// Keep the exact generation's outcome, not a new recovery.
			current, ok := monitors.Snapshot(email)
			release()
			if ok && current.Unavailable() {
				if err := current.WaitRecovery(ctx); err != nil {
					return session.Session{}, "", err
				}
				continue
			}
			return session.Session{}, "", err
		}
		s, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, request, at)
		if err != nil {
			if created {
				monitors.Reconcile(email, nil)
			}
			release()
			return session.Session{}, "", err
		}
		monitors.Reconcile(email, registry.AccountSessions(s.AccountID))
		if created && supervisor != nil {
			if monitor, ok := monitors.Snapshot(email); ok {
				supervisor.start(s, monitor.Client)
			}
		}
		release()
		return s, token, nil
	}
}

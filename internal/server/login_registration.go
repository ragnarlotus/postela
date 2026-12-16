package server

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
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
// it is invoked only when no account monitor exists. The caller must complete
// any existing recovery before this admission stage. This is not yet the
// complete HTTP login orchestration: preference reads, recovery waiting and
// response delivery must participate in the same service lifecycle.
func registerMonitoredLogin(ctx context.Context, db *sql.DB, cfg config.Config, registry *session.Registry,
	lifecycle *session.AccountLifecycle, monitors *monitoring.Accounts, email string, request protocol.LoginRequest,
	at time.Time, openMonitor func(context.Context) (*imapclient.Client, error)) (session.Session, string, error) {
	release, err := lifecycle.Acquire(ctx, email)
	if err != nil {
		return session.Session{}, "", err
	}
	defer release()

	created, err := monitors.Ensure(ctx, email, openMonitor)
	if err != nil {
		return session.Session{}, "", err
	}
	s, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, request, at)
	if err != nil {
		if created {
			monitors.Reconcile(email, nil)
		}
		return session.Session{}, "", err
	}
	monitors.Reconcile(email, registry.AccountSessions(s.AccountID))
	return s, token, nil
}

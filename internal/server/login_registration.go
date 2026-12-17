package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

var (
	errLoginInventory = errors.New("login inventory retrieval failed")
	errLoginPreferences = errors.New("login preference retrieval or resolution failed")
	errLoginPersistence = errors.New("login persistence failed")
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
		id, err := storage.RecordSuccessfulLogin(ctx, db, email, request.ClientID, at)
		if err != nil {
			return 0, fmt.Errorf("%w: %w", errLoginPersistence, err)
		}
		return id, nil
	})
}

// loginAdmission contains the committed session and the response's effective
// preference snapshot, including diagnostics reserved for later delivery.
type loginAdmission struct {
	Session session.Session
	Token string
	ServerConfig protocol.LoginServerConfig
	UserPreferences effectiveUserPreferences
	ClientPreferences map[string]json.RawMessage
}

// registerMonitoredLogin completes admission after independent authentication
// and capability validation. readInventory must obtain a successful current
// LIST inventory on the independent authenticated operation connection, not
// on the dedicated monitor. Both IMAP openers must honor bounded contexts.
// The account lease covers inventory, preference resolution and persistence.
// Waiting for an existing recovery never holds that lease. The HTTP caller
// owns response delivery and invalidation on a failed delivery.
func registerMonitoredLogin(ctx context.Context, db *sql.DB, cfg config.Config, registry *session.Registry,
	lifecycle *session.AccountLifecycle, monitors *monitoring.Accounts, email string, request protocol.LoginRequest,
	at time.Time, openMonitor func(context.Context) (*imapclient.Client, error),
	readInventory func(context.Context) ([]*wireimap.ListData, error), supervisor *monitorSupervisor) (loginAdmission, error) {
	if request.ProtocolVersion != protocol.Version || readInventory == nil || openMonitor == nil {
		return loginAdmission{}, fmt.Errorf("invalid monitored login prerequisites")
	}
	serverConfig, err := loginServerConfig(cfg)
	if err != nil {
		return loginAdmission{}, err
	}
	for {
		observed, existed := monitors.Snapshot(email)
		if existed && observed.Unavailable() {
			if err := observed.WaitRecovery(ctx); err != nil {
				return loginAdmission{}, err
			}
			continue
		}
		release, err := lifecycle.Acquire(ctx, email)
		if err != nil {
			return loginAdmission{}, err
		}
		if existed && observed.RecoveryFailed() {
			release()
			return loginAdmission{}, mailimap.ErrMonitoringFailed
		}
		if current, ok := monitors.Snapshot(email); ok && current.Unavailable() {
			release()
			if err := current.WaitRecovery(ctx); err != nil {
				return loginAdmission{}, err
			}
			continue
		}
		created, err := monitors.Ensure(ctx, email, openMonitor)
		if err != nil {
			current, ok := monitors.Snapshot(email)
			release()
			if ok && current.Unavailable() {
				if err := current.WaitRecovery(ctx); err != nil {
					return loginAdmission{}, err
				}
				continue
			}
			return loginAdmission{}, err
		}

		// Read preferences only after monitoring is available, so a login
		// waiting for recovery cannot reuse its pre-recovery inventory.
		inventory, err := readInventory(ctx)
		if err == nil && inventory == nil {
			err = fmt.Errorf("missing successful mailbox inventory")
		}
		if err != nil {
			err = fmt.Errorf("%w: %w", errLoginInventory, err)
		}
		var userPrefs effectiveUserPreferences
		var clientPrefs map[string]json.RawMessage
		if err == nil {
			_, userPrefs, clientPrefs, err = readLoginPreferences(ctx, db, cfg, email, request.ClientID, inventory)
			if err != nil {
				err = fmt.Errorf("%w: %w", errLoginPreferences, err)
			}
		}
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			if created {
				monitors.Reconcile(email, nil)
			}
			release()
			return loginAdmission{}, err
		}
		// If the monitor terminated during preparation, wait for the exact
		// existing recovery and re-read the inventory before publication.
		current, ok := monitors.Snapshot(email)
		if !ok || current.Unavailable() {
			if created {
				monitors.Reconcile(email, nil)
			}
			release()
			if !ok || created {
				return loginAdmission{}, mailimap.ErrMonitoringFailed
			}
			if err := current.WaitRecovery(ctx); err != nil {
				return loginAdmission{}, err
			}
			continue
		}
		// A zero timestamp requests the actual completion time, after any
		// wait for monitoring recovery and preference resolution.
		completedAt := at
		if completedAt.IsZero() {
			completedAt = time.Now()
		}
		s, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, request, completedAt)
		if err != nil {
			if created {
				monitors.Reconcile(email, nil)
			}
			release()
			return loginAdmission{}, err
		}
		monitors.Reconcile(email, registry.AccountSessions(s.AccountID))
		if created && supervisor != nil {
			if monitor, ok := monitors.Snapshot(email); ok {
				supervisor.start(s, monitor.Client)
			}
		}
		release()
		return loginAdmission{Session: s, Token: token, ServerConfig: serverConfig,
			UserPreferences: userPrefs, ClientPreferences: clientPrefs}, nil
	}
}

package server

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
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

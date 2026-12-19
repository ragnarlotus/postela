package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// loginHandler integrates the approved HTTPS login flow. The listener and
// routing layer are not initialized here. Runtime timeouts and the monitor
// opener come from the service; no default durations are selected here.
type loginHandler struct {
	cfg config.Config
	db *sql.DB
	protection *loginProtection
	origins AllowedOrigins
	supervisor *monitorSupervisor
	imapTimeout time.Duration
	authenticate func(context.Context, config.ResolvedMailServer, string, *imapclient.UnilateralDataHandler) (*imapclient.Client, error)
	validateCapabilities func(*imapclient.Client) error
	listInventory func(context.Context, *imapclient.Client) ([]*wireimap.ListData, error)
	// Configured during HTTP service assembly before starting admission.
	onCapabilitiesChanged func(string)
}

func newLoginHandler(cfg config.Config, db *sql.DB, protection *loginProtection,
	origins AllowedOrigins, supervisor *monitorSupervisor, imapTimeout time.Duration) (*loginHandler, error) {
	if db == nil || protection == nil || supervisor == nil || imapTimeout <= 0 {
		return nil, fmt.Errorf("invalid HTTPS login dependencies")
	}
	if _, err := loginServerConfig(cfg); err != nil {
		return nil, err
	}
	return &loginHandler{
		cfg: cfg, db: db, protection: protection, origins: origins,
		supervisor: supervisor, imapTimeout: imapTimeout,
		authenticate: mailimap.Authenticate, validateCapabilities: mailimap.ValidateRequiredCapabilities,
		listInventory: mailimap.ListInventory,
	}, nil
}

// serveLogin handles the approved application-level login responses. It
// checks the transport policy before reading any body. The caller must not
// expose returned errors verbatim, or try to replace an already-started
// response after a delivery error. The successful result carries only the
// session and effective preference diagnostics for later integration; the
// raw credential has already been delivered to the client.
func (h *loginHandler) serveLogin(w http.ResponseWriter, r *http.Request) (loginAdmission, error) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusMethodNotAllowed, "method-not-allowed"))
	}
	if !h.protection.proxies.IsHTTPS(r) {
		return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusForbidden, "https-required"))
	}
	if !h.origins.AllowsRequest(r) {
		return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusForbidden, "origin-not-allowed"))
	}
	w.Header().Set("Cache-Control", "no-store")
	request, ip, failure := h.protection.readRequest(w, r)
	if failure != nil {
		return loginAdmission{}, writeLoginFailure(w, failure)
	}
	account, err := h.cfg.ResolveMailAccount(request.Email)
	if err != nil {
		var failure *protocol.HTTPError
		switch {
		case errors.Is(err, config.ErrLoginDomainNotConfigured):
			failure = loginHTTPError(http.StatusForbidden, "invalid-credentials")
		case errors.Is(err, config.ErrInvalidLoginIdentifier):
			failure = invalidLoginRequest()
		default:
			return loginAdmission{}, err
		}
		h.protection.rejectInput(ip, failure)
		return loginAdmission{}, writeLoginFailure(w, failure)
	}

	ctx := r.Context()
	authCtx, cancel := context.WithTimeout(ctx, h.imapTimeout)
	client, err := h.authenticate(authCtx, account.IMAP, request.Password, nil)
	cancel()
	if err != nil {
		if errors.Is(err, mailimap.ErrInvalidCredentials) {
			if recordErr := h.protection.recordFailure(ip, err); recordErr != nil {
				return loginAdmission{}, recordErr
			}
			return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusForbidden, "invalid-credentials"))
		}
		return loginAdmission{}, h.fail(w, err)
	}
	if client == nil {
		return loginAdmission{}, fmt.Errorf("authentication returned no IMAP client")
	}
	defer client.Close()
	// Authentication has refreshed CAPABILITY already. Record its advertised
	// set even if a later login prerequisite fails, without creating an
	// account before monitored admission or issuing another IMAP command.
	s := h.supervisor
	observedAt := time.Now()
	if s.monitors.ObserveCapabilities(account.Email, observedAt, client.Capabilities()) && h.onCapabilitiesChanged != nil {
		h.onCapabilitiesChanged(account.Email)
	}
	if err := h.validateCapabilities(client); err != nil {
		return loginAdmission{}, h.fail(w, err)
	}

	admission, err := registerMonitoredLogin(ctx, h.db, h.cfg, s.registry,
		s.lifecycle, s.monitors, account.Email, request, time.Time{},
		func(parent context.Context) (*imapclient.Client, error) {
			monitorCtx, cancel := context.WithTimeout(parent, s.timeout)
			defer cancel()
			return s.open(monitorCtx, account.Email, request.Password)
		},
		func(parent context.Context) ([]*wireimap.ListData, error) {
			inventoryCtx, cancel := context.WithTimeout(parent, h.imapTimeout)
			defer cancel()
			stop := context.AfterFunc(inventoryCtx, func() { _ = client.Close() })
			defer stop()
			return h.listInventory(inventoryCtx, client)
		}, s)
	if err != nil {
		return loginAdmission{}, h.fail(w, err)
	}
	// Revoke even if the request has been cancelled: a failed HTTP delivery
	// must not leave the new credentials or monitor ownership behind.
	err = ctx.Err()
	if err == nil {
		err = s.registry.SetInitialPreferenceDiagnostics(admission.Session.ID, session.InitialPreferenceDiagnostics{
			PageSizeUnavailable: admission.UserPreferences.PageSizeUnavailable,
			UnavailableSpecialFolders: admission.UserPreferences.UnavailableSpecialFolders,
		})
	}
	if err == nil {
		err = writeLoginSuccess(w, admission.Session.Identity, admission.Token, admission.ServerConfig,
			admission.UserPreferences.Values, admission.ClientPreferences)
	}
	if err != nil {
		_, revokeErr := invalidateMonitoredSession(context.WithoutCancel(ctx), s.registry, s.lifecycle, s.monitors, admission.Session)
		if revokeErr != nil {
			h.protection.logger.Error("login session revocation failed", "subsystem", "authentication", "operation", "login")
		}
		return loginAdmission{}, errors.Join(err, revokeErr)
	}
	admission.Token = ""
	return admission, nil
}

func loginHTTPError(status int, code string) *protocol.HTTPError {
	return &protocol.HTTPError{Status: status, Error: protocol.HTTPErrorData{Code: code}}
}

// Classify only the approved application errors. Check the stage markers
// first so an underlying IMAP/SQLite error cannot override its actual stage.
func loginPrerequisiteFailure(err error) *protocol.HTTPError {
	switch {
	case errors.Is(err, errLoginInventory):
		return loginHTTPError(http.StatusServiceUnavailable, "folder-tree-retrieval-failed")
	case errors.Is(err, errLoginPreferences):
		return loginHTTPError(http.StatusInternalServerError, "preferences-read-failed")
	case errors.Is(err, errLoginPersistence):
		return loginHTTPError(http.StatusInternalServerError, "login-persistence-failed")
	case errors.Is(err, mailimap.ErrUnsupportedCapabilities):
		return loginHTTPError(http.StatusServiceUnavailable, "imap-unsupported-capabilities")
	case errors.Is(err, mailimap.ErrMonitoringFailed):
		return loginHTTPError(http.StatusServiceUnavailable, "imap-monitoring-failed")
	case errors.Is(err, mailimap.ErrConnectionFailed):
		return loginHTTPError(http.StatusServiceUnavailable, "imap-connection-failed")
	case errors.Is(err, session.ErrGlobalSessionLimit):
		return loginHTTPError(http.StatusServiceUnavailable, "global-session-limit-reached")
	case errors.Is(err, session.ErrAccountSessionLimit):
		return loginHTTPError(http.StatusConflict, "account-session-limit-reached")
	default:
		return nil
	}
}

func (h *loginHandler) fail(w http.ResponseWriter, err error) error {
	failure := loginPrerequisiteFailure(err)
	if failure == nil {
		return err
	}
	// Raw errors can contain server response text or sensitive values. Log
	// the identified failure stage and type, never those raw strings.
	level := slog.LevelWarn
	if failure.Status == http.StatusInternalServerError {
		level = slog.LevelError
	}
	h.protection.logger.Log(context.Background(), level, "login prerequisite failed", "subsystem", "authentication", "operation", "login",
		"code", failure.Error.Code, "error_type", fmt.Sprintf("%T", err))
	return writeLoginFailure(w, failure)
}

func writeLoginFailure(w http.ResponseWriter, failure *protocol.HTTPError) error {
	body, err := json.Marshal(failure)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(failure.Status)
	return writeStartedLoginBody(w, body)
}

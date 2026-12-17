package server

import (
	"encoding/json"
	"errors"
	"io"
	"fmt"
	"net/http"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// loginServerConfig projects only the approved client-facing settings.
// The supplied configuration must already be validated and resolved at
// startup. Do not send zero, null or "auto" for unresolved runtime limits.
func loginServerConfig(cfg config.Config) (protocol.LoginServerConfig, error) {
	if _, err := cfg.InitialConnectionWindow(); err != nil {
		return protocol.LoginServerConfig{}, err
	}
	if cfg.Composition.MaxAttachmentSize.Automatic || cfg.Composition.MaxAttachmentSize.Value <= 0 ||
		cfg.Composition.MaxMessageSize.Automatic || cfg.Composition.MaxMessageSize.Value <= 0 {
		return protocol.LoginServerConfig{}, fmt.Errorf("unresolved composition limits")
	}
	return protocol.LoginServerConfig{
		ReconnectAttempts:             cfg.WebSocket.ReconnectAttempts,
		ReconnectIntervalMS:           *cfg.WebSocket.ReconnectIntervalMS,
		ConnectTimeoutMS:               *cfg.WebSocket.ConnectTimeoutMS,
		PageSizeMin:                    cfg.Pagination.MinPageSize,
		PageSizeMax:                    cfg.Pagination.MaxPageSize,
		SearchMaxResults:               cfg.Search.MaxResults,
		AllowDeleteNonemptyFolders:     cfg.Folders.AllowDeleteNonemptyFolders,
		AllowRecursiveFolderDeletion:  cfg.Folders.AllowRecursiveFolderDeletion,
		AllowDeleteSpecialFolders:      cfg.Folders.AllowDeleteSpecialFolders,
		SearchSortBy:                   cfg.Search.SortBy,
		SearchSortDirection:            cfg.Search.SortDirection,
		MaxPreferencesPerClient:        cfg.ClientPreferences.MaxPreferencesPerClient,
		ClientPreferencesMaxKeyChars:   cfg.ClientPreferences.MaxKeyChars,
		ClientPreferencesMaxValueBytes: cfg.ClientPreferences.MaxValueBytes,
		MaxAttachmentSize:              cfg.Composition.MaxAttachmentSize.Value,
		MaxMessageSize:                 cfg.Composition.MaxMessageSize.Value,
	}, nil
}

// loginResponse assembles the successful login body after the service has
// resolved the account preferences and read existing client preferences
// for the immutable session identity. It performs no database writes.
// Cookie delivery is the HTTP handler's responsibility, not JSON's.
func loginResponse(identity session.Identity, token string, serverConfig protocol.LoginServerConfig,
	userPreferences, clientPreferences map[string]json.RawMessage) (protocol.LoginResponse, error) {
	if identity.Email == "" || token == "" || userPreferences == nil {
		return protocol.LoginResponse{}, fmt.Errorf("incomplete authenticated login response")
	}
	response := protocol.LoginResponse{
		Email: identity.Email,
		ServerConfig: serverConfig,
		UserPreferences: userPreferences,
	}
	switch identity.Transport {
	case session.TransportCookie:
		// Never place a cookie-mode credential in the JSON body.
	case session.TransportBearer:
		response.Token = token
	default:
		return protocol.LoginResponse{}, fmt.Errorf("unsupported session transport")
	}
	if identity.ClientID != "" {
		if clientPreferences == nil {
			return protocol.LoginResponse{}, fmt.Errorf("client preferences have not been retrieved")
		}
		response.ClientPreferences = clientPreferences
	}
	return response, nil
}

// writeLoginSuccess delivers a completed login using exactly one transport.
// Marshal the entire body before setting the credential cookie or sending
// headers. Call only after HTTPS/origin enforcement and session admission.
// On a write error the caller owns revocation and cleanup; the response may
// already have been partially delivered.
func writeLoginSuccess(w http.ResponseWriter, identity session.Identity, token string, serverConfig protocol.LoginServerConfig,
	userPreferences, clientPreferences map[string]json.RawMessage) error {
	if !validSessionToken(token) {
		return fmt.Errorf("invalid session token format")
	}
	response, err := loginResponse(identity, token, serverConfig, userPreferences, clientPreferences)
	if err != nil {
		return err
	}
	body, err := json.Marshal(response)
	if err != nil {
		return fmt.Errorf("encode login response: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if identity.Transport == session.TransportCookie {
		http.SetCookie(w, sessionCookie(token))
	}
	w.WriteHeader(http.StatusOK)
	return writeStartedLoginBody(w, body)
}

// A write error after the final status has been selected cannot be replaced
// with another HTTP response. Preserve the underlying cause for revocation,
// tests and safe logging without using a ResponseWriter wrapper.
var errLoginResponseStarted = errors.New("login response already started")

func writeStartedLoginBody(w http.ResponseWriter, body []byte) error {
	n, err := w.Write(body)
	if err == nil && n != len(body) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return fmt.Errorf("%w: %w", errLoginResponseStarted, err)
	}
	return nil
}

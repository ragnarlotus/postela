package server

import (
	"net/http"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// acceptSessionWebSocket validates the existing session credential and
// reserves its single attachment before upgrading. Failed upgrades leave
// the original session expiry unchanged. The caller owns the established
// socket, connection lifecycle and generation-aware detach. The effective
// read limit is enforced before publishing the established attachment.
func acceptSessionWebSocket(w http.ResponseWriter, r *http.Request, registry *session.Registry,
	proxies TrustedProxies, origins AllowedOrigins, cfg config.Config) (*websocket.Conn, session.Session, session.Connection, error) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return nil, session.Session{}, session.Connection{}, session.ErrInvalidSession
	}
	token, transport, err := requestSessionCredentials(r, proxies, origins)
	if err != nil {
		w.WriteHeader(http.StatusForbidden)
		return nil, session.Session{}, session.Connection{}, err
	}
	readLimit, err := cfg.WebSocketReadLimit()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return nil, session.Session{}, session.Connection{}, err
	}
	identity, attachment, err := registry.ReserveAttachment(token, transport, protocol.Version)
	if err != nil {
		// Do not distinguish invalid/expired sessions, transport mismatch
		// or occupied slots in the public handshake rejection.
		w.WriteHeader(http.StatusForbidden)
		return nil, session.Session{}, session.Connection{}, err
	}
	defer registry.CancelAttachment(attachment)

	// requestSessionCredentials already enforced the exact authorized
	// Origin (scheme, host and effective port) and trusted public HTTPS.
	// Skip only the library's different, redundant Origin matcher.
	// This is not a bypass of Postela's Origin verification.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return nil, session.Session{}, session.Connection{}, err
	}
	conn.SetReadLimit(readLimit)
	// The session may have been invalidated or expired while the upgrade
	// was in progress. Never publish an attached socket in that case.
	if err := registry.ConfirmAttachment(attachment); err != nil {
		_ = conn.Close(websocket.StatusCode(4001), "")
		return nil, session.Session{}, session.Connection{}, err
	}
	return conn, identity, attachment, nil
}

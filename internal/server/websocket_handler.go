package server

import (
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
)

// websocketHandler owns the HTTP upgrade and attachment lifetime. The
// connection runner owns communication and must return only after its
// connection-scoped work has stopped. A disconnected session is not revoked.
// The runner must not use the HTTP request context after upgrade.
type websocketHandler struct {
	cfg       config.Config
	registry  *session.Registry
	proxies   TrustedProxies
	origins   AllowedOrigins
	retention time.Duration
	run       func(*websocket.Conn, session.Session, session.Connection)
}

func newWebSocketHandler(cfg config.Config, registry *session.Registry,
	proxies TrustedProxies, origins AllowedOrigins,
	run func(*websocket.Conn, session.Session, session.Connection)) (*websocketHandler, error) {
	if registry == nil || run == nil {
		return nil, fmt.Errorf("WebSocket handler requires session registry and connection runner")
	}
	retention, err := cfg.SessionRetention()
	if err != nil {
		return nil, err
	}
	if _, err := cfg.WebSocketReadLimit(); err != nil {
		return nil, err
	}
	return &websocketHandler{
		cfg: cfg, registry: registry, proxies: proxies, origins: origins,
		retention: retention, run: run,
	}, nil
}

func (h *websocketHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	conn, identity, attachment, err := acceptSessionWebSocket(w, r, h.registry, h.proxies, h.origins, h.cfg)
	if err != nil {
		// The handshake primitive owns all HTTP rejection responses and
		// closes any upgraded connection that cannot be confirmed.
		return
	}
	defer h.registry.Detach(attachment, h.retention)
	defer conn.CloseNow()
	// No request context survives the upgrade. The service-supplied runner
	// will coordinate the reader, writer and connection cancellation.
	h.run(conn, identity, attachment)
}

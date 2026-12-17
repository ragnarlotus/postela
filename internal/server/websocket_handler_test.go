package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestWebSocketHandlerRequiresResolvedDependencies(t *testing.T) {
	registry, err := session.NewRegistry(1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := testLoginConfig()
	run := func(*websocket.Conn, session.Session, session.Connection) {}
	if _, err := newWebSocketHandler(cfg, nil, TrustedProxies{}, AllowedOrigins{}, run); err == nil {
		t.Fatal("missing registry accepted")
	}
	if _, err := newWebSocketHandler(cfg, registry, TrustedProxies{}, AllowedOrigins{}, nil); err == nil {
		t.Fatal("missing runner accepted")
	}
	for _, change := range []func(*config.Config){
		func(c *config.Config) { c.WebSocket.ReconnectIntervalMS = nil },
		func(c *config.Config) { c.Composition.MaxMessageSize = config.ResourceLimit{Automatic: true} },
	} {
		c := testLoginConfig()
		change(&c)
		if _, err := newWebSocketHandler(c, registry, TrustedProxies{}, AllowedOrigins{}, run); err == nil {
			t.Fatal("unresolved policy accepted")
		}
	}
}

func TestWebSocketHandlerAttachmentLifetime(t *testing.T) {
	cfg := testLoginConfig()
	cfg.Composition.MaxMessageSize = config.ResourceLimit{Value: 51}
	registry, err := session.NewRegistry(1)
	if err != nil {
		t.Fatal(err)
	}
	identity, token, err := registry.Register(session.Identity{
		Email: "user@example.com", Transport: session.TransportBearer, ProtocolVersion: protocol.Version,
	}, "password", 1, time.Minute, func() (int64, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", nil)
	if err != nil {
		t.Fatal(err)
	}
	attached := make(chan session.Connection, 3)
	readErrors := make(chan error, 3)
	finished := make(chan struct{}, 4)
	h, err := newWebSocketHandler(cfg, registry, TrustedProxies{}, origins,
		func(c *websocket.Conn, who session.Session, attachment session.Connection) {
			if who != identity {
				t.Error("wrong authenticated session")
			}
			attached <- attachment
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _, err := c.Read(ctx)
			readErrors <- err
		})
	if err != nil {
		t.Fatal(err)
	}
	wantRetention, err := cfg.SessionRetention()
	if err != nil || h.retention != wantRetention {
		t.Fatal("handler did not use the derived retention policy")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		finished <- struct{}{}
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	url := "wss" + strings.TrimPrefix(s.URL, "https") + "/ws"
	dial := func(token string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, url, &websocket.DialOptions{
			HTTPClient: s.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer " + token}},
		})
	}
	wait := func() {
		t.Helper()
		select {
		case <-finished:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	connect := func() (*websocket.Conn, session.Connection) {
		t.Helper()
		c, _, err := dial(token)
		if err != nil {
			t.Fatal(err)
		}
		select {
		case a := <-attached:
			return c, a
		case <-ctx.Done():
			_ = c.CloseNow()
			t.Fatal(ctx.Err())
		}
		return nil, session.Connection{}
	}

	c, resp, err := dial("invalid")
	if c != nil {
		_ = c.CloseNow()
	}
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatal("invalid handshake accepted")
	}
	wait()
	if len(attached) != 0 {
		t.Fatal("invalid handshake reached connection runner")
	}

	c, first := connect()
	_ = c.CloseNow()
	wait()
	if err := <-readErrors; err == nil {
		t.Fatal("disconnect did not end reader")
	}
	if got, err := registry.Lookup(token, session.TransportBearer, protocol.Version); err != nil || got != identity {
		t.Fatal("disconnect revoked valid session")
	}
	c, second := connect()
	if first.Generation == second.Generation || registry.Detach(first, time.Minute) {
		t.Fatal("stale attachment affected reconnection")
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(strings.Repeat("x", 65))); err != nil {
		_ = c.CloseNow()
		t.Fatal(err)
	}
	_, _, err = c.Read(ctx)
	_ = c.CloseNow()
	if websocket.CloseStatus(err) != websocket.StatusMessageTooBig {
		t.Fatalf("expected 1009, got %v", err)
	}
	wait()
	if err := <-readErrors; err == nil {
		t.Fatal("oversized message reached runner as usable data")
	}
	c, _ = connect()
	registry.Invalidate(identity.ID)
	_ = c.CloseNow()
	wait()
	<-readErrors
	if _, err := registry.Lookup(token, session.TransportBearer, protocol.Version); err == nil {
		t.Fatal("detach resurrected invalidated session")
	}
}

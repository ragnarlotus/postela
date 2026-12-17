package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestMonitorSupervisorTracksRestoredConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 2
	registry, err := session.NewRegistry(4)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	var attempts atomic.Int32
	restored := make(chan *imapclient.Client, 1)
	revoked := make(chan []session.Session, 1)
	const email = "user@example.com"
	supervisor, err := newMonitorSupervisor(ctx, registry, &lifecycle, &monitors, time.Millisecond, time.Second,
		func(ctx context.Context, address, password string) (*imapclient.Client, error) {
			if address != email || password != "password" {
				t.Error("recovery used incorrect account or credentials")
			}
			if attempts.Add(1) == 1 {
				return loginTestMonitor(t, ctx)
			}
			return nil, mailimap.ErrMonitoringFailed
		},
		func(_ session.Session, client *imapclient.Client) { restored <- client },
		func(sessions []session.Session) { revoked <- sessions })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); supervisor.workers.Wait() }()
	open := func(ctx context.Context) (*imapclient.Client, error) { return loginTestMonitor(t, ctx) }
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	first, firstToken, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	second, secondToken, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	initial, ok := monitors.Snapshot(email)
	if !ok {
		t.Fatal("missing initial monitor")
	}
	_ = initial.Client.Close()
	var next *imapclient.Client
	select {
	case next = <-restored:
	case <-ctx.Done():
		t.Fatal("termination did not trigger automatic recovery")
	}
	if current, ok := monitors.Snapshot(email); !ok || current.Client != next || next == initial.Client {
		t.Fatal("supervisor did not restore the expected monitor")
	}
	if got, err := registry.Lookup(firstToken, session.TransportBearer, protocol.Version); err != nil || got != first {
		t.Fatal("restoration invalidated the first session")
	}
	_ = next.Close()
	select {
	case affected := <-revoked:
		if len(affected) != 2 || affected[0].AccountID != first.AccountID || affected[1].AccountID != second.AccountID || affected[0].ID == affected[1].ID {
			t.Fatal("exhaustion did not report both affected sessions")
		}
	case <-ctx.Done():
		t.Fatal("supervisor did not watch the restored connection")
	}
	if attempts.Load() != 4 {
		t.Fatalf("unexpected recovery attempt count: %d", attempts.Load())
	}
	for _, token := range []string{firstToken, secondToken} {
		if _, err := registry.Lookup(token, session.TransportBearer, protocol.Version); !errors.Is(err, session.ErrInvalidSession) {
			t.Fatal("exhaustion did not revoke a session")
		}
	}
	if _, ok := monitors.Snapshot(email); ok {
		t.Fatal("exhaustion retained the failed monitor")
	}
}

func TestMonitorSupervisorIntentionalClosure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 1
	registry, err := session.NewRegistry(1)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	var attempts atomic.Int32
	supervisor, err := newMonitorSupervisor(ctx, registry, &lifecycle, &monitors, time.Millisecond, time.Second,
		func(context.Context, string, string) (*imapclient.Client, error) {
			attempts.Add(1)
			return nil, mailimap.ErrMonitoringFailed
		},
		func(session.Session, *imapclient.Client) { t.Error("intentional closure restored a monitor") },
		func([]session.Session) { t.Error("intentional closure reported exhaustion") })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); supervisor.workers.Wait() }()
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	open := func(ctx context.Context) (*imapclient.Client, error) { return loginTestMonitor(t, ctx) }
	s, _, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, "user@example.com", req, time.Now(), open, supervisor)
	if err != nil {
		t.Fatal(err)
	}
	if removed, err := invalidateMonitoredSession(ctx, registry, &lifecycle, &monitors, s); err != nil || !removed {
		t.Fatal("last session invalidation failed")
	}
	done := make(chan struct{})
	go func() { supervisor.workers.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("intentional closure did not stop the supervisor")
	}
	if attempts.Load() != 0 {
		t.Fatal("intentional closure started recovery")
	}
}

func TestMonitorSupervisorClosesAffectedWebSockets(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 3
	registry, err := session.NewRegistry(4)
	if err != nil { t.Fatal(err) }
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	var attempts atomic.Int32
	incoming := make(chan session.Connection, 3)
	manager, err := newWebSocketConnections(registry, config.ResourceLimit{Value: 4},
		func(_ context.Context, _ session.Session, attachment session.Connection, _ websocket.MessageType, _ []byte) {
			incoming <- attachment
		})
	if err != nil { t.Fatal(err) }
	supervisor, err := newMonitorSupervisor(ctx, registry, &lifecycle, &monitors, time.Millisecond, time.Second,
		func(context.Context, string, string) (*imapclient.Client, error) {
			attempts.Add(1)
			return nil, mailimap.ErrMonitoringFailed
		},
		func(session.Session, *imapclient.Client) { t.Error("unexpected monitor restoration") },
		manager.closeMonitoringFailures)
	if err != nil { t.Fatal(err) }
	defer func() { cancel(); supervisor.workers.Wait() }()
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	login := func(email string) (session.Session, string) {
		t.Helper()
		s, token, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(),
			func(ctx context.Context) (*imapclient.Client,error) { return loginTestMonitor(t,ctx) }, supervisor)
		if err != nil { t.Fatal(err) }
		return s, token
	}
	const affected = "user@example.com"
	first, firstToken := login(affected)
	second, secondToken := login(affected)
	_, disconnectedToken := login(affected)
	other, otherToken := login("other@example.com")
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", nil)
	if err != nil { t.Fatal(err) }
	handler, err := newWebSocketHandler(cfg, registry, TrustedProxies{}, origins, manager.run)
	if err != nil { t.Fatal(err) }
	finished := make(chan struct{}, 4)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w,r)
		finished <- struct{}{}
	}))
	defer server.Close()
	dial := func(token string) (*websocket.Conn,*http.Response,error) {
		return websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https"),&websocket.DialOptions{
			HTTPClient: server.Client(), HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
		})
	}
	connect := func(token string, want session.ID) (*websocket.Conn,session.Connection) {
		t.Helper()
		conn,_,err := dial(token)
		if err != nil { t.Fatal(err) }
		t.Cleanup(func(){ _ = conn.CloseNow() })
		if err := conn.Write(ctx,websocket.MessageText,[]byte("request")); err != nil { t.Fatal(err) }
		select {
		case got := <-incoming:
			if got.SessionID != want { t.Fatal("wrong session") }
			return conn,got
		case <-ctx.Done(): t.Fatal(ctx.Err())
		}
		return nil,session.Connection{}
	}
	a,_ := connect(firstToken,first.ID)
	defer a.CloseNow()
	b,_ := connect(secondToken,second.ID)
	defer b.CloseNow()
	c,otherAttachment := connect(otherToken,other.ID)
	defer c.CloseNow()
	failed,ok := monitors.Snapshot(affected)
	if !ok { t.Fatal("missing shared monitor") }
	_ = failed.Client.Close()
	for _, conn := range []*websocket.Conn{a,b} {
		_,_,err := conn.Read(ctx)
		if websocket.CloseStatus(err) != 4002 { t.Fatalf("expected definitive IMAP failure closure: %v",err) }
	}
	for i:=0;i<2;i++ {
		select { case <-finished: case <-ctx.Done(): t.Fatal(ctx.Err()) }
	}
	if attempts.Load()!=3 { t.Fatalf("expected three recovery attempts, got %d",attempts.Load()) }
	for _, token := range []string{firstToken,secondToken,disconnectedToken} {
		if _,err:=registry.Lookup(token,session.TransportBearer,protocol.Version); !errors.Is(err,session.ErrInvalidSession) {
			t.Fatal("affected session still valid")
		}
	}
	conn,resp,err := dial(disconnectedToken)
	if conn!=nil { _=conn.CloseNow() }
	if err==nil||resp==nil||resp.StatusCode!=http.StatusForbidden { t.Fatal("revoked disconnected session reattached") }
	if _,ok:=monitors.Snapshot(affected);ok { t.Fatal("failed monitor retained") }
	if _,ok:=monitors.Snapshot(other.Email);!ok { t.Fatal("unrelated monitor removed") }
	if got,err:=registry.Lookup(otherToken,session.TransportBearer,protocol.Version);err!=nil||got!=other {
		t.Fatal("unrelated session revoked")
	}
	if manager.send(otherAttachment,[]byte("unaffected"))!=outboundAccepted { t.Fatal("unrelated socket closed") }
	_,data,err:=c.Read(ctx)
	if err!=nil||string(data)!="unaffected" { t.Fatalf("unrelated delivery failed: %v",err) }
	_=c.CloseNow()
}

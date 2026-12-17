package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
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

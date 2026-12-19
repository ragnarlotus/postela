package server

import (
	"context"
	"database/sql"
	"maps"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// The monitor opener models a successful dedicated subscription. Wire-level
// authentication and subscription are tested in the IMAP package.
func loginTestMonitor(t *testing.T, ctx context.Context) (*imapclient.Client, error) {
	t.Helper()
	return loginTestMonitorWithCapabilities(t, ctx)
}

func loginTestMonitorWithCapabilities(t *testing.T, ctx context.Context, advertised ...string) (*imapclient.Client, error) {
	t.Helper()
	local, remote := net.Pipe()
	t.Cleanup(func() { _ = remote.Close() })
	c := imapclient.NewClient(local, nil)
	t.Cleanup(func() { _ = c.Close() })
	if err := remote.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		_ = c.Close()
		return nil, err
	}
	greeting := "* PREAUTH ready\r\n"
	if len(advertised) > 0 {
		greeting = "* PREAUTH [CAPABILITY " + strings.Join(advertised, " ") + "] ready\r\n"
	}
	if _, err := fmt.Fprint(remote, greeting); err != nil {
		_ = c.Close()
		return nil, err
	}
	if err := c.WaitGreeting(ctx, nil); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

func TestRegisterMonitoredLoginSharedOwnership(t *testing.T) {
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
	var opened atomic.Int32
	open := func(ctx context.Context) (*imapclient.Client, error) {
		opened.Add(1)
		return loginTestMonitor(t, ctx)
	}
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	const email = "user@example.com"
	login := func() (session.Session, string, error) {
		return registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, nil)
	}
	first, _, err := login()
	if err != nil {
		t.Fatal(err)
	}
	initial, ok := monitors.Snapshot(email)
	if !ok || initial.Owner != first.ID {
		t.Fatal("first valid session did not acquire monitor ownership")
	}
	second, _, err := login()
	if err != nil {
		t.Fatal(err)
	}
	current, ok := monitors.Snapshot(email)
	if !ok || current != initial || opened.Load() != 1 {
		t.Fatal("second login did not reuse the existing monitor")
	}
	if _, token, err := login(); !errors.Is(err, session.ErrAccountSessionLimit) || token != "" {
		t.Fatalf("capacity rejection = %v", err)
	}
	if current, ok := monitors.Snapshot(email); !ok || current != initial || opened.Load() != 1 {
		t.Fatal("rejected login affected an existing monitor")
	}
	// Both sessions are valid even without an attached WebSocket.
	if removed, err := invalidateMonitoredSession(ctx, registry, &lifecycle, &monitors, first); err != nil || !removed {
		t.Fatalf("coordinated invalidation failed: %v", err)
	}
	current, ok = monitors.Snapshot(email)
	if !ok || current.Client != initial.Client || current.Owner != second.ID {
		t.Fatal("ownership was not transferred without reopening the monitor")
	}
	if _, err := registry.Password(first.ID); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatal("invalidated owner credentials remain available")
	}
	if removed, err := invalidateMonitoredSession(ctx, registry, &lifecycle, &monitors, second); err != nil || !removed {
		t.Fatalf("last session invalidation failed: %v", err)
	}
	if removed, err := invalidateMonitoredSession(ctx, registry, &lifecycle, &monitors, second); err != nil || removed {
		t.Fatal("repeat invalidation was not idempotent")
	}
	if _, ok := monitors.Snapshot(email); ok {
		t.Fatal("last session left a monitor in the account map")
	}
	if _, ok := monitors.Capabilities(email); ok {
		t.Fatal("last session left the account capability cache")
	}
	select {
	case <-initial.Client.Done():
	case <-ctx.Done():
		t.Fatal("last session did not close the monitor")
	}
}

func TestRegisterMonitoredLoginFailureCleanup(t *testing.T) {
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
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	const email = "user@example.com"
	openFailed := func(context.Context) (*imapclient.Client, error) {
		return nil, mailimap.ErrMonitoringFailed
	}
	if _, token, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), openFailed, nil); !errors.Is(err, mailimap.ErrMonitoringFailed) || token != "" {
		t.Fatal("monitor setup failure did not prevent admission")
	}
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM accounts")
	if _, err := db.Exec("CREATE TRIGGER reject_identity BEFORE INSERT ON sender_identities BEGIN SELECT RAISE(ABORT, 'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	var opened *imapclient.Client
	open := func(ctx context.Context) (*imapclient.Client, error) {
		client, err := loginTestMonitor(t, ctx)
		opened = client
		return client, err
	}
	if admitted, token, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, nil); err == nil || !strings.Contains(err.Error(), "test failure") || token != "" || admitted != (session.Session{}) {
		t.Fatalf("expected simulated persistence failure without admission: %v", err)
	}
	if opened == nil {
		t.Fatal("monitor was not opened before admission")
	}
	if _, ok := monitors.Snapshot(email); ok {
		t.Fatal("failed admission left a monitor in the map")
	}
	if _, ok := monitors.Capabilities(email); ok {
		t.Fatal("failed admission left an account capability cache")
	}
	select {
	case <-opened.Done():
	case <-ctx.Done():
		t.Fatal("failed admission did not close the monitor")
	}
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM accounts")
	if _, err := db.Exec("DROP TRIGGER reject_identity"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, nil); err != nil {
		t.Fatalf("retry failed: %v", err)
	}
}

func TestRegisterMonitoredLoginConcurrent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 4
	registry, err := session.NewRegistry(4)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	var opened atomic.Int32
	open := func(ctx context.Context) (*imapclient.Client, error) {
		opened.Add(1)
		return loginTestMonitor(t, ctx)
	}
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	results := make(chan error, 4)
	var wg sync.WaitGroup
	for _, email := range []string{"a@example.com", "a@example.com", "b@example.com", "b@example.com"} {
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			_, _, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, nil)
			results <- err
		}(email)
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	first, ok1 := monitors.Snapshot("a@example.com")
	second, ok2 := monitors.Snapshot("b@example.com")
	if opened.Load() != 2 || !ok1 || !ok2 || first.Client == second.Client || first.Owner == second.Owner {
		t.Fatal("concurrent admission did not isolate and share monitors by account")
	}
	_ = first.Client.Close()
	waitCtx, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	if _, token, err := registerTestMonitoredLogin(waitCtx, db, cfg, registry, &lifecycle, &monitors, "a@example.com", req, time.Now(), open, nil); !errors.Is(err, context.DeadlineExceeded) || token != "" || opened.Load() != 2 {
		t.Fatal("a disconnected monitor was replaced outside its recovery transition")
	}
	assertLoginRows(t, db, 2, "SELECT COUNT(*) FROM accounts")
}

func TestExpireMonitoredSession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 2
	registry, err := session.NewRegistry(4)
	if err != nil {
		t.Fatal(err)
	}
	type expiration struct {
		session session.Session
		deadline time.Time
	}
	events := make(chan expiration, 4)
	if err := registry.StartExpiration(func(s session.Session, deadline time.Time) {
		events <- expiration{s, deadline}
	}); err != nil { t.Fatal(err) }
	defer func() { registry.StopExpiration(); registry.WaitExpiration() }()
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	open := func(ctx context.Context) (*imapclient.Client, error) {
		return loginTestMonitor(t, ctx)
	}
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	login := func(email string) (session.Session, string) {
		t.Helper()
		s, token, err := registerTestMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s, token
	}
	const email = "user@example.com"
	first, firstToken := login(email)
	second, secondToken := login(email)
	other, otherToken := login("other@example.com")
	initial, ok := monitors.Snapshot(email)
	if !ok || initial.Owner != first.ID {
		t.Fatal("missing initial owner")
	}

	// A one-nanosecond retention exercises real expiry without waiting for
	// the application reconnect budget or changing production defaults.
	expire := func(token string, want session.Session) expiration {
		t.Helper()
		_, connection, err := registry.ReserveAttachment(token, session.TransportBearer, protocol.Version)
		if err != nil {
			t.Fatal(err)
		}
		if err := registry.ConfirmAttachment(connection); err != nil {
			t.Fatal(err)
		}
		if !registry.Detach(connection, time.Nanosecond) {
			t.Fatal("could not detach session")
		}
		select {
		case event := <-events:
			if event.session != want { t.Fatal("wrong expiration event") }
			return event
		case <-ctx.Done():
			t.Fatal("session did not expire")
			return expiration{}
		}
	}
	firstEvent := expire(firstToken, first)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, ok := expireMonitoredSession(cancelled, registry, &lifecycle, &monitors, firstEvent.session, firstEvent.deadline); ok {
		t.Fatal("cancelled expiry modified registry state")
	}
	removed, ok := expireMonitoredSession(ctx, registry, &lifecycle, &monitors, firstEvent.session, firstEvent.deadline)
	if !ok || removed != first {
		t.Fatal("unexpected first expiry")
	}
	current, ok := monitors.Snapshot(email)
	if !ok || current.Client != initial.Client || current.Owner != second.ID {
		t.Fatal("expiry failed to transfer ownership to the retained session")
	}
	secondEvent := expire(secondToken, second)
	removed, ok = expireMonitoredSession(ctx, registry, &lifecycle, &monitors, secondEvent.session, secondEvent.deadline)
	if !ok || removed != second {
		t.Fatal("unexpected second expiry")
	}
	if _, ok := monitors.Snapshot(email); ok {
		t.Fatal("expired final session retained its monitor")
	}
	if _, ok := monitors.Capabilities(email); ok {
		t.Fatal("expired final session retained its account capability cache")
	}
	select {
	case <-initial.Client.Done():
	case <-ctx.Done():
		t.Fatal("expired final session did not close its monitor")
	}
	if got, err := registry.Lookup(otherToken, session.TransportBearer, protocol.Version); err != nil || got != other {
		t.Fatal("expiry affected another account")
	}
	if monitor, ok := monitors.Snapshot(other.Email); !ok || monitor.Owner != other.ID {
		t.Fatal("expiry affected another account's monitor")
	}
	if _, ok := expireMonitoredSession(ctx, registry, &lifecycle, &monitors, secondEvent.session, secondEvent.deadline); ok {
		t.Fatal("repeat expiry was not idempotent")
	}
}

// Existing lifecycle tests exercise admission with a successful empty LIST
// and valid preference defaults. The real preference tests supply their own
// inventory and database fixtures.
func registerTestMonitoredLogin(ctx context.Context, db *sql.DB, cfg config.Config, registry *session.Registry,
	lifecycle *session.AccountLifecycle, monitors *monitoring.Accounts, email string, req protocol.LoginRequest,
	at time.Time, open func(context.Context) (*imapclient.Client, error), supervisor *monitorSupervisor) (session.Session, string, error) {
	_, domain, _ := strings.Cut(email, "@")
	cfg.Mail.Domains = maps.Clone(cfg.Mail.Domains)
	cfg.Mail.Domains[domain] = config.MailDomain{}
	cfg.AccountPreferences.PageSize = 50
	cfg.AccountPreferences.MessageFormat = "html"
	cfg.AccountPreferences.Sort.By = "date"
	cfg.AccountPreferences.Sort.Direction = "desc"
	got, err := registerMonitoredLogin(ctx, db, cfg, registry, lifecycle, monitors, email, req, at, open,
		func(context.Context) ([]*wireimap.ListData, error) {
			return []*wireimap.ListData{}, nil
		}, supervisor)
	return got.Session, got.Token, err
}

package server

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

func TestSessionExpirationReleasesExpiredSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	db := openLoginTestDB(t)
	s, err := newHTTPService(ctx, cfg, db, slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(ctx context.Context, _, _ string) (*imapclient.Client,error) { return loginTestMonitor(t,ctx) },
		func(session.Session,*imapclient.Client){},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){},
		func()bool{return false})
	if err != nil {t.Fatal(err)}
	defer func() {
		cancel()
		s.registry.StopExpiration()
		s.registry.WaitExpiration()
		s.supervisor.workers.Wait()
		if s.maintenanceDone != nil { <-s.maintenanceDone }
	}()
	expired:=make(chan []session.Session,4)
	if err:=s.startRuntimeMaintenance(testRuntimeBackups(t, db), 24*time.Hour, func(items []session.Session){expired<-items});err!=nil {t.Fatal(err)}
	req:=protocol.LoginRequest{Password:"password",SessionTransport:"bearer",ProtocolVersion:protocol.Version}
	login:=func(email string)(session.Session,string){
		t.Helper()
		who,token,err:=registerTestMonitoredLogin(ctx,db,cfg,s.registry,s.lifecycle,s.monitors,email,req,time.Now(),
			func(ctx context.Context)(*imapclient.Client,error){return loginTestMonitor(t,ctx)},s.supervisor)
		if err!=nil {t.Fatal(err)}
		return who,token
	}
	first,firstToken:=login("user@example.com")
	second,secondToken:=login("user@example.com")
	other,otherToken:=login("other@example.com")
	initial,ok:=s.monitors.Snapshot(first.Email)
	if !ok {t.Fatal("missing account monitor")}
	_,otherAttachment,err:=s.registry.ReserveAttachment(otherToken,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=s.registry.ConfirmAttachment(otherAttachment);err!=nil {t.Fatal(err)}
	expire:=func(token string){
		t.Helper()
		_,a,err:=s.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
		if err!=nil {t.Fatal(err)}
		if err:=s.registry.ConfirmAttachment(a);err!=nil {t.Fatal(err)}
		if !s.registry.Detach(a,time.Nanosecond){t.Fatal("detach failed")}
	}
	expire(firstToken)
	waitExpired:=func(want session.Session){
		t.Helper()
		select {
		case got:=<-expired:if len(got)!=1 || got[0]!=want {t.Fatalf("incorrect expiration: %v",got)}
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
	}
	waitExpired(first)
	current,ok:=s.monitors.Snapshot(first.Email)
	if !ok||current.Owner!=second.ID||current.Client!=initial.Client {t.Fatal("maintenance did not transfer monitor ownership")}
	expire(secondToken)
	waitExpired(second)
	if _,ok:=s.monitors.Snapshot(first.Email);ok {t.Fatal("final expired session retained monitor")}
	select {case <-initial.Client.Done():case <-ctx.Done():t.Fatal("monitor not closed")}
	if got,err:=s.registry.Lookup(otherToken,session.TransportBearer,protocol.Version);err!=nil||got!=other {t.Fatal("maintenance affected connected session")}
	if !s.registry.IsAttached(otherAttachment) {t.Fatal("maintenance detached active connection")}
	// Invalidated account sessions cannot be revived by reconnecting.
	for _,token:=range []string{firstToken,secondToken}{
		if _,_,err:=s.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession){t.Fatal("expired session accepted")}
	}
}

func TestLoginPruneInterval(t *testing.T) {
	if loginPruneInterval != 10*time.Minute { t.Fatal("unexpected login cleanup interval") }
	ctx,cancel:=context.WithCancel(context.Background())
	cancel()
	done:=make(chan struct{})
	go func(){defer close(done); (&loginProtection{}).runPruning(ctx,time.Hour)}()
	select {case <-done:case <-time.After(time.Second):t.Fatal("pruning did not stop")}
}

func TestInactiveClientPreferenceMaintenanceProtectsValidSessions(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	registry, err := session.NewRegistry(10)
	if err != nil { t.Fatal(err) }
	lifecycle := new(session.AccountLifecycle)
	at := time.UnixMilli(1000)
	cutoff := time.UnixMilli(5000)
	first, err := storage.RecordSuccessfulLogin(ctx, db, "first@example.com", "", at)
	if err != nil { t.Fatal(err) }
	other, err := storage.RecordSuccessfulLogin(ctx, db, "second@example.com", "", at)
	if err != nil { t.Fatal(err) }
	add := func(account int64, id string, stamp int64) {
		t.Helper()
		if _, err := db.ExecContext(ctx, "INSERT INTO client_preferences VALUES (?, ?, '{}', ?)", account, id, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"active", "retained", "expired", "unprotected", "Active", "pending"} {
		add(first, id, 1000)
	}
	add(first, "recent", 5001)
	add(first, "boundary", 5000)
	add(other, "active", 1000)
	register := func(id string) string {
		t.Helper()
		release, err := lifecycle.Acquire(ctx, "first@example.com")
		if err != nil { t.Fatal(err) }
		defer release()
		_, token, err := registry.Register(session.Identity{
			Email: "first@example.com", ClientID: id, Transport: session.TransportBearer,
			ProtocolVersion: protocol.Version,
		}, "password", 10, time.Hour, func() (int64, error) {
			return storage.RecordSuccessfulLogin(ctx, db, "first@example.com", id, at)
		})
		if err != nil { t.Fatal(err) }
		return token
	}
	attach := func(token string) session.Connection {
		t.Helper()
		_, attachment, err := registry.ReserveAttachment(token, session.TransportBearer, protocol.Version)
		if err != nil { t.Fatal(err) }
		if err := registry.ConfirmAttachment(attachment); err != nil { t.Fatal(err) }
		return attachment
	}
	attach(register("active"))
	if !registry.Detach(attach(register("retained")), time.Hour) { t.Fatal("detach retained session") }
	expired := register("expired")
	if !registry.Detach(attach(expired), time.Nanosecond) { t.Fatal("detach expired session") }
	if _, err := registry.Lookup(expired, session.TransportBearer, protocol.Version); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatal("expected expired session")
	}
	register("pending")
	deleted, err := cleanupInactiveClientPreferences(ctx, db, registry, lifecycle, cutoff)
	if err != nil || deleted != 4 { t.Fatalf("cleanup: %d, %v", deleted, err) }

	check := func(account int64, id string, want int) {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = ?", account, id).Scan(&count); err != nil || count != want {
			t.Fatalf("registration %d/%s = %d, want %d: %v", account, id, count, want, err)
		}
	}
	for _, id := range []string{"active", "retained", "pending", "recent", "boundary"} {
		check(first, id, 1)
	}
	for _, id := range []string{"expired", "unprotected", "Active"} {
		check(first, id, 0)
	}
	check(other, "active", 0)

	// A later pass may reclaim the preferences after their sessions end.
	registry.InvalidateAccount(first)
	deleted, err = cleanupInactiveClientPreferences(ctx, db, registry, lifecycle, cutoff)
	if err != nil || deleted != 3 { t.Fatalf("second cleanup: %d, %v", deleted, err) }
}

func TestInactiveClientPreferenceMaintenanceWaitsForAccountLease(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	registry, err := session.NewRegistry(1)
	if err != nil { t.Fatal(err) }
	lifecycle := new(session.AccountLifecycle)
	account, err := storage.RecordSuccessfulLogin(ctx, db, "user@example.com", "", time.UnixMilli(1000))
	if err != nil { t.Fatal(err) }
	if _, err := db.ExecContext(ctx, "INSERT INTO client_preferences VALUES (?, 'app', '{}', 1000)", account); err != nil {
		t.Fatal(err)
	}
	release, err := lifecycle.Acquire(ctx, "user@example.com")
	if err != nil { t.Fatal(err) }
	defer release()
	wait, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	deleted, err := cleanupInactiveClientPreferences(wait, db, registry, lifecycle, time.UnixMilli(5000))
	if deleted != 0 || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cleanup while lease held: %d, %v", deleted, err)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", account).Scan(&count); err != nil || count != 1 {
		t.Fatalf("registration lost while lease held: %d, %v", count, err)
	}
	release()
	deleted, err = cleanupInactiveClientPreferences(ctx, db, registry, lifecycle, time.UnixMilli(5000))
	if err != nil || deleted != 1 { t.Fatalf("cleanup after release: %d, %v", deleted, err) }
}

func TestInactiveClientPreferenceMaintenanceIsolatesDeletionFailure(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	registry, err := session.NewRegistry(1)
	if err != nil { t.Fatal(err) }
	lifecycle := new(session.AccountLifecycle)
	for _, item := range []struct{ email, client string }{
		{"first@example.com", "fail"}, {"second@example.com", "remove"},
	} {
		account, err := storage.RecordSuccessfulLogin(ctx, db, item.email, "", time.UnixMilli(1000))
		if err != nil { t.Fatal(err) }
		if _, err := db.ExecContext(ctx, "INSERT INTO client_preferences VALUES (?, ?, '{}', 1000)", account, item.client); err != nil { t.Fatal(err) }
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_cleanup BEFORE DELETE ON client_preferences
		WHEN OLD.client_id = 'fail' BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	deleted, err := cleanupInactiveClientPreferences(ctx, db, registry, lifecycle, time.UnixMilli(5000))
	if err == nil || deleted != 1 { t.Fatalf("cleanup: %d, %v", deleted, err) }
	var remaining string
	if err := db.QueryRowContext(ctx, "SELECT client_id FROM client_preferences").Scan(&remaining); err != nil || remaining != "fail" {
		t.Fatalf("remaining registration = %q: %v", remaining, err)
	}
}

// maintenanceLogSink captures complete slog records without an unsynchronized
// buffer read while the scheduler is running.
type maintenanceLogSink chan string

func (sink maintenanceLogSink) Write(p []byte) (int, error) {
	select {
	case sink <- string(p):
	default:
	}
	return len(p), nil
}

func TestInactiveClientPreferenceDailyWorker(t *testing.T) {
	if clientPreferenceCleanupInterval != 24*time.Hour {
		t.Fatal("unexpected inactivity cleanup cadence")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	cfg.ClientPreferences.InactivityRetentionDays = 2
	db := openLoginTestDB(t)
	logs := make(maintenanceLogSink, 32)
	s, err := newHTTPService(ctx, cfg, db, slog.New(slog.NewJSONHandler(logs, nil)),
		func(context.Context, string, string) (*imapclient.Client, error) {
			return nil, errors.New("unexpected IMAP access")
		},
		func(session.Session, *imapclient.Client) {},
		func(context.Context, session.Session, session.Connection, websocket.MessageType, []byte) {},
		func() bool { return false })
	if err != nil { t.Fatal(err) }
	defer s.cancelWorkers()
	now := time.Now().UTC()
	old := now.Add(-72 * time.Hour)
	recent := now.Add(-24 * time.Hour)
	for _, item := range []struct {
		email, client string
		lastLogin time.Time
	}{
		{"first@example.com", "fail", old},
		{"second@example.com", "remove", old},
		{"second@example.com", "retain", recent},
	} {
		account, err := storage.RecordSuccessfulLogin(ctx, db, item.email, "", now)
		if err != nil { t.Fatal(err) }
		if _, err := db.ExecContext(ctx, "INSERT INTO client_preferences VALUES (?, ?, '{}', ?)",
			account, item.client, item.lastLogin.UnixMilli()); err != nil { t.Fatal(err) }
	}
	if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_cleanup BEFORE DELETE ON client_preferences
		WHEN OLD.client_id = 'fail' BEGIN SELECT RAISE(ABORT, 'test failure'); END`); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runInactiveClientPreferenceCleanup(ctx, 20*time.Millisecond,
			time.Duration(cfg.ClientPreferences.InactivityRetentionDays)*24*time.Hour)
	}()
	defer func() { cancel(); <-done }()
	waitRemoved := func(id string) {
		t.Helper()
		for {
			var count int
			if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_preferences WHERE client_id = ?", id).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count == 0 { return }
			select {
			case <-ctx.Done(): t.Fatal("cleanup did not remove eligible client", id)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	// The first pass logs the failed delete but still removes the eligible
	// registration on the other account. Later ticks retry the failed one.
	waitRemoved("remove")
	if _, err := db.ExecContext(ctx, "DROP TRIGGER reject_cleanup"); err != nil { t.Fatal(err) }
	waitRemoved("fail")
	var failureLogged, successLogged bool
	for !failureLogged || !successLogged {
		select {
		case logged := <-logs:
			failureLogged = failureLogged || strings.Contains(logged, "inactive client preference cleanup failed")
			successLogged = successLogged || strings.Contains(logged, "inactive client preference cleanup completed")
		case <-ctx.Done():
			t.Fatal("missing scheduler logs")
		}
	}
	cancel()
	<-done
	var remaining string
	if err := db.QueryRow("SELECT client_id FROM client_preferences").Scan(&remaining); err != nil || remaining != "retain" {
		t.Fatalf("remaining registration = %q: %v", remaining, err)
	}
}

func TestRuntimeMaintenanceRejectsInvalidInactivityRetention(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	for _, days := range []int64{0, -1, 106752} {
		cfg := testHTTPServiceConfig()
		cfg.ClientPreferences.InactivityRetentionDays = days
		s, err := newHTTPService(ctx, cfg, db, slog.New(slog.NewJSONHandler(io.Discard, nil)),
			func(context.Context, string, string) (*imapclient.Client, error) {
				return nil, errors.New("unexpected IMAP access")
			},
			func(session.Session, *imapclient.Client) {},
			func(context.Context, session.Session, session.Connection, websocket.MessageType, []byte) {},
			func() bool { return false })
		if err != nil { t.Fatal(err) }
		err = s.startRuntimeMaintenance(testRuntimeBackups(t, db), 24*time.Hour, func([]session.Session) {})
		s.cancelWorkers()
		if err == nil || !strings.Contains(err.Error(), "client_preferences.inactivity_retention_days") || s.maintenanceDone != nil {
			t.Fatalf("invalid retention %d did not fail before starting workers: %v", days, err)
		}
	}
}

func testRuntimeBackups(t *testing.T, db *sql.DB) *storage.Backups {
	t.Helper()
	backups, err := storage.NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil { t.Fatal(err) }
	return backups
}

func TestRuntimeMaintenanceSchedulesAndJoinsSQLiteBackups(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	cfg.Server.ShutdownTimeoutSeconds = 3
	db := openLoginTestDB(t)
	logs := make(maintenanceLogSink, 32)
	s, err := newHTTPService(ctx, cfg, db, slog.New(slog.NewJSONHandler(logs, nil)),
		func(context.Context, string, string) (*imapclient.Client, error) {
			return nil, errors.New("unexpected IMAP access")
		},
		func(session.Session, *imapclient.Client) {},
		func(context.Context, session.Session, session.Connection, websocket.MessageType, []byte) {},
		func() bool { return false })
	if err != nil { t.Fatal(err) }
	defer func() {
		s.cancelWorkers()
		s.registry.StopExpiration()
		s.registry.WaitExpiration()
		if s.maintenanceDone != nil { <-s.maintenanceDone }
	}()
	dir := t.TempDir()
	backups, err := storage.NewBackups(db, dir, "automatic", "migration", 1)
	if err != nil { t.Fatal(err) }
	recovery, err := backups.Create(ctx, true)
	if err != nil { t.Fatal(err) }
	if _, err := storage.RecordSuccessfulLogin(ctx, db, "user@example.com", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.startRuntimeMaintenance(backups, 20*time.Millisecond, func([]session.Session) {}); err != nil {
		t.Fatal(err)
	}
	// The production path supplies the validated TOML interval in hours;
	// this test shortens only the internal interval to exercise an actual
	// published SQLite snapshot without waiting hours.
	backedUp := false
	for !backedUp {
		select {
		case logged := <-logs:
			backedUp = strings.Contains(logged, "scheduled database backup completed")
		case <-ctx.Done():
			t.Fatal("automatic backup did not complete")
		}
	}
	if err := s.shutdown(&http.Server{Handler: s.router}, func() {}, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	select {
	case <-s.maintenanceDone:
	default: t.Fatal("backup worker was not joined")
	}
	if _, err := os.Stat(recovery); err != nil { t.Fatalf("migration recovery point lost: %v", err) }
	entries, err := os.ReadDir(filepath.Join(dir, "automatic"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected automatic backup files: %v, %v", entries, err)
	}
	if !strings.HasPrefix(entries[0].Name(), "postela-backup-") {
		t.Fatalf("unexpected automatic backup name: %s", entries[0].Name())
	}
	snapshot, err := sql.Open("sqlite", filepath.Join(dir, "automatic", entries[0].Name()))
	if err != nil { t.Fatal(err) }
	defer snapshot.Close()
	var email string
	if err := snapshot.QueryRow("SELECT email FROM accounts").Scan(&email); err != nil || email != "user@example.com" {
		t.Fatalf("unexpected snapshot: %q, %v", email, err)
	}
}

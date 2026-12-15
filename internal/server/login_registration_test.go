package server

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func assertLoginRows(t *testing.T, db *sql.DB, want int, query string, args ...any) {
	t.Helper()
	var got int
	if err := db.QueryRow(query, args...).Scan(&got); err != nil || got != want {
		t.Fatalf("login row count = %d, want %d, error %v", got, want, err)
	}
}

func TestRegisterAuthenticatedLoginPersistsOnlyAdmittedAccounts(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 1
	registry, err := session.NewRegistry(2)
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.LoginRequest{
		Email: "user", Password: "password", ClientID: "Web",
		SessionTransport: "cookie", ProtocolVersion: protocol.Version,
	}
	email := "user@example.com"
	first, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(1000))
	if err != nil || first.AccountID <= 0 || first.Email != email || first.ClientID != "Web" || token == "" {
		t.Fatal("first login not admitted")
	}
	if got, err := registry.Lookup(token, session.TransportCookie, protocol.Version); err != nil || got != first {
		t.Fatal("committed account session not available")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts WHERE id = ? AND email = ? AND created_at = 1000 AND last_login_at = 1000", first.AccountID, email)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND display_name = '' AND is_default = 1", first.AccountID)
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM client_preferences")
	if _, err := db.Exec("INSERT INTO client_preferences VALUES (?, 'Web', '{}', 1000)", first.AccountID); err != nil {
		t.Fatal(err)
	}
	rejected, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(2000))
	if !errors.Is(err, session.ErrAccountSessionLimit) || token != "" || rejected != (session.Session{}) {
		t.Fatal("account limit not enforced")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 1000", first.AccountID)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND last_login_at = 1000", first.AccountID)
	if _, _, err := registerAuthenticatedLogin(ctx, db, cfg, registry, "other@example.com", req, time.UnixMilli(2000)); err != nil {
		t.Fatal(err)
	}
	rejected, token, err = registerAuthenticatedLogin(ctx, db, cfg, registry, "new@example.com", req, time.UnixMilli(3000))
	if !errors.Is(err, session.ErrGlobalSessionLimit) || token != "" || rejected != (session.Session{}) {
		t.Fatal("global limit not enforced")
	}
	assertLoginRows(t, db, 2, "SELECT COUNT(*) FROM accounts")
	assertLoginRows(t, db, 2, "SELECT COUNT(*) FROM sender_identities")
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM accounts WHERE email = 'new@example.com'")
	registry.Invalidate(first.ID)
	again, _, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(4000))
	if err != nil || again.AccountID != first.AccountID || again.ID == first.ID {
		t.Fatal("successful repeated login did not reuse persistent account")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts WHERE id = ? AND created_at = 1000 AND last_login_at = 4000", first.AccountID)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND last_login_at = 4000", first.AccountID)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ?", first.AccountID)
}

func TestRegisterAuthenticatedLoginRollsBackOnPersistenceFailure(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 1
	registry, err := session.NewRegistry(1)
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	email := "user@example.com"
	if _, err := db.Exec("CREATE TRIGGER reject_identity BEFORE INSERT ON sender_identities BEGIN SELECT RAISE(ABORT, 'test failure'); END"); err != nil {
		t.Fatal(err)
	}
	s, token, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(1000))
	if err == nil || token != "" || s != (session.Session{}) {
		t.Fatal("persistence failure published a session")
	}
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM accounts")
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM sender_identities")
	if _, err := db.Exec("DROP TRIGGER reject_identity"); err != nil {
		t.Fatal(err)
	}
	s, token, err = registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(2000))
	if err != nil || s.AccountID <= 0 || token == "" {
		t.Fatal("failed persistence consumed admission capacity")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts")
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM sender_identities")
}

func TestRegisterAuthenticatedLoginConcurrentGlobalAdmission(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 2
	registry, err := session.NewRegistry(1)
	if err != nil {
		t.Fatal(err)
	}
	req := protocol.LoginRequest{Password: "password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, email := range []string{"one@example.com", "two@example.com"} {
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			_, _, err := registerAuthenticatedLogin(ctx, db, cfg, registry, email, req, time.UnixMilli(1000))
			results <- err
		}(email)
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, session.ErrGlobalSessionLimit) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatal("concurrent admission exceeded or lost global capacity")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts")
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM sender_identities")
}

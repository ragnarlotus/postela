package storage

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

func openAccountTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db := openTestDatabase(t, "data/postela.sqlite", 4, 5000)
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := Migrate(context.Background(), b, slog.New(slog.NewJSONHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRecordSuccessfulLogin(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	at := time.UnixMilli(1000)
	id, err := RecordSuccessfulLogin(ctx, db, "user@example.com", "Web", at)
	if err != nil || id <= 0 {
		t.Fatalf("account=%d, err=%v", id, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = ? AND created_at = 1000 AND last_login_at = 1000", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND display_name = '' AND is_default = 1 AND reply_to IS NULL AND signature IS NULL", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences", 0)

	schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, 'Web', '{\"theme\":\"dark\"}', 1500), (?, 'web', '{}', 1500)", id, id)
	// Later logins must not reset a user-customized default identity.
	schemaExec(t, db, "UPDATE sender_identities SET display_name = 'First', reply_to = 'reply@example.com', signature = 'Custom' WHERE account_id = ? AND is_default = 1", id)
	again, err := RecordSuccessfulLogin(ctx, db, "user@example.com", "Web", time.UnixMilli(2000))
	if err != nil || again != id {
		t.Fatalf("repeated login account=%d, err=%v", again, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = ? AND created_at = 1000 AND last_login_at = 2000", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ?", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND display_name = 'First' AND reply_to = 'reply@example.com' AND signature = 'Custom' AND is_default = 1", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'Web' AND last_login_at = 2000 AND preferences = '{\"theme\":\"dark\"}'", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'web' AND last_login_at = 1500", 1, id)
	for _, clientID := range []string{"", "unregistered"} {
		if _, err := RecordSuccessfulLogin(ctx, db, "user@example.com", clientID, time.UnixMilli(3000)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RecordSuccessfulLogin(ctx, db, "user@example.com", "Web", time.UnixMilli(1700)); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 3000", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'Web' AND last_login_at = 2000", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences", 2)
}

func TestConcurrentFirstLoginsCreateOneAccountAndIdentity(t *testing.T) {
	db := openAccountTestDB(t)
	const workers = 8
	type outcome struct {
		id int64
		err error
	}
	results := make(chan outcome, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			id, err := RecordSuccessfulLogin(context.Background(), db, "concurrent@example.com", "", time.UnixMilli(int64(1000+i)))
			results <- outcome{id, err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	var id int64
	for r := range results {
		if r.err != nil || r.id <= 0 {
			t.Fatalf("concurrent login: %d, %v", r.id, r.err)
		}
		if id != 0 && id != r.id {
			t.Fatal("duplicate account IDs")
		}
		id = r.id
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 1007", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts", 1)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1 AND display_name = '' AND reply_to IS NULL AND signature IS NULL", 1, id)
}

func TestRecordSuccessfulLoginRollsBackOnIdentityFailure(t *testing.T) {
	db := openAccountTestDB(t)
	schemaExec(t, db, "CREATE TRIGGER reject_identity BEFORE INSERT ON sender_identities BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	id, err := RecordSuccessfulLogin(context.Background(), db, "user@example.com", "", time.UnixMilli(1000))
	if err == nil || id != 0 {
		t.Fatalf("expected registration failure: %d, %v", id, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts", 0)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities", 0)
}

func TestRecordSuccessfulLoginRollsBackOnClientUpdateFailure(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	id, err := RecordSuccessfulLogin(ctx, db, "user@example.com", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, 'Web', '{}', 1000)", id)
	schemaExec(t, db, "CREATE TRIGGER reject_client_update BEFORE UPDATE ON client_preferences BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	if _, err := RecordSuccessfulLogin(ctx, db, "user@example.com", "Web", time.UnixMilli(2000)); err == nil {
		t.Fatal("expected login update failure")
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 1000", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND last_login_at = 1000", 1, id)
}

func TestDeleteAccountCascadesAndRollsBackOnFailure(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	for i, email := range []string{"one@example.com", "two@example.com"} {
		id, err := RecordSuccessfulLogin(ctx, db, email, "", time.UnixMilli(1000))
		if err != nil {
			t.Fatal(err)
		}
		contactID := int64(i+1)
		schemaExec(t, db, "INSERT INTO contacts (id, account_id, name) VALUES (?, ?, 'Contact')", contactID, id)
		schemaExec(t, db, "INSERT INTO contact_emails VALUES (?, 'contact@example.com')", contactID)
		schemaExec(t, db, "INSERT INTO contact_phones VALUES (?, '123')", contactID)
		schemaExec(t, db, "INSERT INTO trusted_senders (account_id, email) VALUES (?, 'sender@example.com')", id)
		schemaExec(t, db, "INSERT INTO user_preferences VALUES (?, '{}')", id)
		schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, 'Web', '{}', 1000)", id)
	}
	tables := []string{"accounts", "sender_identities", "contacts", "contact_emails", "contact_phones", "trusted_senders", "user_preferences", "client_preferences"}
	schemaExec(t, db, "CREATE TRIGGER reject_delete AFTER DELETE ON accounts BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	if err := DeleteAccount(ctx, db, 1); err == nil {
		t.Fatal("expected deletion failure")
	}
	for _, table := range tables {
		schemaCount(t, db, "SELECT COUNT(*) FROM "+table, 2)
	}
	schemaExec(t, db, "DROP TRIGGER reject_delete")
	if err := DeleteAccount(ctx, db, 1); err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		schemaCount(t, db, "SELECT COUNT(*) FROM "+table, 1)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts WHERE id = 2 AND email = 'two@example.com'", 1)
	for _, table := range []string{"sender_identities", "contacts", "trusted_senders", "user_preferences", "client_preferences"} {
		schemaCount(t, db, "SELECT COUNT(*) FROM "+table+" WHERE account_id = 2", 1)
	}
	for _, table := range []string{"contact_emails", "contact_phones"} {
		schemaCount(t, db, "SELECT COUNT(*) FROM "+table+" WHERE contact_id = 2", 1)
	}
	if err := DeleteAccount(ctx, db, 1); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing account deletion: %v", err)
	}
}

package storage

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"

	"modernc.org/sqlite"
)

func schemaExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func schemaConstraint(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	_, err := db.Exec(query)
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code()&255 != 19 {
		t.Fatalf("expected constraint violation for %s, got %v", query, err)
	}
}

func schemaCount(t *testing.T, db *sql.DB, query string, want int, args ...any) {
	t.Helper()
	var count int
	if err := db.QueryRow(query, args...).Scan(&count); err != nil || count != want {
		t.Fatalf("%s: got %d, want %d, err=%v", query, count, want, err)
	}
}

func TestInitialSchema(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	if err := Migrate(ctx, b, logger); err != nil {
		t.Fatal(err)
	}
	if migrationVersion(t, db) != 1 {
		t.Fatal("expected schema version 1")
	}
	tables := []string{"accounts", "sender_identities", "contacts", "contact_emails", "contact_phones", "trusted_senders", "user_preferences", "client_preferences"}
	schemaCount(t, db, "SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%'", len(tables))
	for _, table := range tables {
		schemaCount(t, db, "SELECT COUNT(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", 1, table)
	}
	schemaExec(t, db, "INSERT INTO accounts VALUES (1, 'one@example.com', 1000, 2000), (2, 'two@example.com', 1000, 2000)")
	schemaConstraint(t, db, "INSERT INTO accounts VALUES (3, 'one@example.com', 1000, 2000)")
	schemaExec(t, db, "INSERT INTO sender_identities (id, account_id, display_name, is_default) VALUES (1, 1, 'First', 1), (2, 1, 'Second', 0), (3, 2, 'Other', 1)")
	schemaConstraint(t, db, "UPDATE sender_identities SET is_default = 1 WHERE id = 2")
	schemaConstraint(t, db, "UPDATE sender_identities SET is_default = 2 WHERE id = 2")
	schemaConstraint(t, db, "INSERT INTO sender_identities (account_id, display_name) VALUES (99, 'Orphan')")
	schemaExec(t, db, "INSERT INTO contacts (id, account_id, name) VALUES (1, 1, 'Łukasz'), (2, 2, 'łukasz'), (3, 1, 'Jose'), (4, 1, 'José')")
	schemaConstraint(t, db, "INSERT INTO contacts (account_id, name) VALUES (1, 'ŁUKASZ')")
	schemaExec(t, db, "UPDATE contacts SET name = 'ŁUKASZ' WHERE id = 1")
	schemaConstraint(t, db, "INSERT INTO contacts (account_id, name) VALUES (99, 'Orphan')")
	schemaExec(t, db, "INSERT INTO contact_emails VALUES (1, 'shared@example.com'), (2, 'shared@example.com'), (3, 'shared@example.com'), (4, 'four@example.com')")
	schemaConstraint(t, db, "INSERT INTO contact_emails VALUES (1, 'SHARED@example.com')")
	schemaConstraint(t, db, "INSERT INTO contact_emails VALUES (99, 'orphan@example.com')")
	schemaExec(t, db, "INSERT INTO contact_phones VALUES (1, '123'), (2, '123'), (3, '456')")
	schemaConstraint(t, db, "INSERT INTO contact_phones VALUES (1, '123')")
	schemaConstraint(t, db, "INSERT INTO contact_phones VALUES (99, '123')")
	schemaExec(t, db, "INSERT INTO trusted_senders VALUES (1, 1, 'sender@example.com'), (2, 2, 'SENDER@example.com')")
	schemaConstraint(t, db, "INSERT INTO trusted_senders (account_id, email) VALUES (1, 'SENDER@example.com')")
	schemaConstraint(t, db, "INSERT INTO trusted_senders (account_id, email) VALUES (99, 'orphan@example.com')")
	schemaExec(t, db, "INSERT INTO user_preferences VALUES (1, '{}'), (2, '{}')")
	schemaConstraint(t, db, "INSERT INTO user_preferences VALUES (1, '{}')")
	schemaConstraint(t, db, "INSERT INTO user_preferences VALUES (99, '{}')")
	schemaConstraint(t, db, "UPDATE user_preferences SET preferences = '[]' WHERE account_id = 1")
	json := `{"Key":true,"key":null,"n":1.5,"arr":[1],"obj":{"nested":false},"text":"value"}`
	schemaExec(t, db, "INSERT INTO client_preferences VALUES (1, 'Web', ?, 2000), (1, 'web', '{}', 2000), (2, 'Web', '{}', 2000)", json)
	schemaConstraint(t, db, "INSERT INTO client_preferences VALUES (1, 'Web', '{}', 2000)")
	schemaConstraint(t, db, "INSERT INTO client_preferences VALUES (99, 'Web', '{}', 2000)")
	schemaConstraint(t, db, "UPDATE client_preferences SET preferences = 'null' WHERE account_id = 1 AND client_id = 'Web'")
	var saved string
	if err := db.QueryRow("SELECT preferences FROM client_preferences WHERE account_id = 1 AND client_id = 'Web'").Scan(&saved); err != nil || saved != json {
		t.Fatalf("JSON not preserved: %q, %v", saved, err)
	}
	if err := Migrate(ctx, b, logger); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM accounts", 2)
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected recovery files: %v, %v", entries, err)
	}
	schemaExec(t, db, "DELETE FROM contacts WHERE id = 3")
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_emails WHERE contact_id = 3", 0)
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_phones WHERE contact_id = 3", 0)
	schemaExec(t, db, "DELETE FROM accounts WHERE id = 1")
	for _, table := range tables {
		schemaCount(t, db, "SELECT COUNT(*) FROM "+table, 1)
	}
	path, err := b.Create(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if migrationVersion(t, snapshot) != 1 {
		t.Fatal("snapshot has wrong schema version")
	}
	var integrity string
	if err := snapshot.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("snapshot integrity: %q, %v", integrity, err)
	}
	schemaCount(t, snapshot, "SELECT COUNT(*) FROM pragma_foreign_key_check", 0)
	schemaCount(t, snapshot, "SELECT COUNT(*) FROM accounts WHERE id = 2", 1)
}

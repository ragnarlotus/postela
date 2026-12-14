package storage

import (
	"bytes"
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func migrationVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var version int
	if err := db.QueryRow("PRAGMA main.user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func TestMigrateAppliesPendingBatchAndSkipsCurrentVersion(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 1, 5000)
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	previous := createAt(t, b, true, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	automatic := createAt(t, b, false, time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC))
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	migrations := []string{
		"CREATE TABLE example (id INTEGER PRIMARY KEY); INSERT INTO example VALUES (1)",
		"ALTER TABLE example ADD COLUMN name TEXT",
		"UPDATE example SET name = 'migrated' WHERE id = 1",
	}
	if err := migrate(ctx, b, migrations, logger); err != nil {
		t.Fatal(err)
	}
	if version := migrationVersion(t, db); version != 3 {
		t.Fatalf("version=%d, want 3", version)
	}
	var name string
	if err := db.QueryRow("SELECT name FROM example WHERE id = 1").Scan(&name); err != nil || name != "migrated" {
		t.Fatalf("name=%q, err=%v", name, err)
	}
	// Re-running the same batch would fail on CREATE TABLE if it were not skipped.
	if err := migrate(ctx, b, migrations, logger); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(previous) {
		t.Fatalf("unexpected recovery files: %v, %v", entries, err)
	}
	if _, err := os.Stat(automatic); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateFailureRollsBackEntireBatchAndKeepsSnapshot(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	if _, err := db.Exec("CREATE TABLE example (id INTEGER PRIMARY KEY); INSERT INTO example VALUES (1); PRAGMA main.user_version = 1"); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	migrations := []string{
		"CREATE TABLE example (id INTEGER PRIMARY KEY)",
		"CREATE TABLE added (id INTEGER PRIMARY KEY); INSERT INTO example VALUES (2)",
		"INSERT INTO example VALUES (1)",
	}
	if err := migrate(ctx, b, migrations, logger); err == nil || !strings.Contains(err.Error(), "apply migration 3") {
		t.Fatalf("expected migration 3 failure, got %v", err)
	}
	if version := migrationVersion(t, db); version != 1 {
		t.Fatalf("rollback version=%d, want 1", version)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM example").Scan(&count); err != nil || count != 1 {
		t.Fatalf("rollback rows=%d, err=%v", count, err)
	}
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_schema WHERE name = 'added'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rollback schema count=%d, err=%v", count, err)
	}
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected one recovery snapshot, got %v, %v", entries, err)
	}
	path := filepath.Join(b.preMigrationDirectory, entries[0].Name())
	snapshot, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	if version := migrationVersion(t, snapshot); version != 1 {
		t.Fatalf("snapshot version=%d, want 1", version)
	}
	if err := snapshot.QueryRow("SELECT COUNT(*) FROM example").Scan(&count); err != nil || count != 1 {
		t.Fatalf("snapshot rows=%d, err=%v", count, err)
	}
	if !strings.Contains(output.String(), "database migration failed") || !strings.Contains(output.String(), "ERROR") {
		t.Fatalf("missing migration diagnostics: %s", output.String())
	}
}

func TestMigrateRejectsUnsupportedSchemaWithoutBackup(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 1, 5000)
	if _, err := db.Exec("PRAGMA main.user_version = 2"); err != nil {
		t.Fatal(err)
	}
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	if err := migrate(context.Background(), b, []string{"CREATE TABLE example (id INTEGER PRIMARY KEY)"}, logger); err == nil {
		t.Fatal("newer schema accepted")
	}
	if version := migrationVersion(t, db); version != 2 {
		t.Fatalf("version=%d, want 2", version)
	}
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected backup files: %v, %v", entries, err)
	}
}

func TestMigrateDoesNotChangeSchemaWhenBackupFails(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 1, 5000)
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(b.preMigrationDirectory); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	if err := migrate(context.Background(), b, []string{"CREATE TABLE example (id INTEGER PRIMARY KEY)"}, logger); err == nil {
		t.Fatal("migration continued without a backup")
	}
	if version := migrationVersion(t, db); version != 0 {
		t.Fatalf("version=%d, want 0", version)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_schema WHERE name = 'example'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected schema change: %d, %v", count, err)
	}
	if !strings.Contains(output.String(), "ERROR") || !strings.Contains(output.String(), "pre-migration backup") {
		t.Fatalf("missing backup diagnostics: %s", output.String())
	}
}

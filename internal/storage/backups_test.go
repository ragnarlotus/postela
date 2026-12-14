package storage

import (
	"bytes"
	"context"
	"database/sql"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func createAt(t *testing.T, b *Backups, migration bool, at time.Time) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	path, err := b.create(context.Background(), migration, at)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBackupCommittedWALSnapshot(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 4, 5000)
	if _, err := db.ExecContext(ctx, "CREATE TABLE example (id INTEGER PRIMARY KEY); INSERT INTO example VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO example VALUES (2)"); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	b, err := NewBackups(db, dir, "backups/automatic", "backups/pre-migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 14, 12, 0, 0, time.FixedZone("CET", 3600))
	path := createAt(t, b, false, at)
	if path != filepath.Join(dir, "backups", "automatic", "postela-backup-20261214T131200Z.sqlite") {
		t.Fatalf("unexpected backup path: %s", path)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	// Opening the snapshot directly verifies that it contains the committed
	// WAL state without needing the original database or its auxiliary files.
	snapshot, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var count, id int
	if err := snapshot.QueryRow("SELECT COUNT(*), MIN(id) FROM example").Scan(&count, &id); err != nil || count != 1 || id != 1 {
		t.Fatalf("unexpected snapshot: count=%d id=%d err=%v", count, id, err)
	}
	var integrity string
	if err := snapshot.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("snapshot integrity: %q, %v", integrity, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0077 != 0 {
		t.Fatal("backup permissions are too permissive")
	}
}

func TestBackupRetentionAndMigrationCleanup(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := t.TempDir()
	b, err := NewBackups(db, dir, "backups/automatic", "backups/pre-migration", 2)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	recovery := createAt(t, b, true, at)
	anotherRecovery := createAt(t, b, true, at.Add(time.Second))
	first := createAt(t, b, false, at.Add(time.Second))
	second := createAt(t, b, false, at.Add(2*time.Second))
	if recovery != filepath.Join(dir, "backups", "pre-migration", "postela-pre-migration-20261214T120000Z.sqlite") {
		t.Fatalf("unexpected migration path: %s", recovery)
	}
	unrelated := filepath.Join(b.automaticDirectory, "other.sqlite")
	// Even a migration-shaped filename in the automatic directory must
	// never be selected by automatic retention.
	misplaced := filepath.Join(b.automaticDirectory, "postela-pre-migration-20200101T000000Z.sqlite")
	for _, path := range []string{unrelated, misplaced} {
		if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	restarted, err := NewBackups(db, dir, "backups/automatic", "backups/pre-migration", 2)
	if err != nil {
		t.Fatal(err)
	}
	third := createAt(t, restarted, false, at.Add(3*time.Second))
	for _, path := range []string{recovery, anotherRecovery, second, third, unrelated, misplaced} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("old scheduled backup retained: %v", err)
	}
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 2 {
		t.Fatalf("unexpected migration directory contents: %v, %v", entries, err)
	}
	// Creating another migration snapshot must not prune automatic backups.
	successful := createAt(t, restarted, true, at.Add(4*time.Second))
	if err := restarted.DeleteMigrationBackup(second); err == nil {
		t.Fatal("automatic backup accepted for migration cleanup")
	}
	if err := restarted.DeleteMigrationBackup(misplaced); err == nil {
		t.Fatal("migration backup outside its directory accepted for cleanup")
	}
	if err := restarted.DeleteMigrationBackup(successful); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(successful); !os.IsNotExist(err) {
		t.Fatalf("successful migration backup retained: %v", err)
	}
	for _, path := range []string{recovery, anotherRecovery, second, third, unrelated, misplaced} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFailedBackupPreservesExistingCopies(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := t.TempDir()
	b, err := NewBackups(db, dir, "backups/automatic", "backups/pre-migration", 2)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	first := createAt(t, b, false, at)
	second := createAt(t, b, false, at.Add(time.Second))
	original, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.create(context.Background(), false, at.Add(time.Second)); err == nil {
		t.Fatal("filename collision was accepted")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.create(context.Background(), false, at.Add(2*time.Second)); err == nil {
		t.Fatal("backup from a closed database was accepted")
	}
	for _, path := range []string{first, second} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	after, err := os.ReadFile(second)
	if err != nil || !bytes.Equal(original, after) {
		t.Fatal("existing backup was overwritten")
	}
	entries, err := os.ReadDir(b.automaticDirectory)
	if err != nil || len(entries) != 2 {
		t.Fatalf("failed backup left unexpected files: %v, %v", entries, err)
	}
}

func TestBackupRejectsUnprotectedDirectory(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := filepath.Join(t.TempDir(), "backups")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, paths := range [][2]string{{dir, "migration"}, {"automatic", dir}} {
		if _, err := NewBackups(db, t.TempDir(), paths[0], paths[1], 7); err == nil {
			t.Fatal("unprotected backup directory accepted")
		}
	}
}

func TestScheduledBackupFailureIsLoggedAndSchedulerContinues(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	b, err := NewBackups(db, t.TempDir(), "backups/automatic", "backups/pre-migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var output bytes.Buffer
	// The logger runs in the scheduler goroutine; cancel after two failures
	// to prove one failure does not stop future scheduled attempts.
	writer := &cancelAfterLogs{buffer: &output, cancel: cancel, remaining: 2}
	logger := slog.New(slog.NewJSONHandler(writer, nil))
	if err := b.Run(ctx, 10*time.Millisecond, logger); err != nil {
		t.Fatal(err)
	}
	if strings.Count(output.String(), "scheduled database backup failed") < 2 {
		t.Fatalf("expected repeated failure diagnostics: %s", output.String())
	}
}

type cancelAfterLogs struct {
	buffer    *bytes.Buffer
	cancel    context.CancelFunc
	remaining int
}

func (w *cancelAfterLogs) Write(p []byte) (int, error) {
	n, err := w.buffer.Write(p)
	w.remaining--
	if w.remaining == 0 {
		w.cancel()
	}
	return n, err
}

func TestBackupRejectsSameDirectory(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := t.TempDir()
	automatic := filepath.Join(dir, "automatic")
	if err := os.Mkdir(automatic, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(automatic, alias); err != nil {
		t.Fatal(err)
	}
	for _, migration := range []string{"automatic", automatic, alias} {
		if _, err := NewBackups(db, dir, "automatic", migration, 7); err == nil {
			t.Fatal("same backup directory accepted")
		}
	}
}

func TestMigrationBackupFailurePreservesExistingCopies(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	b, err := NewBackups(db, t.TempDir(), "automatic", "migration", 1)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	recovery := createAt(t, b, true, at)
	automatic := createAt(t, b, false, at)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.create(context.Background(), true, at.Add(time.Second)); err == nil {
		t.Fatal("backup from closed database accepted")
	}
	for _, path := range []string{recovery, automatic} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(b.preMigrationDirectory)
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed migration backup left unexpected files: %v, %v", entries, err)
	}
}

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
	b, err := NewBackups(db, dir, "backups", 7)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 14, 12, 0, 0, time.FixedZone("CET", 3600))
	path := createAt(t, b, false, at)
	if path != filepath.Join(dir, "backups", "postela-backup-20261214T131200Z.sqlite") {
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

func TestBackupRetentionProtectsMigrationAcrossRestart(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := t.TempDir()
	b, err := NewBackups(db, dir, "backups", 2)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	recovery := createAt(t, b, true, at)
	first := createAt(t, b, false, at.Add(time.Second))
	second := createAt(t, b, false, at.Add(2*time.Second))
	unrelated := filepath.Join(b.directory, "other.sqlite")
	if err := os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted, err := NewBackups(db, dir, "backups", 2)
	if err != nil {
		t.Fatal(err)
	}
	third := createAt(t, restarted, false, at.Add(3*time.Second))
	for _, path := range []string{recovery, recovery+pendingSuffix, second, third, unrelated} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("old scheduled backup retained: %v", err)
	}
	if err := restarted.ReleaseMigrationBackup(recovery); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{recovery, recovery+pendingSuffix} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("resolved old recovery point retained: %v", err)
		}
	}
}

func TestFailedBackupPreservesExistingCopies(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	dir := t.TempDir()
	b, err := NewBackups(db, dir, "backups", 2)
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
	entries, err := os.ReadDir(b.directory)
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
	if _, err := NewBackups(db, dir, ".", 7); err == nil {
		t.Fatal("unprotected backup directory accepted")
	}
}

func TestScheduledBackupFailureIsLoggedAndSchedulerContinues(t *testing.T) {
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	b, err := NewBackups(db, t.TempDir(), "backups", 7)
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

package storage

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"modernc.org/sqlite"
)

func openTestDatabase(t *testing.T, path string, maxConnections, busyTimeoutMS int64) *sql.DB {
	t.Helper()
	db, err := Open(context.Background(), t.TempDir(), path, maxConnections, busyTimeoutMS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestOpenPoolAndConnectionPragmas(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela #?.sqlite", 4, 5000)
	if db.Stats().MaxOpenConnections != 4 {
		t.Fatal("configured pool limit was not applied")
	}
	// Hold all four leases so database/sql must create distinct connections.
	for i := 0; i < 4; i++ {
		conn, err := db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var foreignKeys, busy int
		var journal string
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
			t.Fatalf("foreign_keys: %d, %v", foreignKeys, err)
		}
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busy); err != nil || busy != 5000 {
			t.Fatalf("busy_timeout: %d, %v", busy, err)
		}
		if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
			t.Fatalf("journal_mode: %q, %v", journal, err)
		}
	}
	if db.Stats().InUse != 4 {
		t.Fatal("expected four physical connections in use")
	}
	wait, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if conn, err := db.Conn(wait); !errors.Is(err, context.DeadlineExceeded) {
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("expected pool acquisition timeout, got %v", err)
	}
}

func TestOpenPersistsDataAndProtectsFiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "data", "postela.sqlite")
	db := openTestDatabase(t, path, 4, 5000)
	if _, err := db.ExecContext(ctx, "CREATE TABLE example (id INTEGER PRIMARY KEY); INSERT INTO example VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{filepath.Dir(path), path, path + "-wal", path + "-shm"} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatalf("group or other access to %s", name)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTestDatabase(t, path, 4, 5000)
	var count int
	if err := reopened.QueryRowContext(ctx, "SELECT COUNT(*) FROM example").Scan(&count); err != nil || count != 1 {
		t.Fatalf("persistent rows: %d, %v", count, err)
	}
}

func TestOpenForeignKeysAndBusyHandling(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 2, 100)
	if _, err := db.ExecContext(ctx, "CREATE TABLE parent (id INTEGER PRIMARY KEY); CREATE TABLE child (parent_id INTEGER REFERENCES parent(id)); INSERT INTO parent VALUES (1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO child VALUES (99)"); err == nil {
		t.Fatal("foreign key violation was accepted")
	}
	writer, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err := writer.ExecContext(ctx, "INSERT INTO parent VALUES (2)"); err != nil {
		t.Fatal(err)
	}
	// WAL allows a second physical connection to read the committed state
	// while the first connection holds an uncommitted write transaction.
	var count int
	if err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM parent").Scan(&count); err != nil || count != 1 {
		t.Fatalf("concurrent read: %d, %v", count, err)
	}
	started := time.Now()
	_, err = db.ExecContext(ctx, "INSERT INTO parent VALUES (3)")
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) || sqliteErr.Code()&255 != 5 {
		t.Fatalf("expected SQLITE_BUSY, got %v", err)
	}
	if time.Since(started) < 70*time.Millisecond {
		t.Fatal("write failed without respecting busy timeout")
	}
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO parent VALUES (3)"); err != nil {
		t.Fatalf("write after lock release: %v", err)
	}
}

func TestOpenRejectsInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		path string
		max, busy int64
	}{
		{"", 4, 5000},
		{"data/postela.sqlite", 0, 5000},
		{"data/postela.sqlite", 4, 0},
		{"data/postela.sqlite", 1 << 31, 5000},
		{"data/postela.sqlite", 4, 1 << 31},
	} {
		db, err := Open(context.Background(), t.TempDir(), tc.path, tc.max, tc.busy)
		if err == nil {
			db.Close()
			t.Fatal("invalid configuration accepted")
		}
	}
}

func TestOpenRejectsUnprotectedDataDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(context.Background(), dir, "postela.sqlite", 4, 5000)
	if err == nil {
		db.Close()
		t.Fatal("unprotected data directory accepted")
	}
	if _, err := os.Stat(filepath.Join(dir, "postela.sqlite")); !os.IsNotExist(err) {
		t.Fatalf("database created in unprotected directory: %v", err)
	}
}

func TestOpenResolvesRelativePathAgainstConfigDirectory(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(context.Background(), dir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := os.Stat(filepath.Join(dir, "data", "postela.sqlite")); err != nil {
		t.Fatal(err)
	}
}

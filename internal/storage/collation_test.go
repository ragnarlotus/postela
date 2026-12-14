package storage

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
)

func TestUnicodeNoCase(t *testing.T) {
	tests := []struct {
		left, right string
		equal       bool
	}{
		{"Oscar", "OSCAR", true},
		{"Álvaro", "álvaro", true},
		{"Łukasz", "łukasz", true},
		{"François", "FRANÇOIS", true},
		{"Σ", "ς", true},
		{"ς", "σ", true},
		{"K", "K", true},
		{"ẞ", "ß", true},
		{"José", "Jose", false},
		{"ç", "c", false},
		{"ô", "o", false},
		{"Ł", "L", false},
		{"ß", "ss", false},
		{"", "", true},
		{"a", "ab", false},
	}
	for _, tc := range tests {
		got := compareUnicodeNoCase(tc.left, tc.right)
		if (got == 0) != tc.equal || (got == 0) != strings.EqualFold(tc.left, tc.right) {
			t.Errorf("compare(%q, %q) = %d, want equal=%v", tc.left, tc.right, got, tc.equal)
		}
		if reverse := compareUnicodeNoCase(tc.right, tc.left); reverse != -got {
			t.Errorf("asymmetric comparison of %q and %q", tc.left, tc.right)
		}
	}
}

func TestUnicodeNoCaseConnectionsAndBackup(t *testing.T) {
	ctx := context.Background()
	db := openTestDatabase(t, "data/postela.sqlite", 2, 5000)
	first, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	if _, err := first.ExecContext(ctx, "CREATE TABLE names (id INTEGER PRIMARY KEY, account_id INTEGER NOT NULL, name TEXT NOT NULL COLLATE UNICODE_NOCASE, UNIQUE(account_id, name))"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Łukasz", "José", "Jose"} {
		if _, err := first.ExecContext(ctx, "INSERT INTO names (account_id, name) VALUES (1, ?)", name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := second.ExecContext(ctx, "INSERT INTO names (account_id, name) VALUES (1, 'łukasz')"); err == nil {
		t.Fatal("duplicate case variant accepted on second connection")
	}
	if _, err := second.ExecContext(ctx, "INSERT INTO names (account_id, name) VALUES (2, 'łukasz')"); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := second.QueryRowContext(ctx, "SELECT name FROM names WHERE account_id = 1 AND name = 'ŁUKASZ'").Scan(&name); err != nil || name != "Łukasz" {
		t.Fatalf("case-insensitive lookup: %q, %v", name, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}

	backups, err := NewBackups(db, t.TempDir(), "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	path, err := backups.Create(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var integrity string
	if err := snapshot.QueryRow("PRAGMA integrity_check").Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("snapshot integrity: %q, %v", integrity, err)
	}
	var count int
	if err := snapshot.QueryRow("SELECT COUNT(*) FROM names WHERE name = 'łukasz'").Scan(&count); err != nil || count != 2 {
		t.Fatalf("snapshot case-insensitive lookup: count=%d, err=%v", count, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

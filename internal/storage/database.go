package storage

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

// Open initializes the persistent SQLite connection pool. Relative paths
// are resolved against configDir (the directory containing config.default.toml).
// The caller owns the returned pool and must close it on shutdown. Schema
// migrations and backups are separate from opening the database.
func Open(ctx context.Context, configDir, path string, maxConnections, busyTimeoutMS int64) (*sql.DB, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("database.path: must not be empty")
	}
	if maxConnections < 1 || maxConnections > math.MaxInt32 {
		return nil, fmt.Errorf("database.max_connections: must be between 1 and %d", math.MaxInt32)
	}
	if busyTimeoutMS < 1 || busyTimeoutMS > math.MaxInt32 {
		return nil, fmt.Errorf("database.busy_timeout_ms: must be between 1 and %d", math.MaxInt32)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(configDir, path)
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}
	dir := filepath.Dir(absolute)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("inspect database directory: %w", err)
	}
	if info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("database directory: group and other permissions must be removed")
	}
	// Pre-create new databases with owner-only permissions. Never truncate
	// an existing database or silently change its permissions.
	for _, name := range []string{absolute, absolute + "-wal", absolute + "-shm"} {
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("inspect database file: %w", err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, fmt.Errorf("database file: must be a regular file with owner-only permissions")
		}
	}
	file, err := os.OpenFile(absolute, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open database file: %w", err)
	}
	if err := file.Close(); err != nil {
		return nil, fmt.Errorf("close database file: %w", err)
	}

	uriPath := filepath.ToSlash(absolute)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	u := url.URL{Scheme: "file", Path: uriPath}
	query := u.Query()
	// These pragmas are applied by the driver to every physical connection,
	// including connections created later by database/sql.
	query.Add("_pragma", "foreign_keys(1)")
	query.Add("_pragma", "busy_timeout("+strconv.FormatInt(busyTimeoutMS, 10)+")")
	u.RawQuery = query.Encode()

	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, fmt.Errorf("create SQLite pool: %w", err)
	}
	db.SetMaxOpenConns(int(maxConnections))
	db.SetMaxIdleConns(int(maxConnections))

	// WAL persists in the database itself. Set it before exposing the pool.
	var journal string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&journal); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enable SQLite WAL: %w", err)
	}
	if journal != "wal" {
		_ = db.Close()
		return nil, fmt.Errorf("SQLite did not enable WAL mode")
	}
	return db, nil
}

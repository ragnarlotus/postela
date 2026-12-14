package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const backupTimeFormat = "20060102T150405Z"

const (
	scheduledPrefix = "postela-backup-"
	migrationPrefix = "postela-pre-migration-"
	pendingSuffix   = ".pending"
)

// Backups serializes backup creation, publication and retention within Postela.
// A pre-migration backup remains protected by a persistent marker until the
// migration or recovery outcome is explicitly resolved.
type Backups struct {
	db        *sql.DB
	directory string
	maxFiles  int64
	mu        sync.Mutex
}

func NewBackups(db *sql.DB, configDir, directory string, maxFiles int64) (*Backups, error) {
	if db == nil || strings.TrimSpace(directory) == "" || maxFiles <= 0 {
		return nil, fmt.Errorf("database.backup: database, directory and positive retention are required")
	}
	if !filepath.IsAbs(directory) {
		directory = filepath.Join(configDir, directory)
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return nil, fmt.Errorf("resolve backup directory: %w", err)
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, fmt.Errorf("create backup directory: %w", err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		return nil, fmt.Errorf("inspect backup directory: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return nil, fmt.Errorf("backup directory: must be a directory with owner-only permissions")
	}
	return &Backups{db: db, directory: directory, maxFiles: maxFiles}, nil
}

// Create makes a complete SQLite snapshot. When preMigration is true, the
// returned path is protected from retention, including across restarts.
// If publication succeeds but retention fails, the path and error are both
// returned; the caller must not mistake the error for a missing backup.
func (b *Backups) Create(ctx context.Context, preMigration bool) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.create(ctx, preMigration, time.Now())
}

// create requires the caller to hold mu.
func (b *Backups) create(ctx context.Context, preMigration bool, now time.Time) (string, error) {
	prefix := scheduledPrefix
	if preMigration {
		prefix = migrationPrefix
	}
	path := filepath.Join(b.directory, prefix+now.UTC().Format(backupTimeFormat)+".sqlite")

	// Never overwrite a backup, even if the clock repeats a second.
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("backup already exists: %s", filepath.Base(path))
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect backup destination: %w", err)
	}
	tmp, err := os.CreateTemp(b.directory, ".postela-backup-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temporary backup: %w", err)
	}
	tempPath := tmp.Name()
	defer os.Remove(tempPath)
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temporary backup: %w", err)
	}

	// VACUUM INTO is a SQLite-supported, transactionally consistent snapshot
	// of a live database. It includes committed WAL contents and excludes
	// uncommitted changes. The destination is an existing empty 0600 file.
	if _, err := b.db.ExecContext(ctx, "VACUUM main INTO ?", tempPath); err != nil {
		return "", fmt.Errorf("create SQLite snapshot: %w", err)
	}
	if err := syncPath(tempPath); err != nil {
		return "", fmt.Errorf("sync SQLite snapshot: %w", err)
	}

	if preMigration {
		// Publish protection before the snapshot becomes visible. A crash
		// can leave an orphan marker, but never an unprotected recovery copy.
		marker, err := os.OpenFile(path+pendingSuffix, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", fmt.Errorf("protect migration backup: %w", err)
		}
		syncErr := marker.Sync()
		closeErr := marker.Close()
		if err := errors.Join(syncErr, closeErr); err != nil {
			return "", fmt.Errorf("sync migration protection: %w", err)
		}
		if err := syncPath(b.directory); err != nil {
			return "", fmt.Errorf("persist migration protection: %w", err)
		}
	}
	// A hard link publishes the completed file atomically, without replacing
	// an existing backup. Both paths are on the same filesystem.
	if err := os.Link(tempPath, path); err != nil {
		return "", fmt.Errorf("publish SQLite snapshot: %w", err)
	}
	if err := syncPath(b.directory); err != nil {
		return path, fmt.Errorf("persist backup publication: %w", err)
	}

	if err := b.prune(); err != nil {
		return path, fmt.Errorf("apply backup retention: %w", err)
	}
	return path, nil
}

// ReleaseMigrationBackup removes recovery protection only after the caller
// has confirmed that the migration or recovery has been resolved.
func (b *Backups) ReleaseMigrationBackup(path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	name := filepath.Base(path)
	if filepath.Clean(path) != filepath.Join(b.directory, name) || !strings.HasPrefix(name, migrationPrefix) {
		return fmt.Errorf("invalid migration backup path")
	}
	if _, ok := backupTimestamp(name); !ok {
		return fmt.Errorf("invalid migration backup filename")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect migration backup: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("migration backup must be a regular file")
	}
	if err := os.Remove(path + pendingSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("release migration protection: %w", err)
	}
	if err := syncPath(b.directory); err != nil {
		return fmt.Errorf("persist migration protection release: %w", err)
	}
	return b.prune()
}

func backupTimestamp(name string) (time.Time, bool) {
	for _, prefix := range []string{scheduledPrefix, migrationPrefix} {
		stamp, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		stamp, ok = strings.CutSuffix(stamp, ".sqlite")
		if !ok {
			return time.Time{}, false
		}
		t, err := time.Parse(backupTimeFormat, stamp)
		return t, err == nil && t.Format(backupTimeFormat) == stamp
	}
	return time.Time{}, false
}

// prune runs only after successful publication or explicit recovery resolution.
// Keep the newest maxFiles completed backups across both types, plus any
// protected recovery points outside that window. Ignore unrelated files.
func (b *Backups) prune() error {
	entries, err := os.ReadDir(b.directory)
	if err != nil {
		return err
	}
	type candidate struct {
		name      string
		timestamp time.Time
		protected bool
	}
	var files []candidate
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		timestamp, ok := backupTimestamp(entry.Name())
		if !ok {
			continue
		}
		protected := false
		if strings.HasPrefix(entry.Name(), migrationPrefix) {
			_, err := os.Lstat(filepath.Join(b.directory, entry.Name()+pendingSuffix))
			switch {
			case err == nil:
				protected = true
			case !errors.Is(err, os.ErrNotExist):
				return err
			}
		}
		files = append(files, candidate{entry.Name(), timestamp, protected})
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].timestamp.Equal(files[j].timestamp) {
			return files[i].name > files[j].name
		}
		return files[i].timestamp.After(files[j].timestamp)
	})
	for i, file := range files {
		if int64(i) < b.maxFiles || file.protected {
			continue
		}
		if err := os.Remove(filepath.Join(b.directory, file.name)); err != nil {
			return err
		}
	}
	return syncPath(b.directory)
}

func syncPath(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

// Run performs scheduled backups until ctx is canceled. The caller owns the
// goroutine and waits for it to finish before closing the database pool.
func (b *Backups) Run(ctx context.Context, interval time.Duration, logger *slog.Logger) error {
	if interval <= 0 || logger == nil {
		return fmt.Errorf("backup scheduler: positive interval and logger are required")
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ctx.Err() != nil {
				return nil
			}
			path, err := b.Create(ctx, false)
			if err != nil {
				if ctx.Err() != nil {
					return nil
				}
				logger.Error("scheduled database backup failed", "subsystem", "storage", "operation", "backup", "error", err.Error())
				continue
			}
			logger.Info("scheduled database backup completed", "subsystem", "storage", "operation", "backup", "file", filepath.Base(path))
		}
	}
}

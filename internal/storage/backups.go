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
)

// Backups serializes backup creation, publication and retention within Postela.
// Automatic backups and migration recovery points have independent lifecycles.
type Backups struct {
	db                    *sql.DB
	automaticDirectory    string
	preMigrationDirectory string
	maxFiles              int64
	mu                    sync.Mutex
}

func NewBackups(db *sql.DB, configDir, automaticDirectory, preMigrationDirectory string, maxFiles int64) (*Backups, error) {
	if db == nil || maxFiles <= 0 {
		return nil, fmt.Errorf("database.backup: database and positive retention are required")
	}
	automaticDirectory, automaticInfo, err := prepareBackupDirectory(configDir, automaticDirectory)
	if err != nil {
		return nil, fmt.Errorf("database.backup.automatic_directory: %w", err)
	}
	preMigrationDirectory, migrationInfo, err := prepareBackupDirectory(configDir, preMigrationDirectory)
	if err != nil {
		return nil, fmt.Errorf("database.backup.pre_migration_directory: %w", err)
	}
	if os.SameFile(automaticInfo, migrationInfo) {
		return nil, fmt.Errorf("database.backup: automatic_directory and pre_migration_directory must be distinct")
	}
	return &Backups{
		db: db, automaticDirectory: automaticDirectory,
		preMigrationDirectory: preMigrationDirectory, maxFiles: maxFiles,
	}, nil
}

func prepareBackupDirectory(configDir, directory string) (string, os.FileInfo, error) {
	if strings.TrimSpace(directory) == "" {
		return "", nil, fmt.Errorf("directory must not be empty")
	}
	if !filepath.IsAbs(directory) {
		directory = filepath.Join(configDir, directory)
	}
	directory, err := filepath.Abs(directory)
	if err != nil {
		return "", nil, fmt.Errorf("resolve backup directory: %w", err)
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", nil, fmt.Errorf("create backup directory: %w", err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		return "", nil, fmt.Errorf("inspect backup directory: %w", err)
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", nil, fmt.Errorf("backup directory: must be a directory with owner-only permissions")
	}
	return directory, info, nil
}

// Create makes a complete SQLite snapshot. When preMigration is true, the
// returned path is never subject to automatic retention, including across restarts.
// If publication succeeds but subsequent synchronization or retention fails, the path and error are both
// returned; the caller must not mistake the error for a missing backup.
func (b *Backups) Create(ctx context.Context, preMigration bool) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.create(ctx, preMigration, time.Now())
}

// create requires the caller to hold mu.
func (b *Backups) create(ctx context.Context, preMigration bool, now time.Time) (string, error) {
	prefix := scheduledPrefix
	directory := b.automaticDirectory
	if preMigration {
		prefix = migrationPrefix
		directory = b.preMigrationDirectory
	}
	path := filepath.Join(directory, prefix+now.UTC().Format(backupTimeFormat)+".sqlite")

	// Never overwrite a backup, even if the clock repeats a second.
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("backup already exists: %s", filepath.Base(path))
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect backup destination: %w", err)
	}
	tmp, err := os.CreateTemp(directory, ".postela-backup-*.tmp")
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

	// A hard link publishes the completed file atomically, without replacing
	// an existing backup. Both paths are on the same filesystem.
	if err := os.Link(tempPath, path); err != nil {
		return "", fmt.Errorf("publish SQLite snapshot: %w", err)
	}
	if err := syncPath(directory); err != nil {
		return path, fmt.Errorf("persist backup publication: %w", err)
	}

	if !preMigration {
		if err := b.pruneAutomatic(); err != nil {
			return path, fmt.Errorf("apply backup retention: %w", err)
		}
	}
	return path, nil
}

// DeleteMigrationBackup removes the exact recovery copy for a migration only
// after all pending migrations have completed and committed successfully.
// Failed or interrupted migrations must never call this method.
func (b *Backups) DeleteMigrationBackup(path string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	name := filepath.Base(path)
	if filepath.Clean(path) != filepath.Join(b.preMigrationDirectory, name) {
		return fmt.Errorf("invalid migration backup path")
	}
	if _, ok := backupTimestamp(name, migrationPrefix); !ok {
		return fmt.Errorf("invalid migration backup filename")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect migration backup: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("migration backup must be a regular file")
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete completed migration backup: %w", err)
	}
	return syncPath(b.preMigrationDirectory)
}

func backupTimestamp(name, prefix string) (time.Time, bool) {
	stamp, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return time.Time{}, false
	}
	stamp, ok = strings.CutSuffix(stamp, ".sqlite")
	if !ok {
		return time.Time{}, false
	}
	t, err := time.Parse(backupTimeFormat, stamp)
	return t, err == nil && t.Format(backupTimeFormat) == stamp
}

// pruneAutomatic runs only after successful automatic backup publication.
// It never scans the pre-migration directory or removes other file types.
func (b *Backups) pruneAutomatic() error {
	entries, err := os.ReadDir(b.automaticDirectory)
	if err != nil {
		return err
	}
	type candidate struct {
		name      string
		timestamp time.Time
	}
	var files []candidate
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		timestamp, ok := backupTimestamp(entry.Name(), scheduledPrefix)
		if !ok {
			continue
		}
		files = append(files, candidate{entry.Name(), timestamp})
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].timestamp.After(files[j].timestamp)
	})
	for i, file := range files {
		if int64(i) < b.maxFiles {
			continue
		}
		if err := os.Remove(filepath.Join(b.automaticDirectory, file.name)); err != nil {
			return err
		}
	}
	return syncPath(b.automaticDirectory)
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

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
)

// migrate runs only during exclusive service startup, before the backup
// scheduler or application operations begin. The supplied SQL is trusted,
// application-owned migration code, ordered by version (index + 1).
// Migration SQL must not manage transactions or set user_version itself.
func migrate(ctx context.Context, backups *Backups, migrations []string, logger *slog.Logger) (err error) {
	if backups == nil || backups.db == nil || logger == nil {
		return fmt.Errorf("migration requires database backups and a logger")
	}
	defer func() {
		if err != nil {
			logger.Error("database migration failed; startup must stop", "subsystem", "storage", "operation", "migration", "error", err.Error())
		}
	}()

	db := backups.db
	var current int
	if err := db.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&current); err != nil {
		return fmt.Errorf("read database schema version: %w", err)
	}
	target := len(migrations)
	if current < 0 || current > target {
		return fmt.Errorf("unsupported database schema version %d (supported: 0 through %d)", current, target)
	}
	if current == target {
		return nil
	}

	path, err := backups.Create(ctx, true)
	if err != nil {
		return fmt.Errorf("create pre-migration backup (path: %q): %w", path, err)
	}
	logger.Info("pre-migration backup completed", "subsystem", "storage", "operation", "migration", "backup", path, "from_version", current, "to_version", target)

	// A single transaction covers the entire pending batch. The snapshot
	// must be made before starting it (including with a one-connection pool).
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration; recovery backup %q: %w", path, err)
	}
	defer func() {
		if rollbackErr := tx.Rollback(); rollbackErr != nil && !errors.Is(rollbackErr, sql.ErrTxDone) {
			err = errors.Join(err, fmt.Errorf("rollback migration; recovery backup %q: %w", path, rollbackErr))
		}
	}()

	var actual int
	if err := tx.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&actual); err != nil {
		return fmt.Errorf("verify migration starting version; recovery backup %q: %w", path, err)
	}
	if actual != current {
		return fmt.Errorf("schema version changed from %d to %d before migration; recovery backup %q", current, actual, path)
	}

	for version := current + 1; version <= target; version++ {
		if _, err := tx.ExecContext(ctx, migrations[version-1]); err != nil {
			return fmt.Errorf("apply migration %d; recovery backup %q: %w", version, path, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA main.user_version = %d", version)); err != nil {
			return fmt.Errorf("record migration %d; recovery backup %q: %w", version, path, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migrations %d through %d; recovery backup %q: %w", current+1, target, path, err)
	}
	logger.Info("database migrations committed", "subsystem", "storage", "operation", "migration", "from_version", current, "to_version", target)

	// The committed schema is valid even if filesystem cleanup fails.
	if err := backups.DeleteMigrationBackup(path); err != nil {
		logger.Error("committed migration backup cleanup failed", "subsystem", "storage", "operation", "migration", "backup", path, "error", err.Error())
	}
	return nil
}

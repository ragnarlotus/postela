# Database backup and recovery

This procedure implements RTDS021–RTDS031. It is an offline administrative procedure, not a Postela CLI operation. Automatic restoration and executable rollback are not implemented. The service must stay stopped after a failed migration until recovery has been completed.

## Backup locations

Resolve the effective configuration from `config.default.toml` and the optional `config.toml`. Relative database and backup paths are relative to the directory containing the default configuration, not the process working directory.

| Setting | Default |
| --- | --- |
| `database.path` | `data/postela.sqlite` |
| `database.backup.automatic_directory` | `backups/automatic` |
| `database.backup.pre_migration_directory` | `backups/pre-migration` |

Completed automatic snapshots are named `postela-backup-YYYYMMDDTHHMMSSZ.sqlite`; pre-migration snapshots are named `postela-pre-migration-YYYYMMDDTHHMMSSZ.sqlite`. Timestamps are UTC. Ignore temporary or incomplete files. A successful migration removes only its own pre-migration snapshot; older failure recovery points are retained. Automatic retention never removes pre-migration snapshots.

Both backup types use SQLite's VACUUM INTO to produce a self-contained snapshot of committed data, including committed WAL changes. Do not copy the main database file alone while Postela is running.

## Recovering from a failed migration

1. Stop Postela and disable any automatic restart mechanism for the duration of recovery. Ensure no other process has the database open. Keep the error logs and identify the exact pre-migration snapshot associated with the failed attempt. Do not simply select the newest file if there were multiple attempts. If the backup itself failed, migration does not proceed; investigate that failure before attempting another migration.
2. Identify and retain the previous compatible executable/release and its effective configuration. Check the release's supported schema version against the snapshot's `PRAGMA user_version`. The current initial application schema is version 1. Version 0 is an unmigrated database, not a guarantee of compatibility with any particular older release.
3. Follow the offline replacement procedure below. Restore the matching previous release before starting Postela. Do not start the failed newer release against the restored schema: it would attempt the pending migrations again.

Even when the migration transaction rolled back successfully, preserve the recovery snapshot and logs. A failed migration is not evidence that the executable has been downgraded automatically. Reverse migrations are not supported.

## Offline replacement procedure

These steps apply both to recovery from a migration failure and to an intentional restore of an automatic snapshot.

1. With Postela stopped and all database users disconnected, resolve the configured database path. Choose a completed, compatible snapshot from the appropriate backup directory. Preserve the source snapshot unchanged.
2. If offline verification tools are available, use a copy of the snapshot and check `PRAGMA user_version`, `PRAGMA integrity_check` (expected result: `ok`) and `PRAGMA foreign_key_check` (expected result: no rows). The verification tool must register the exact `UNICODE_NOCASE` collation used by the compatible Postela release; an unmodified SQLite CLI cannot be assumed to validate these indexes. Do not substitute ASCII NOCASE, change the schema, or rebuild indexes with a different collation. A dedicated verification utility is not part of the current release.
3. Create a new owner-only recovery directory outside the backup retention directories, preferably on the same filesystem as the database. Preserve the current database file and every existing matching auxiliary file (`-wal`, `-shm`, `-journal`) together under their original basenames. A WAL may contain committed data that has not been checkpointed. Do not delete it to make a copy of the old database appear self-contained.
4. Copy the chosen snapshot to a new temporary file in the configured database directory. Use mode 0600 and the owner that runs Postela. Verify the copy matches the source (for example with a file comparison or checksum). Flush the completed copy to persistent storage before publication. Keep the data and recovery directories owner-only (0700).
5. While the service remains stopped, move the current database and all remaining associated auxiliary files into the recovery directory, keeping the complete old set intact. Confirm the original database path and its associated auxiliary paths are now absent. Rename the staged snapshot into the configured database path on the same filesystem. Never mix auxiliary files from the replaced database with the restored snapshot. Persist the directory changes before restarting. If any step fails, do not start Postela; finish the replacement or restore the complete original file set while stopped.
6. Confirm ownership and permissions, the effective configuration, and the compatible executable. Start Postela only when all checks are satisfactory. Review its initialization logs for successful database initialization and any unexpected migration attempt. If initialization fails, leave the service stopped and retain both the original file set and the snapshot for diagnosis.

Restoring an older snapshot discards Postela data changes committed after that snapshot. It does not roll back mail on the IMAP or SMTP servers. Do not remove the preserved file set or source snapshot until recovery is confirmed. Never restore over a running database.

The scheduler is implemented but is not yet attached to the long-lived service lifecycle in the current development executable. Actual service stop/start commands and release selection depend on the future deployment mechanism.

## SQLite references

- [Write-ahead logging](https://sqlite.org/wal.html)
- [PRAGMA statements](https://www.sqlite.org/pragma.html)

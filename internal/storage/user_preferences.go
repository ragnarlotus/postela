package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// GetUserPreferenceOverrides retrieves stored overrides, not effective values.
// Missing rows represent an empty override object.
func GetUserPreferenceOverrides(ctx context.Context, db *sql.DB, accountID int64) (map[string]json.RawMessage, error) {
	var raw []byte
	err := db.QueryRowContext(ctx, "SELECT preferences FROM user_preferences WHERE account_id = ?", accountID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return make(map[string]json.RawMessage), nil
	}
	if err != nil {
		return nil, fmt.Errorf("retrieve user preference overrides: %w", err)
	}
	return decodeUserPreferenceOverrides(raw)
}

func decodeUserPreferenceOverrides(raw []byte) (map[string]json.RawMessage, error) {
	var overrides map[string]json.RawMessage
	if err := json.Unmarshal(raw, &overrides); err != nil {
		return nil, fmt.Errorf("decode user preference overrides: %w", err)
	}
	if overrides == nil {
		return nil, fmt.Errorf("user preference overrides must be a JSON object")
	}
	return overrides, nil
}

// UpdateUserPreferenceOverrides performs a serialized read-modify-write.
// The caller applies validated changes to the supplied object, including
// deleting reset keys and merging special-folder roles where appropriate.
// The callback may inspect the latest stored state for validation but must
// not perform external I/O or call other database operations. Returning an
// error aborts the transaction. Only committed overrides are returned.
// No defaults are inserted, and an empty override object needs no row.
func UpdateUserPreferenceOverrides(ctx context.Context, db *sql.DB, accountID int64, change func(map[string]json.RawMessage) error) (map[string]json.RawMessage, error) {
	if change == nil {
		return nil, fmt.Errorf("user preference update requires a change function")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin user preference update: %w", err)
	}
	defer tx.Rollback()

	// Acquire SQLite's writer lock before reading. A temporary empty row
	// also verifies ownership via the foreign key. It is never committed
	// when there are no overrides to save.
	if _, err := tx.ExecContext(ctx, `INSERT INTO user_preferences (account_id, preferences)
		VALUES (?, '{}') ON CONFLICT(account_id) DO NOTHING`, accountID); err != nil {
		return nil, fmt.Errorf("initialize user preference update: %w", err)
	}
	var raw []byte
	if err := tx.QueryRowContext(ctx, "SELECT preferences FROM user_preferences WHERE account_id = ?", accountID).Scan(&raw); err != nil {
		return nil, fmt.Errorf("read user preference overrides for update: %w", err)
	}
	overrides, err := decodeUserPreferenceOverrides(raw)
	if err != nil {
		return nil, err
	}
	before, err := json.Marshal(overrides)
	if err != nil {
		return nil, fmt.Errorf("encode original user preference overrides: %w", err)
	}
	if err := change(overrides); err != nil {
		return nil, err
	}
	after, err := json.Marshal(overrides)
	if err != nil {
		return nil, fmt.Errorf("encode updated user preference overrides: %w", err)
	}

	if bytes.Equal(before, after) {
		// Roll back the temporary row (if any) rather than creating storage
		// merely because a preference operation did not change anything.
		if err := tx.Rollback(); err != nil {
			return nil, fmt.Errorf("finish unchanged user preference update: %w", err)
		}
		return overrides, nil
	}
	if len(overrides) == 0 {
		_, err = tx.ExecContext(ctx, "DELETE FROM user_preferences WHERE account_id = ?", accountID)
	} else {
		_, err = tx.ExecContext(ctx, "UPDATE user_preferences SET preferences = ? WHERE account_id = ?", string(after), accountID)
	}
	if err != nil {
		return nil, fmt.Errorf("persist user preference overrides: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit user preference overrides: %w", err)
	}
	return overrides, nil
}

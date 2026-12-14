package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// RecordSuccessfulLogin persists a completed login and returns the account ID.
// The caller supplies the authenticated account email (not the IMAP username),
// the initial display name and the completed-login timestamp. An empty clientID
// represents a session without an application identifier. The caller must
// coordinate login completion with account deletion at the session layer.
func RecordSuccessfulLogin(ctx context.Context, db *sql.DB, email, initialDisplayName, clientID string, at time.Time) (int64, error) {
	if email == "" {
		return 0, fmt.Errorf("account email is required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin account login transaction: %w", err)
	}
	defer tx.Rollback()

	stamp := at.UnixMilli()
	// Start with a write, rather than a read-to-write transaction upgrade.
	// Concurrent first logins are serialized by SQLite's writer lock.
	result, err := tx.ExecContext(ctx, `INSERT INTO accounts (email, created_at, last_login_at)
		VALUES (?, ?, ?) ON CONFLICT(email) DO NOTHING`, email, stamp, stamp)
	if err != nil {
		return 0, fmt.Errorf("register account: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("determine account registration result: %w", err)
	}

	var accountID int64
	if err := tx.QueryRowContext(ctx, "SELECT id FROM accounts WHERE email = ?", email).Scan(&accountID); err != nil {
		return 0, fmt.Errorf("resolve account ID: %w", err)
	}
	if inserted == 1 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO sender_identities (account_id, display_name, is_default)
			VALUES (?, ?, 1)`, accountID, initialDisplayName); err != nil {
			return 0, fmt.Errorf("create initial sender identity: %w", err)
		}
	} else {
		// An older timestamp arriving late must not replace a more recent login.
		if _, err := tx.ExecContext(ctx, "UPDATE accounts SET last_login_at = MAX(last_login_at, ?) WHERE id = ?", stamp, accountID); err != nil {
			return 0, fmt.Errorf("update account login timestamp: %w", err)
		}
	}
	if clientID != "" {
		// Login may update metadata for an existing registration, but must
		// never create a preference row or change the preference JSON.
		if _, err := tx.ExecContext(ctx, `UPDATE client_preferences SET last_login_at = MAX(last_login_at, ?)
			WHERE account_id = ? AND client_id = ?`, stamp, accountID, clientID); err != nil {
			return 0, fmt.Errorf("update client login timestamp: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit account login: %w", err)
	}
	return accountID, nil
}

// DeleteAccount deletes only the authenticated account's persistent data.
// The caller must first prevent new operations/logins and drain ongoing work,
// and must invalidate sessions only after this function returns successfully.
// Foreign keys remove all dependent records in the same transaction.
func DeleteAccount(ctx context.Context, db *sql.DB, accountID int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin account deletion: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM accounts WHERE id = ?", accountID)
	if err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine account deletion result: %w", err)
	}
	if deleted != 1 {
		return sql.ErrNoRows
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit account deletion: %w", err)
	}
	return nil
}

// LoginPreferences is a read-only snapshot of the account's existing
// preference overrides. AccountID is zero only when no account row exists.
type LoginPreferences struct {
	AccountID int64
	UserOverrides map[string]json.RawMessage
	ClientPreferences map[string]json.RawMessage
}

// ReadLoginPreferences retrieves preferences before recording a successful
// login. Call only for an independently authenticated account, under the
// account lifecycle coordination used for login and deletion. This read
// never creates an account or a client registration, changes timestamps, or
// triggers registration rotation. Both objects use one SQLite read snapshot.
func ReadLoginPreferences(ctx context.Context, db *sql.DB, email, clientID string) (LoginPreferences, error) {
	if email == "" {
		return LoginPreferences{}, fmt.Errorf("account email is required")
	}
	result := LoginPreferences{UserOverrides: make(map[string]json.RawMessage)}
	if clientID != "" {
		result.ClientPreferences = make(map[string]json.RawMessage)
	}
	var userRaw, clientRaw []byte
	err := db.QueryRowContext(ctx, `SELECT a.id, COALESCE(u.preferences, '{}'), COALESCE(c.preferences, '{}')
		FROM accounts a
		LEFT JOIN user_preferences u ON u.account_id = a.id
		LEFT JOIN client_preferences c ON c.account_id = a.id AND c.client_id = ? AND ? <> ''
		WHERE a.email = ?`, clientID, clientID, email).Scan(&result.AccountID, &userRaw, &clientRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	if err != nil {
		return LoginPreferences{}, fmt.Errorf("read login preferences: %w", err)
	}
	result.UserOverrides, err = decodeUserPreferenceOverrides(userRaw)
	if err != nil {
		return LoginPreferences{}, err
	}
	if clientID != "" {
		result.ClientPreferences, err = decodeClientPreferences(clientRaw)
		if err != nil {
			return LoginPreferences{}, err
		}
	}
	return result, nil
}

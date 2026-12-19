package storage

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrClientIDRequired        = errors.New("client-id-required")
	ErrClientLimitReached      = errors.New("client-limit-reached")
	ErrPreferencesLimitReached = errors.New("preferences-limit-reached")
)

type ClientPreferenceLimits struct {
	MaxClientsPerAccount    int64
	MaxPreferencesPerClient int64
	MaxKeyChars             int64
	MaxValueBytes           int64
}

type ClientPreferenceFailure struct {
	Code string `json:"code"`
}

type ClientPreferenceWriteResult struct {
	Saved  map[string]json.RawMessage
	Failed map[string]ClientPreferenceFailure
}

func GetClientPreferences(ctx context.Context, db *sql.DB, accountID int64, clientID string) (map[string]json.RawMessage, error) {
	if clientID == "" {
		return nil, ErrClientIDRequired
	}
	var raw []byte
	err := db.QueryRowContext(ctx, "SELECT preferences FROM client_preferences WHERE account_id = ? AND client_id = ?", accountID, clientID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return make(map[string]json.RawMessage), nil
	}
	if err != nil {
		return nil, fmt.Errorf("retrieve client preferences: %w", err)
	}
	return decodeClientPreferences(raw)
}

func decodeClientPreferences(raw []byte) (map[string]json.RawMessage, error) {
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, fmt.Errorf("decode client preferences: %w", err)
	}
	if values == nil {
		return nil, fmt.Errorf("client preferences must be a JSON object")
	}
	return values, nil
}

func validateClientPreference(key string, raw json.RawMessage, limits ClientPreferenceLimits) (json.RawMessage, string) {
	if key == "" || !utf8.ValidString(key) {
		return nil, "invalid-key"
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return nil, "invalid-key"
		}
	}
	if int64(utf8.RuneCountInString(key)) > limits.MaxKeyChars {
		return nil, "preference-key-too-long"
	}
	var compact bytes.Buffer
	if !utf8.Valid(raw) || json.Compact(&compact, raw) != nil {
		return nil, "invalid-value"
	}
	if int64(compact.Len()) > limits.MaxValueBytes {
		return nil, "preference-value-too-large"
	}
	return json.RawMessage(compact.Bytes()), ""
}

// SetClientPreferences saves validated entries atomically. The authenticated
// client ID must already have been validated by the login layer. The caller
// must synchronize session changes and account deletion for the entire call,
// including commit, and supply the protected client IDs for the account.
// An empty (non-nil) map means no registered clients are protected. A nil map
// is not sufficient authorization to evict a registration.
func SetClientPreferences(ctx context.Context, db *sql.DB, accountID int64, clientID string, submitted map[string]json.RawMessage, limits ClientPreferenceLimits, protectedClients map[string]bool, at time.Time) (ClientPreferenceWriteResult, error) {
	if clientID == "" {
		return ClientPreferenceWriteResult{}, ErrClientIDRequired
	}
	if limits.MaxClientsPerAccount <= 0 || limits.MaxPreferencesPerClient <= 0 || limits.MaxKeyChars <= 0 || limits.MaxValueBytes <= 0 {
		return ClientPreferenceWriteResult{}, fmt.Errorf("client preference limits must be positive")
	}
	if int64(len(submitted)) > limits.MaxPreferencesPerClient {
		return ClientPreferenceWriteResult{}, ErrPreferencesLimitReached
	}
	result := ClientPreferenceWriteResult{
		Saved:  make(map[string]json.RawMessage),
		Failed: make(map[string]ClientPreferenceFailure),
	}
	valid := make(map[string]json.RawMessage)
	keys := make([]string, 0, len(submitted))
	for key, raw := range submitted {
		value, code := validateClientPreference(key, raw, limits)
		if code != "" {
			result.Failed[key] = ClientPreferenceFailure{Code: code}
			continue
		}
		valid[key] = value
		keys = append(keys, key)
	}
	if len(valid) == 0 {
		return result, nil
	}
	// JSON object keys have no intrinsic order. Resolve competing new keys
	// deterministically when only some fit in the remaining storage quota.
	sort.Strings(keys)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return ClientPreferenceWriteResult{}, fmt.Errorf("begin client preference write: %w", err)
	}
	defer tx.Rollback()

	// Acquire the writer lock before reading registration and key quotas.
	// An UPDATE with no matching rows still starts a write transaction.
	if _, err := tx.ExecContext(ctx, "UPDATE client_preferences SET preferences = preferences WHERE account_id = ? AND client_id = ? AND 0", accountID, clientID); err != nil {
		return ClientPreferenceWriteResult{}, fmt.Errorf("serialize client preference write: %w", err)
	}
	var raw []byte
	err = tx.QueryRowContext(ctx, "SELECT preferences FROM client_preferences WHERE account_id = ? AND client_id = ?", accountID, clientID).Scan(&raw)
	existing := err == nil
	values := make(map[string]json.RawMessage)
	if existing {
		values, err = decodeClientPreferences(raw)
		if err != nil {
			return ClientPreferenceWriteResult{}, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return ClientPreferenceWriteResult{}, fmt.Errorf("read client preferences for write: %w", err)
	}

	for _, key := range keys {
		if _, exists := values[key]; !exists && int64(len(values)) >= limits.MaxPreferencesPerClient {
			result.Failed[key] = ClientPreferenceFailure{Code: "preferences-limit-reached"}
			continue
		}
		values[key] = valid[key]
		result.Saved[key] = valid[key]
	}
	if len(result.Saved) == 0 {
		return result, nil
	}

	// Do not escape HTML characters in arbitrary client JSON. This keeps
	// the serialized value size consistent with the compact value checked
	// above and preserves numbers without a float64 conversion.
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(values); err != nil {
		return ClientPreferenceWriteResult{}, fmt.Errorf("encode client preferences: %w", err)
	}
	preferences := string(bytes.TrimSpace(encoded.Bytes()))
	if existing {
		if _, err := tx.ExecContext(ctx, "UPDATE client_preferences SET preferences = ? WHERE account_id = ? AND client_id = ?", preferences, accountID, clientID); err != nil {
			return ClientPreferenceWriteResult{}, fmt.Errorf("update client preferences: %w", err)
		}
	} else {
		var count int64
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", accountID).Scan(&count); err != nil {
			return ClientPreferenceWriteResult{}, fmt.Errorf("count client registrations: %w", err)
		}
		if count > limits.MaxClientsPerAccount {
			// A reduced administrative limit must not trigger unapproved
			// bulk eviction or add another over-limit registration.
			return ClientPreferenceWriteResult{}, ErrClientLimitReached
		}
		if count == limits.MaxClientsPerAccount {
			if protectedClients == nil {
				return ClientPreferenceWriteResult{}, fmt.Errorf("rotation requires synchronized session protection")
			}
			rows, err := tx.QueryContext(ctx, "SELECT client_id FROM client_preferences WHERE account_id = ? ORDER BY last_login_at, client_id", accountID)
			if err != nil {
				return ClientPreferenceWriteResult{}, fmt.Errorf("find rotation candidate: %w", err)
			}
			var candidate string
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return ClientPreferenceWriteResult{}, fmt.Errorf("read rotation candidate: %w", err)
				}
				if !protectedClients[id] {
					candidate = id
					break
				}
			}
			if err := errors.Join(rows.Err(), rows.Close()); err != nil {
				return ClientPreferenceWriteResult{}, fmt.Errorf("finish rotation candidate search: %w", err)
			}
			if candidate == "" {
				return ClientPreferenceWriteResult{}, ErrClientLimitReached
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM client_preferences WHERE account_id = ? AND client_id = ?", accountID, candidate); err != nil {
				return ClientPreferenceWriteResult{}, fmt.Errorf("rotate client registration: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO client_preferences (account_id, client_id, preferences, last_login_at) VALUES (?, ?, ?, ?)", accountID, clientID, preferences, at.UnixMilli()); err != nil {
			return ClientPreferenceWriteResult{}, fmt.Errorf("register client preferences: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return ClientPreferenceWriteResult{}, fmt.Errorf("commit client preferences: %w", err)
	}
	return result, nil
}

// InactiveClientPreferenceAccount carries the exact account identity needed
// to take the same lifecycle lease used by login and account deletion.
type InactiveClientPreferenceAccount struct {
	ID    int64
	Email string
}

// InactiveClientPreferenceAccounts finds accounts that may require maintenance.
// This is a read-only candidate scan, not permission to delete a registration.
// The caller coordinates session protection for each candidate account before
// calling DeleteInactiveClientPreferences with the same cutoff.
func InactiveClientPreferenceAccounts(ctx context.Context, db *sql.DB, cutoff time.Time) ([]InactiveClientPreferenceAccount, error) {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT a.id, a.email
		FROM client_preferences c JOIN accounts a ON a.id = c.account_id
		WHERE c.last_login_at < ? ORDER BY a.id`, cutoff.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("find inactive client preference accounts: %w", err)
	}
	defer rows.Close()

	accounts := make([]InactiveClientPreferenceAccount, 0)
	for rows.Next() {
		var account InactiveClientPreferenceAccount
		if err := rows.Scan(&account.ID, &account.Email); err != nil {
			return nil, fmt.Errorf("read inactive client preference account: %w", err)
		}
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate inactive client preference accounts: %w", err)
	}
	return accounts, nil
}

// DeleteInactiveClientPreferences removes only registrations older than cutoff
// that have no valid sessions. The caller must hold account/session lifecycle
// synchronization throughout the call, including the SQLite commit. The
// protected map must include temporarily disconnected valid sessions. A nil
// map is not permission to delete registrations; an empty map explicitly
// indicates that no application is protected.
//
// The single DELETE atomically rechecks the timestamp and exact account
// identity. A successful login or reuse of a deleted account's numeric ID
// for another email cannot authorize deletion using the stale candidate.
func DeleteInactiveClientPreferences(ctx context.Context, db *sql.DB, account InactiveClientPreferenceAccount, cutoff time.Time, protectedClients map[string]bool) (int64, error) {
	if account.ID <= 0 || account.Email == "" {
		return 0, fmt.Errorf("inactivity cleanup requires an exact account identity")
	}
	if protectedClients == nil {
		return 0, fmt.Errorf("inactivity cleanup requires synchronized session protection")
	}

	protected := make([]string, 0, len(protectedClients))
	for id, valid := range protectedClients {
		if valid {
			protected = append(protected, id)
		}
	}
	encoded, err := json.Marshal(protected)
	if err != nil {
		return 0, fmt.Errorf("encode protected client identifiers: %w", err)
	}

	result, err := db.ExecContext(ctx, `DELETE FROM client_preferences
		WHERE account_id = (SELECT id FROM accounts WHERE id = ? AND email = ?)
		AND last_login_at < ?
		AND client_id NOT IN (SELECT value FROM json_each(?))`,
		account.ID, account.Email, cutoff.UnixMilli(), string(encoded))
	if err != nil {
		return 0, fmt.Errorf("delete inactive client preferences: %w", err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("determine inactivity cleanup result: %w", err)
	}
	return deleted, nil
}

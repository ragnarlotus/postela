package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

var (
	ErrSenderIdentityNotFound  = errors.New("sender identity not found")
	ErrDefaultIdentityRequired = errors.New("default sender identity required")
)

type SenderIdentity struct {
	ID          int64   `json:"id"`
	DisplayName string  `json:"display_name"`
	ReplyTo     *string `json:"reply_to"`
	Signature   *string `json:"signature"`
	IsDefault   bool    `json:"is_default"`
}

// SenderIdentityUpdate distinguishes omitted nullable fields from explicit NULL.
// The caller validates operation parameters before invoking storage.
type SenderIdentityUpdate struct {
	DisplayName  *string
	ReplyTo      *string
	SetReplyTo   bool
	Signature    *string
	SetSignature bool
	IsDefault    *bool
}

func GetSenderIdentities(ctx context.Context, db *sql.DB, accountID int64) ([]SenderIdentity, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, display_name, reply_to, signature, is_default
		FROM sender_identities WHERE account_id = ? ORDER BY id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("retrieve sender identities: %w", err)
	}
	defer rows.Close()
	identities := make([]SenderIdentity, 0)
	for rows.Next() {
		var identity SenderIdentity
		if err := rows.Scan(&identity.ID, &identity.DisplayName, &identity.ReplyTo, &identity.Signature, &identity.IsDefault); err != nil {
			return nil, fmt.Errorf("read sender identity: %w", err)
		}
		identities = append(identities, identity)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sender identities: %w", err)
	}
	return identities, nil
}

func CreateSenderIdentity(ctx context.Context, db *sql.DB, accountID int64, displayName string, replyTo, signature *string, isDefault bool) (int64, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin sender identity creation: %w", err)
	}
	defer tx.Rollback()

	if isDefault {
		if _, err := tx.ExecContext(ctx, "UPDATE sender_identities SET is_default = 0 WHERE account_id = ? AND is_default = 1", accountID); err != nil {
			return 0, fmt.Errorf("clear previous default identity: %w", err)
		}
	}
	var id int64
	if err := tx.QueryRowContext(ctx, `INSERT INTO sender_identities (account_id, display_name, reply_to, signature, is_default)
		VALUES (?, ?, ?, ?, ?) RETURNING id`, accountID, displayName, replyTo, signature, isDefault).Scan(&id); err != nil {
		return 0, fmt.Errorf("create sender identity: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit sender identity creation: %w", err)
	}
	return id, nil
}

func UpdateSenderIdentity(ctx context.Context, db *sql.DB, accountID, id int64, update SenderIdentityUpdate) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sender identity update: %w", err)
	}
	defer tx.Rollback()

	if update.IsDefault != nil && *update.IsDefault {
		// Begin with a write, and clear the old default only if the target
		// belongs to this account. Never alter another account's identities.
		if _, err := tx.ExecContext(ctx, `UPDATE sender_identities SET is_default = 0
			WHERE account_id = ? AND is_default = 1 AND id <> ?
			AND EXISTS (SELECT 1 FROM sender_identities WHERE account_id = ? AND id = ?)`, accountID, id, accountID, id); err != nil {
			return fmt.Errorf("clear previous default identity: %w", err)
		}
	}
	clearDefault := update.IsDefault != nil && !*update.IsDefault
	result, err := tx.ExecContext(ctx, `UPDATE sender_identities SET
		display_name = COALESCE(?, display_name),
		reply_to = CASE WHEN ? THEN ? ELSE reply_to END,
		signature = CASE WHEN ? THEN ? ELSE signature END,
		is_default = COALESCE(?, is_default)
		WHERE account_id = ? AND id = ? AND (NOT ? OR is_default = 0)`,
		update.DisplayName, update.SetReplyTo, update.ReplyTo,
		update.SetSignature, update.Signature, update.IsDefault, accountID, id, clearDefault)
	if err != nil {
		return fmt.Errorf("update sender identity: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine sender identity update result: %w", err)
	}
	if affected == 0 {
		return senderIdentityMutationRejected(ctx, tx, accountID, id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sender identity update: %w", err)
	}
	return nil
}

func DeleteSenderIdentity(ctx context.Context, db *sql.DB, accountID, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin sender identity deletion: %w", err)
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "DELETE FROM sender_identities WHERE account_id = ? AND id = ? AND is_default = 0", accountID, id)
	if err != nil {
		return fmt.Errorf("delete sender identity: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine sender identity deletion result: %w", err)
	}
	if affected == 0 {
		return senderIdentityMutationRejected(ctx, tx, accountID, id)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit sender identity deletion: %w", err)
	}
	return nil
}

// Called after a guarded write has acquired the SQLite writer lock.
// An inaccessible identity is indistinguishable from a missing identity.
func senderIdentityMutationRejected(ctx context.Context, tx *sql.Tx, accountID, id int64) error {
	var isDefault bool
	err := tx.QueryRowContext(ctx, "SELECT is_default FROM sender_identities WHERE account_id = ? AND id = ?", accountID, id).Scan(&isDefault)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrSenderIdentityNotFound
	}
	if err != nil {
		return fmt.Errorf("check sender identity: %w", err)
	}
	if isDefault {
		return ErrDefaultIdentityRequired
	}
	return fmt.Errorf("sender identity mutation affected no rows")
}

package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	ErrTrustedSenderAlreadyExists = errors.New("trusted sender already exists")
	ErrTrustedSenderNotFound      = errors.New("trusted sender not found")
	ErrInvalidTrustedSenderEmail  = errors.New("invalid trusted sender email")
)

type TrustedSender struct {
	ID           int64    `json:"id"`
	Email        string   `json:"email"`
	ContactNames []string `json:"contact_names"`
}

func GetTrustedSenders(ctx context.Context, db *sql.DB, accountID int64) ([]TrustedSender, error) {
	// Resolve names against the current address book, in the same statement
	// and account scope. Multiple contacts may share an address.
	rows, err := db.QueryContext(ctx, `SELECT t.id, t.email,
		(SELECT json_group_array(c.name ORDER BY c.name, c.id)
		 FROM contacts AS c
		 WHERE c.account_id = t.account_id
		 AND EXISTS (SELECT 1 FROM contact_emails AS e
			WHERE e.contact_id = c.id AND e.email = t.email))
		FROM trusted_senders AS t
		WHERE t.account_id = ? ORDER BY t.email, t.id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("retrieve trusted senders: %w", err)
	}
	defer rows.Close()

	senders := make([]TrustedSender, 0)
	for rows.Next() {
		var sender TrustedSender
		var names []byte
		if err := rows.Scan(&sender.ID, &sender.Email, &names); err != nil {
			return nil, fmt.Errorf("read trusted sender: %w", err)
		}
		if err := json.Unmarshal(names, &sender.ContactNames); err != nil {
			return nil, fmt.Errorf("decode trusted sender contact names: %w", err)
		}
		senders = append(senders, sender)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate trusted senders: %w", err)
	}
	return senders, nil
}

// AddTrustedSender expects an individual mailbox address validated by the
// operation layer. The storage layer also rejects empty and domain-only
// values and the wildcard authorization syntax.
func AddTrustedSender(ctx context.Context, db *sql.DB, accountID int64, email string) (int64, error) {
	local, domain, ok := strings.Cut(email, "@")
	if !ok || strings.TrimSpace(local) == "" || strings.TrimSpace(domain) == "" ||
		strings.Contains(email, "*") {
		return 0, ErrInvalidTrustedSenderEmail
	}

	var id int64
	err := db.QueryRowContext(ctx, `INSERT INTO trusted_senders (account_id, email)
		VALUES (?, ?) ON CONFLICT(account_id, email) DO NOTHING RETURNING id`,
		accountID, email).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrTrustedSenderAlreadyExists
	}
	if err != nil {
		return 0, fmt.Errorf("add trusted sender: %w", err)
	}
	return id, nil
}

func DeleteTrustedSender(ctx context.Context, db *sql.DB, accountID, id int64) error {
	result, err := db.ExecContext(ctx, "DELETE FROM trusted_senders WHERE account_id = ? AND id = ?", accountID, id)
	if err != nil {
		return fmt.Errorf("delete trusted sender: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine trusted sender deletion result: %w", err)
	}
	if affected == 0 {
		return ErrTrustedSenderNotFound
	}
	return nil
}

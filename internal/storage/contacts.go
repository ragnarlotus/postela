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
	ErrContactNotFound          = errors.New("contact not found")
	ErrContactNameAlreadyExists = errors.New("contact name already exists")
	ErrInvalidContact           = errors.New("invalid contact")
)

type Contact struct {
	ID           int64    `json:"id"`
	Name         string   `json:"name"`
	Emails       []string `json:"emails"`
	Phones       []string `json:"phones"`
	Organization *string  `json:"organization"`
	Notes        *string  `json:"notes"`
}

// Nil slices omit an array update; a non-nil empty phone slice clears it.
// The caller validates individual addresses and operation parameter types.
type ContactUpdate struct {
	Name            *string
	Emails          []string
	Phones          []string
	Organization    *string
	SetOrganization bool
	Notes           *string
	SetNotes        bool
}

func GetContacts(ctx context.Context, db *sql.DB, accountID int64, search string) ([]Contact, error) {
	// One statement reads a consistent snapshot of contacts and both child
	// collections, without multiplying email and phone rows in a join.
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.name, c.organization, c.notes,
		(SELECT json_group_array(email ORDER BY email) FROM contact_emails WHERE contact_id = c.id),
		(SELECT json_group_array(phone ORDER BY phone) FROM contact_phones WHERE contact_id = c.id)
		FROM contacts AS c WHERE c.account_id = ? ORDER BY c.name, c.id`, accountID)
	if err != nil {
		return nil, fmt.Errorf("retrieve contacts: %w", err)
	}
	defer rows.Close()

	contacts := make([]Contact, 0)
	key := unicodeCaseKey(search)
	for rows.Next() {
		var contact Contact
		var emails, phones []byte
		if err := rows.Scan(&contact.ID, &contact.Name, &contact.Organization, &contact.Notes, &emails, &phones); err != nil {
			return nil, fmt.Errorf("read contact: %w", err)
		}
		if err := json.Unmarshal(emails, &contact.Emails); err != nil {
			return nil, fmt.Errorf("decode contact emails: %w", err)
		}
		if err := json.Unmarshal(phones, &contact.Phones); err != nil {
			return nil, fmt.Errorf("decode contact phones: %w", err)
		}
		if key == "" || contactMatches(contact, key) {
			contacts = append(contacts, contact)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate contacts: %w", err)
	}
	return contacts, nil
}

func contactMatches(contact Contact, key string) bool {
	if strings.Contains(unicodeCaseKey(contact.Name), key) ||
		(contact.Organization != nil && strings.Contains(unicodeCaseKey(*contact.Organization), key)) {
		return true
	}
	for _, values := range [][]string{contact.Emails, contact.Phones} {
		for _, value := range values {
			if strings.Contains(unicodeCaseKey(value), key) {
				return true
			}
		}
	}
	return false
}

// CreateContact expects validated email addresses and telephone values.
// Contact.ID is ignored: the database assigns the identifier.
func CreateContact(ctx context.Context, db *sql.DB, accountID int64, contact Contact) (int64, error) {
	if strings.TrimSpace(contact.Name) == "" || !hasContactEmails(contact.Emails) {
		return 0, ErrInvalidContact
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin contact creation: %w", err)
	}
	defer tx.Rollback()

	var id int64
	err = tx.QueryRowContext(ctx, `INSERT INTO contacts (account_id, name, organization, notes)
		VALUES (?, ?, ?, ?) ON CONFLICT(account_id, name) DO NOTHING RETURNING id`,
		accountID, contact.Name, contact.Organization, contact.Notes).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrContactNameAlreadyExists
	}
	if err != nil {
		return 0, fmt.Errorf("create contact: %w", err)
	}
	if err := writeContactValues(ctx, tx, id, contact.Emails, contact.Phones, false); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit contact creation: %w", err)
	}
	return id, nil
}

func UpdateContact(ctx context.Context, db *sql.DB, accountID, id int64, update ContactUpdate) error {
	if (update.Name != nil && strings.TrimSpace(*update.Name) == "") ||
		(update.Emails != nil && !hasContactEmails(update.Emails)) {
		return ErrInvalidContact
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin contact update: %w", err)
	}
	defer tx.Rollback()

	// Acquire the writer lock with the first statement. The name comparison
	// uses the column's Unicode collation and excludes the target itself.
	result, err := tx.ExecContext(ctx, `UPDATE contacts SET
		name = COALESCE(?, name),
		organization = CASE WHEN ? THEN ? ELSE organization END,
		notes = CASE WHEN ? THEN ? ELSE notes END
		WHERE account_id = ? AND id = ?
		AND NOT EXISTS (SELECT 1 FROM contacts AS existing
			WHERE existing.account_id = ? AND existing.id <> ? AND existing.name = ?)`,
		update.Name, update.SetOrganization, update.Organization, update.SetNotes, update.Notes,
		accountID, id, accountID, id, update.Name)
	if err != nil {
		return fmt.Errorf("update contact: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine contact update result: %w", err)
	}
	if affected == 0 {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM contacts WHERE account_id = ? AND id = ?)", accountID, id).Scan(&exists); err != nil {
			return fmt.Errorf("check contact ownership: %w", err)
		}
		if exists == 0 {
			return ErrContactNotFound
		}
		return ErrContactNameAlreadyExists
	}
	if err := writeContactValues(ctx, tx, id, update.Emails, update.Phones, true); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit contact update: %w", err)
	}
	return nil
}

func DeleteContact(ctx context.Context, db *sql.DB, accountID, id int64) error {
	// The single DELETE statement and its cascading foreign keys are atomic.
	result, err := db.ExecContext(ctx, "DELETE FROM contacts WHERE account_id = ? AND id = ?", accountID, id)
	if err != nil {
		return fmt.Errorf("delete contact: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("determine contact deletion result: %w", err)
	}
	if affected == 0 {
		return ErrContactNotFound
	}
	return nil
}

// Storage enforces the nonempty email collection; full address syntax
// validation belongs to the operation/import layer.
func hasContactEmails(emails []string) bool {
	if len(emails) == 0 {
		return false
	}
	for _, email := range emails {
		if strings.TrimSpace(email) == "" {
			return false
		}
	}
	return true
}

// Only call after creating the contact or verifying ownership in the same
// transaction. Nil collections leave the corresponding children unchanged.
// Replacement removes previous values; merging only inserts missing values.
func writeContactValues(ctx context.Context, tx *sql.Tx, id int64, emails, phones []string, replace bool) error {
	for _, collection := range []struct {
		values []string
		remove string
		insert string
	}{
		{emails, "DELETE FROM contact_emails WHERE contact_id = ?", "INSERT INTO contact_emails (contact_id, email) VALUES (?, ?) ON CONFLICT(contact_id, email) DO NOTHING"},
		{phones, "DELETE FROM contact_phones WHERE contact_id = ?", "INSERT INTO contact_phones (contact_id, phone) VALUES (?, ?) ON CONFLICT(contact_id, phone) DO NOTHING"},
	} {
		if collection.values == nil {
			continue
		}
		if replace {
			if _, err := tx.ExecContext(ctx, collection.remove, id); err != nil {
				return fmt.Errorf("remove contact values: %w", err)
			}
		}
		for _, value := range collection.values {
			if _, err := tx.ExecContext(ctx, collection.insert, id, value); err != nil {
				return fmt.Errorf("insert contact value: %w", err)
			}
		}
	}
	return nil
}

// MergeImportedContact persists one validated imported contact. The import
// layer handles vCard parsing, invalid address filtering and skipped entries.
// The returned boolean reports whether the contact was newly created.
func MergeImportedContact(ctx context.Context, db *sql.DB, accountID int64, contact Contact) (id int64, created bool, err error) {
	if strings.TrimSpace(contact.Name) == "" || !hasContactEmails(contact.Emails) {
		return 0, false, ErrInvalidContact
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("begin imported contact merge: %w", err)
	}
	defer tx.Rollback()

	// Attempt insertion first to acquire the writer lock without a
	// read-to-write upgrade. Name equality uses UNICODE_NOCASE.
	err = tx.QueryRowContext(ctx, `INSERT INTO contacts (account_id, name, organization, notes)
		VALUES (?, ?, ?, ?) ON CONFLICT(account_id, name) DO NOTHING RETURNING id`,
		accountID, contact.Name, contact.Organization, contact.Notes).Scan(&id)
	switch {
	case err == nil:
		created = true
	case errors.Is(err, sql.ErrNoRows):
		// Retain the identifier and omitted metadata. Separate distinct
		// imported notes from existing notes with a blank line.
		err = tx.QueryRowContext(ctx, `UPDATE contacts SET
			name = ?,
			organization = COALESCE(?, organization),
			notes = CASE
				WHEN ? IS NULL OR ? = '' OR notes = ? THEN notes
				WHEN notes IS NULL OR notes = '' THEN ?
				ELSE notes || char(10) || char(10) || ?
			END
			WHERE account_id = ? AND name = ? RETURNING id`,
			contact.Name, contact.Organization,
			contact.Notes, contact.Notes, contact.Notes, contact.Notes, contact.Notes,
			accountID, contact.Name).Scan(&id)
		if err != nil {
			return 0, false, fmt.Errorf("merge imported contact metadata: %w", err)
		}
	default:
		return 0, false, fmt.Errorf("insert imported contact: %w", err)
	}
	if err := writeContactValues(ctx, tx, id, contact.Emails, contact.Phones, false); err != nil {
		return 0, false, err
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("commit imported contact merge: %w", err)
	}
	return id, created, nil
}

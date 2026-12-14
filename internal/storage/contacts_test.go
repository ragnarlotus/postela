package storage

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestContactLifecycle(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)
	org, notes := "École", "Private notes"
	id, err := CreateContact(ctx, db, account, Contact{
		Name: "Łukasz", Emails: []string{"shared@example.com", "SHARED@example.com", "second@example.com"},
		Phones: []string{"+34123", "+34123"}, Organization: &org, Notes: &notes,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateContact(ctx, db, account, Contact{Name: "łUKASZ", Emails: []string{"other@example.com"}}); !errors.Is(err, ErrContactNameAlreadyExists) {
		t.Fatalf("duplicate name: %v", err)
	}
	otherID, err := CreateContact(ctx, db, other, Contact{Name: "łukasz", Emails: []string{"shared@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateContact(ctx, db, account, Contact{Name: "José", Emails: []string{"shared@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateContact(ctx, db, account, Contact{Name: "Jose", Emails: []string{"jose@example.com"}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"ŁUK", "SECOND@", "4123", "éCOLE"} {
		items, err := GetContacts(ctx, db, account, q)
		if err != nil || len(items) != 1 || items[0].ID != id {
			t.Fatalf("search %q: %+v, %v", q, items, err)
		}
		if !reflect.DeepEqual(items[0].Emails, []string{"second@example.com", "shared@example.com"}) ||
			!reflect.DeepEqual(items[0].Phones, []string{"+34123"}) {
			t.Fatalf("unexpected child collections: %+v", items[0])
		}
	}
	for _, q := range []string{"private notes", "Lukasz", "%", "_"} {
		items, err := GetContacts(ctx, db, account, q)
		if err != nil || items == nil || len(items) != 0 {
			t.Fatalf("search %q should be empty: %+v, %v", q, items, err)
		}
	}
	items, err := GetContacts(ctx, db, account, "jose")
	if err != nil || len(items) != 1 || items[0].Name != "Jose" {
		t.Fatalf("accent-sensitive search: %+v, %v", items, err)
	}
	items, err = GetContacts(ctx, db, account, "SHARED@")
	if err != nil || len(items) != 2 {
		t.Fatalf("shared address search: %+v, %v", items, err)
	}
	items, err = GetContacts(ctx, db, other, "")
	if err != nil || len(items) != 1 || items[0].ID != otherID || items[0].Phones == nil || len(items[0].Phones) != 0 || items[0].Organization != nil || items[0].Notes != nil {
		t.Fatalf("other account: %+v, %v", items, err)
	}
	duplicate := "JOSÉ"
	if err := UpdateContact(ctx, db, account, id, ContactUpdate{Name: &duplicate}); !errors.Is(err, ErrContactNameAlreadyExists) {
		t.Fatalf("duplicate update: %v", err)
	}
	if err := UpdateContact(ctx, db, account, otherID, ContactUpdate{Emails: []string{"changed@example.com"}}); !errors.Is(err, ErrContactNotFound) {
		t.Fatalf("cross-account update: %v", err)
	}
	if err := DeleteContact(ctx, db, account, otherID); !errors.Is(err, ErrContactNotFound) {
		t.Fatalf("cross-account deletion: %v", err)
	}
	name := "ŁUKASZ"
	if err := UpdateContact(ctx, db, account, id, ContactUpdate{Name: &name, Phones: []string{}, SetOrganization: true}); err != nil {
		t.Fatal(err)
	}
	items, err = GetContacts(ctx, db, account, name)
	if err != nil || len(items) != 1 || items[0].Name != name || items[0].Phones == nil || len(items[0].Phones) != 0 || items[0].Organization != nil || items[0].Notes == nil || *items[0].Notes != notes || len(items[0].Emails) != 2 {
		t.Fatalf("partial update: %+v, %v", items, err)
	}
	if err := UpdateContact(ctx, db, account, id, ContactUpdate{Emails: []string{}}); !errors.Is(err, ErrInvalidContact) {
		t.Fatalf("empty email update: %v", err)
	}
	if err := UpdateContact(ctx, db, account, id, ContactUpdate{Emails: []string{"new@example.com"}, SetNotes: true}); err != nil {
		t.Fatal(err)
	}
	items, err = GetContacts(ctx, db, account, "new@example.com")
	if err != nil || len(items) != 1 || items[0].Notes != nil || !reflect.DeepEqual(items[0].Emails, []string{"new@example.com"}) {
		t.Fatalf("replacement: %+v, %v", items, err)
	}
	if err := DeleteContact(ctx, db, account, id); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_emails WHERE contact_id = ?", 0, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM contacts WHERE id = ?", 1, second)
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_emails WHERE contact_id = ?", 1, otherID)
}

func TestContactMutationsRollBack(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	if _, err := CreateContact(ctx, db, account, Contact{Name: "Empty"}); !errors.Is(err, ErrInvalidContact) {
		t.Fatalf("missing emails: %v", err)
	}
	id, err := CreateContact(ctx, db, account, Contact{Name: "Original", Emails: []string{"old@example.com"}, Phones: []string{"123"}})
	if err != nil {
		t.Fatal(err)
	}
	schemaExec(t, db, "CREATE TRIGGER reject_contact_phone BEFORE INSERT ON contact_phones WHEN NEW.phone = 'reject' BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	name := "Changed"
	if err := UpdateContact(ctx, db, account, id, ContactUpdate{Name: &name, Emails: []string{"new@example.com"}, Phones: []string{"reject"}}); err == nil {
		t.Fatal("expected update failure")
	}
	if _, err := CreateContact(ctx, db, account, Contact{Name: "Rejected", Emails: []string{"new@example.com"}, Phones: []string{"reject"}}); err == nil {
		t.Fatal("expected creation failure")
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM contacts WHERE account_id = ?", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM contacts WHERE id = ? AND name = 'Original'", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_emails WHERE contact_id = ? AND email = 'old@example.com'", 1, id)
	schemaCount(t, db, "SELECT COUNT(*) FROM contact_phones WHERE contact_id = ? AND phone = '123'", 1, id)
}

func TestConcurrentContactCreationRejectsDuplicateNames(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, name := range []string{"Álvaro", "áLVARO"} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			<-start
			_, err := CreateContact(ctx, db, account, Contact{Name: name, Emails: []string{"user@example.com"}})
			results <- err
		}(name)
	}
	close(start)
	wg.Wait()
	close(results)
	success, duplicate := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrContactNameAlreadyExists):
			duplicate++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || duplicate != 1 {
		t.Fatalf("success=%d duplicate=%d", success, duplicate)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM contacts WHERE account_id = ?", 1, account)
}

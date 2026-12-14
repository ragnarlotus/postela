package storage

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestTrustedSenderLifecycle(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)

	id, err := AddTrustedSender(ctx, db, account, "Info@example.com")
	if err != nil || id <= 0 {
		t.Fatalf("add trusted sender: id=%d err=%v", id, err)
	}
	if _, err := AddTrustedSender(ctx, db, account, "INFO@example.com"); !errors.Is(err, ErrTrustedSenderAlreadyExists) {
		t.Fatalf("duplicate sender: %v", err)
	}
	otherID, err := AddTrustedSender(ctx, db, other, "info@example.com")
	if err != nil || otherID == id {
		t.Fatalf("other account sender: id=%d err=%v", otherID, err)
	}
	for _, invalid := range []string{"", "example.com", "@example.com", "info@", "*@example.com", "info@*.example.com"} {
		if _, err := AddTrustedSender(ctx, db, account, invalid); !errors.Is(err, ErrInvalidTrustedSenderEmail) {
			t.Fatalf("invalid address %q: %v", invalid, err)
		}
	}
	items, err := GetTrustedSenders(ctx, db, account)
	if err != nil || len(items) != 1 || items[0].ID != id || items[0].Email != "Info@example.com" ||
		items[0].ContactNames == nil || len(items[0].ContactNames) != 0 {
		t.Fatalf("sender without contacts: %+v, %v", items, err)
	}
	first, err := CreateContact(ctx, db, account, Contact{Name: "Álvaro", Emails: []string{"INFO@example.com", "alternative@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateContact(ctx, db, account, Contact{Name: "José", Emails: []string{"info@example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreateContact(ctx, db, other, Contact{Name: "Other", Emails: []string{"info@example.com"}}); err != nil {
		t.Fatal(err)
	}
	items, err = GetTrustedSenders(ctx, db, account)
	if err != nil || len(items) != 1 || !reflect.DeepEqual(items[0].ContactNames, []string{"José", "Álvaro"}) {
		t.Fatalf("matching contacts: %+v, %v", items, err)
	}
	name := "Renamed"
	if err := UpdateContact(ctx, db, account, first, ContactUpdate{Name: &name}); err != nil {
		t.Fatal(err)
	}
	if err := DeleteContact(ctx, db, account, second); err != nil {
		t.Fatal(err)
	}
	items, err = GetTrustedSenders(ctx, db, account)
	if err != nil || len(items) != 1 || !reflect.DeepEqual(items[0].ContactNames, []string{"Renamed"}) {
		t.Fatalf("current contact names: %+v, %v", items, err)
	}
	if err := UpdateContact(ctx, db, account, first, ContactUpdate{Emails: []string{"new@example.com"}}); err != nil {
		t.Fatal(err)
	}
	items, err = GetTrustedSenders(ctx, db, account)
	if err != nil || len(items) != 1 || items[0].ContactNames == nil || len(items[0].ContactNames) != 0 {
		t.Fatalf("changed address: %+v, %v", items, err)
	}
	if err := DeleteTrustedSender(ctx, db, account, otherID); !errors.Is(err, ErrTrustedSenderNotFound) {
		t.Fatalf("cross-account deletion: %v", err)
	}
	if err := DeleteTrustedSender(ctx, db, account, id); err != nil {
		t.Fatal(err)
	}
	if err := DeleteTrustedSender(ctx, db, account, id); !errors.Is(err, ErrTrustedSenderNotFound) {
		t.Fatalf("missing sender deletion: %v", err)
	}
	items, err = GetTrustedSenders(ctx, db, account)
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("empty list: %+v, %v", items, err)
	}
	items, err = GetTrustedSenders(ctx, db, other)
	if err != nil || len(items) != 1 || items[0].ID != otherID || !reflect.DeepEqual(items[0].ContactNames, []string{"Other"}) {
		t.Fatalf("other account: %+v, %v", items, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM contacts WHERE id = ?", 1, first)
}

func TestConcurrentTrustedSenderCreation(t *testing.T) {
	db := openAccountTestDB(t)
	account, _ := identityTestAccounts(t, db)
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, email := range []string{"Info@example.com", "INFO@example.com"} {
		wg.Add(1)
		go func(email string) {
			defer wg.Done()
			<-start
			_, err := AddTrustedSender(context.Background(), db, account, email)
			results <- err
		}(email)
	}
	close(start)
	wg.Wait()
	close(results)
	success, duplicate := 0, 0
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, ErrTrustedSenderAlreadyExists):
			duplicate++
		default:
			t.Fatal(err)
		}
	}
	if success != 1 || duplicate != 1 {
		t.Fatalf("success=%d duplicate=%d", success, duplicate)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM trusted_senders WHERE account_id = ?", 1, account)
}

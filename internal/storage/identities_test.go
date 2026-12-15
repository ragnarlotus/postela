package storage

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"
)

func identityTestAccounts(t *testing.T, db *sql.DB) (int64, int64) {
	t.Helper()
	ctx := context.Background()
	first, err := RecordSuccessfulLogin(ctx, db, "first@example.com", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	second, err := RecordSuccessfulLogin(ctx, db, "second@example.com", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	return first, second
}

func TestSenderIdentityLifecycle(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)
	items, err := GetSenderIdentities(ctx, db, account)
	if err != nil || len(items) != 1 || !items[0].IsDefault || items[0].DisplayName != "" || items[0].ReplyTo != nil || items[0].Signature != nil {
		t.Fatalf("initial identities: %+v, %v", items, err)
	}
	initial := items[0].ID
	reply, signature := "reply@example.com", "Original"
	id, err := CreateSenderIdentity(ctx, db, account, "Alternative", &reply, &signature, false)
	if err != nil {
		t.Fatal(err)
	}
	otherItems, err := GetSenderIdentities(ctx, db, other)
	if err != nil || len(otherItems) != 1 {
		t.Fatalf("other identities: %+v, %v", otherItems, err)
	}
	yes, no := true, false
	if err := UpdateSenderIdentity(ctx, db, account, otherItems[0].ID, SenderIdentityUpdate{IsDefault: &yes}); !errors.Is(err, ErrSenderIdentityNotFound) {
		t.Fatalf("cross-account update: %v", err)
	}
	if err := DeleteSenderIdentity(ctx, db, account, otherItems[0].ID); !errors.Is(err, ErrSenderIdentityNotFound) {
		t.Fatalf("cross-account deletion: %v", err)
	}
	if err := UpdateSenderIdentity(ctx, db, account, initial, SenderIdentityUpdate{IsDefault: &no}); !errors.Is(err, ErrDefaultIdentityRequired) {
		t.Fatalf("clearing default: %v", err)
	}
	if err := DeleteSenderIdentity(ctx, db, account, initial); !errors.Is(err, ErrDefaultIdentityRequired) {
		t.Fatalf("deleting default: %v", err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND id = ? AND is_default = 1", 1, account, initial)
	name := "Renamed"
	if err := UpdateSenderIdentity(ctx, db, account, id, SenderIdentityUpdate{DisplayName: &name, SetReplyTo: true, IsDefault: &yes}); err != nil {
		t.Fatal(err)
	}
	items, err = GetSenderIdentities(ctx, db, account)
	if err != nil || len(items) != 2 || items[0].IsDefault || !items[1].IsDefault || items[1].DisplayName != name || items[1].ReplyTo != nil || items[1].Signature == nil || *items[1].Signature != signature {
		t.Fatalf("partial update: %+v, %v", items, err)
	}
	if err := UpdateSenderIdentity(ctx, db, account, id, SenderIdentityUpdate{SetSignature: true}); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE id = ? AND signature IS NULL AND reply_to IS NULL", 1, id)
	if err := DeleteSenderIdentity(ctx, db, account, initial); err != nil {
		t.Fatal(err)
	}
	newDefault, err := CreateSenderIdentity(ctx, db, account, "New default", nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE id = ? AND is_default = 1", 1, newDefault)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1", 1, other)
	items, err = GetSenderIdentities(ctx, db, -1)
	if err != nil || items == nil || len(items) != 0 {
		t.Fatalf("empty list: %+v, %v", items, err)
	}
}

func TestDefaultIdentityChangesRollBack(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	id, err := CreateSenderIdentity(ctx, db, account, "Alternative", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	schemaExec(t, db, "CREATE TRIGGER reject_identity_update BEFORE UPDATE ON sender_identities WHEN NEW.is_default = 1 BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	yes := true
	if err := UpdateSenderIdentity(ctx, db, account, id, SenderIdentityUpdate{IsDefault: &yes}); err == nil {
		t.Fatal("expected update failure")
	}
	schemaExec(t, db, "CREATE TRIGGER reject_identity_create BEFORE INSERT ON sender_identities BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	if _, err := CreateSenderIdentity(ctx, db, account, "Rejected", nil, nil, true); err == nil {
		t.Fatal("expected creation failure")
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1 AND display_name = ''", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ?", 2, account)
}

func TestConcurrentDefaultIdentityChanges(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	const workers = 8
	ids := make([]int64, workers)
	for i := range ids {
		id, err := CreateSenderIdentity(ctx, db, account, "Alternative", nil, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		ids[i] = id
	}
	start := make(chan struct{})
	results := make(chan error, workers)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id int64) {
			defer wg.Done()
			<-start
			yes := true
			results <- UpdateSenderIdentity(ctx, db, account, id, SenderIdentityUpdate{IsDefault: &yes})
		}(id)
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM sender_identities WHERE account_id = ? AND is_default = 1 AND display_name = 'Alternative'", 1, account)
}

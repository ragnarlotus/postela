package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func testClientLimits() ClientPreferenceLimits {
	return ClientPreferenceLimits{MaxClientsPerAccount: 3, MaxPreferencesPerClient: 4, MaxKeyChars: 10, MaxValueBytes: 64}
}

func clientValues(values map[string]string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		out[key] = json.RawMessage(value)
	}
	return out
}

func TestClientPreferenceValidationAndQuota(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)
	limits := testClientLimits()
	at := time.UnixMilli(2000)
	protection := map[string]bool{}
	if _, err := GetClientPreferences(ctx, db, account, ""); !errors.Is(err, ErrClientIDRequired) {
		t.Fatalf("missing client ID: %v", err)
	}
	values, err := GetClientPreferences(ctx, db, account, "Web")
	if err != nil || values == nil || len(values) != 0 {
		t.Fatalf("missing registration: %+v, %v", values, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences", 0)
	result, err := SetClientPreferences(ctx, db, account, "Web", clientValues(map[string]string{
		"": "true", "01234567890": "true", "large": `"`+strings.Repeat("x", 64)+`"`, "bad\nkey": "false",
	}), limits, protection, at)
	if err != nil || len(result.Saved) != 0 || len(result.Failed) != 4 ||
		result.Failed[""].Code != "invalid-key" || result.Failed["bad\nkey"].Code != "invalid-key" ||
		result.Failed["01234567890"].Code != "preference-key-too-long" ||
		result.Failed["large"].Code != "preference-value-too-large" {
		t.Fatalf("invalid batch: %+v, %v", result, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences", 0)
	result, err = SetClientPreferences(ctx, db, account, "Web", clientValues(map[string]string{
		"Key": "9007199254740993", "key": "null", "theme": `"<dark>"`, "éééééééééé": "[true,1]",
	}), limits, protection, at)
	if err != nil || len(result.Saved) != 4 || len(result.Failed) != 0 {
		t.Fatalf("valid batch: %+v, %v", result, err)
	}
	result, err = SetClientPreferences(ctx, db, account, "Web", clientValues(map[string]string{
		"Key": "false", "extra": "true", "theme": "invalid JSON",
	}), limits, protection, time.UnixMilli(3000))
	if err != nil || len(result.Saved) != 1 || result.Failed["extra"].Code != "preferences-limit-reached" ||
		result.Failed["theme"].Code != "invalid-value" {
		t.Fatalf("partial batch: %+v, %v", result, err)
	}
	values, err = GetClientPreferences(ctx, db, account, "Web")
	if err != nil || len(values) != 4 || string(values["Key"]) != "false" || string(values["key"]) != "null" ||
		string(values["theme"]) != `"<dark>"` || string(values["éééééééééé"]) != "[true,1]" {
		t.Fatalf("stored values: %+v, %v", values, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'Web' AND last_login_at = 2000", 1, account)
	for _, scope := range []struct{ account int64; client string }{{account, "web"}, {other, "Web"}} {
		values, err := GetClientPreferences(ctx, db, scope.account, scope.client)
		if err != nil || len(values) != 0 {
			t.Fatalf("scope leak: %+v, %v", values, err)
		}
	}
	if _, err := SetClientPreferences(ctx, db, account, "Web", clientValues(map[string]string{
		"a":"1", "b":"2", "c":"3", "d":"4", "Key":"true",
	}), limits, protection, at); !errors.Is(err, ErrPreferencesLimitReached) {
		t.Fatalf("request limit: %v", err)
	}
	values, err = GetClientPreferences(ctx, db, account, "Web")
	if err != nil || string(values["Key"]) != "false" {
		t.Fatalf("oversized request changed existing data: %+v, %v", values, err)
	}
}

func TestClientPreferenceRotationAndRollback(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)
	limits := testClientLimits()
	empty := map[string]bool{}
	for i, client := range []string{"old", "middle", "new"} {
		if _, err := SetClientPreferences(ctx, db, account, client, clientValues(map[string]string{"value":"1"}), limits, empty, time.UnixMilli(int64(i+1)*1000)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SetClientPreferences(ctx, db, other, "middle", clientValues(map[string]string{"value":"2"}), limits, empty, time.UnixMilli(1000)); err != nil {
		t.Fatal(err)
	}
	at := time.UnixMilli(4000)
	allProtected := map[string]bool{"old":true, "middle":true, "new":true}
	if _, err := SetClientPreferences(ctx, db, account, "blocked", clientValues(map[string]string{"value":"1"}), limits, allProtected, at); !errors.Is(err, ErrClientLimitReached) {
		t.Fatalf("protected rotation: %v", err)
	}
	if _, err := SetClientPreferences(ctx, db, account, "new", clientValues(map[string]string{"value":"2"}), limits, allProtected, at); err != nil {
		t.Fatalf("existing application update: %v", err)
	}
	result, err := SetClientPreferences(ctx, db, account, "invalid", clientValues(map[string]string{"":"1"}), limits, empty, at)
	if err != nil || len(result.Saved) != 0 {
		t.Fatalf("invalid save: %+v, %v", result, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 3, account)
	schemaExec(t, db, "CREATE TRIGGER reject_new_client BEFORE INSERT ON client_preferences WHEN NEW.client_id = 'replacement' BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	protected := map[string]bool{"old":true}
	if _, err := SetClientPreferences(ctx, db, account, "replacement", clientValues(map[string]string{"value":"1"}), limits, protected, at); err == nil {
		t.Fatal("expected insertion failure")
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'middle'", 1, account)
	schemaExec(t, db, "DROP TRIGGER reject_new_client")
	if _, err := SetClientPreferences(ctx, db, account, "replacement", clientValues(map[string]string{"value":"1"}), limits, protected, at); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 3, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'old'", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'middle'", 0, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'replacement' AND last_login_at = 4000", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'middle'", 1, other)
}

func TestConcurrentClientPreferenceWrites(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	limits := testClientLimits()
	limits.MaxClientsPerAccount = 1
	limits.MaxPreferencesPerClient = 2
	at := time.UnixMilli(1000)
	protected := map[string]bool{"Web":true}
	start := make(chan struct{})
	type outcome struct {
		result ClientPreferenceWriteResult
		err error
	}
	results := make(chan outcome, 3)
	var wg sync.WaitGroup
	for _, key := range []string{"a", "b", "c"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			<-start
			result, err := SetClientPreferences(ctx, db, account, "Web", clientValues(map[string]string{key:"1"}), limits, protected, at)
			results <- outcome{result, err}
		}(key)
	}
	close(start)
	wg.Wait()
	close(results)
	saved, failed := 0, 0
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		saved += len(r.result.Saved)
		failed += len(r.result.Failed)
	}
	values, err := GetClientPreferences(ctx, db, account, "Web")
	if err != nil || saved != 2 || failed != 1 || len(values) != 2 {
		t.Fatalf("concurrent quota: saved=%d failed=%d values=%+v err=%v", saved, failed, values, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 1, account)
}

func TestInactiveClientPreferenceCleanup(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)

	// Use a fixed millisecond cutoff to verify the strict age comparison.
	cutoff := time.UnixMilli(5000)
	for _, entry := range []struct {
		accountID int64
		clientID string
		lastLogin int64
	}{
		{account, "expired", 4999},
		{account, "protected", 1000},
		{account, "Protected", 1000},
		{account, "disconnected", 1000},
		{account, "boundary", 5000},
		{account, "recent", 5001},
		{account, "login-after-scan", 1000},
		{other, "expired", 1000},
	} {
		schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, ?, '{}', ?)", entry.accountID, entry.clientID, entry.lastLogin)
	}

	accounts, err := InactiveClientPreferenceAccounts(ctx, db, cutoff)
	if err != nil || !reflect.DeepEqual(accounts, []InactiveClientPreferenceAccount{
		{ID: account, Email: "first@example.com"},
		{ID: other, Email: "second@example.com"},
	}) {
		t.Fatalf("inactive accounts: %v, %v", accounts, err)
	}
	// A login between the candidate scan and deletion invalidates the
	// previous candidate without changing its preferences.
	if _, err := RecordSuccessfulLogin(ctx, db, "first@example.com", "login-after-scan", time.UnixMilli(6000)); err != nil {
		t.Fatal(err)
	}
	if _, err := DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: account, Email: "first@example.com"}, cutoff, nil); err == nil {
		t.Fatal("cleanup without explicit session protection was allowed")
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 7, account)
	protected := map[string]bool{"protected": true, "disconnected": true, "expired": false}
	deleted, err := DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: account, Email: "first@example.com"}, cutoff, protected)
	if err != nil || deleted != 2 {
		t.Fatalf("cleanup: deleted=%d err=%v", deleted, err)
	}
	for _, id := range []string{"protected", "disconnected", "boundary", "recent", "login-after-scan"} {
		schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = ?", 1, account, id)
	}
	for _, id := range []string{"expired", "Protected"} {
		schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = ?", 0, account, id)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 1, other)

	// A subsequent run can remove registrations after their sessions expire.
	deleted, err = DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: account, Email: "first@example.com"}, cutoff, map[string]bool{})
	if err != nil || deleted != 2 {
		t.Fatalf("second cleanup: deleted=%d err=%v", deleted, err)
	}
	deleted, err = DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: other, Email: "second@example.com"}, cutoff, map[string]bool{})
	if err != nil || deleted != 1 {
		t.Fatalf("other cleanup: deleted=%d err=%v", deleted, err)
	}
	accounts, err = InactiveClientPreferenceAccounts(ctx, db, cutoff)
	if err != nil || accounts == nil || len(accounts) != 0 {
		t.Fatalf("remaining inactive accounts: %v, %v", accounts, err)
	}
}

func TestInactiveClientPreferenceCleanupRollbackAndFreedQuota(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	limits := testClientLimits()
	limits.MaxClientsPerAccount = 2
	protected := map[string]bool{}
	for _, id := range []string{"first", "second"} {
		if _, err := SetClientPreferences(ctx, db, account, id, clientValues(map[string]string{"value": "1"}), limits, protected, time.UnixMilli(1000)); err != nil {
			t.Fatal(err)
		}
	}
	schemaExec(t, db, "CREATE TRIGGER reject_cleanup BEFORE DELETE ON client_preferences WHEN OLD.client_id = 'second' BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	cutoff := time.UnixMilli(2000)
	if deleted, err := DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: account, Email: "first@example.com"}, cutoff, protected); err == nil || deleted != 0 {
		t.Fatalf("expected atomic cleanup failure: deleted=%d err=%v", deleted, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 2, account)
	schemaExec(t, db, "DROP TRIGGER reject_cleanup")
	deleted, err := DeleteInactiveClientPreferences(ctx, db, InactiveClientPreferenceAccount{ID: account, Email: "first@example.com"}, cutoff, map[string]bool{"second": true})
	if err != nil || deleted != 1 {
		t.Fatalf("cleanup: deleted=%d err=%v", deleted, err)
	}
	// A freed slot can be reused without evicting the protected registration.
	if _, err := SetClientPreferences(ctx, db, account, "new", clientValues(map[string]string{"value": "2"}), limits, map[string]bool{"second": true}, time.UnixMilli(3000)); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 2, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'second'", 1, account)
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND client_id = 'new'", 1, account)
}

func TestInactiveClientPreferenceCleanupRejectsReusedAccountID(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	cutoff := time.UnixMilli(5000)
	schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, 'old', '{}', 1000)", account)
	candidates, err := InactiveClientPreferenceAccounts(ctx, db, cutoff)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("inactive candidates: %v, %v", candidates, err)
	}
	if err := DeleteAccount(ctx, db, account); err != nil {
		t.Fatal(err)
	}
	// Explicitly reuse the numeric ID with a different account identity.
	schemaExec(t, db, "INSERT INTO accounts (id, email, created_at, last_login_at) VALUES (?, 'replacement@example.com', 1000, 1000)", account)
	schemaExec(t, db, "INSERT INTO client_preferences VALUES (?, 'replacement', '{}', 1000)", account)
	deleted, err := DeleteInactiveClientPreferences(ctx, db, candidates[0], cutoff, map[string]bool{})
	if err != nil || deleted != 0 {
		t.Fatalf("stale candidate deleted %d registrations: %v", deleted, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ?", 1, account)
}

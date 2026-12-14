package storage

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync"
	"testing"
)

func TestUserPreferenceOverrideLifecycle(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, other := identityTestAccounts(t, db)

	values, err := GetUserPreferenceOverrides(ctx, db, account)
	if err != nil || values == nil || len(values) != 0 {
		t.Fatalf("missing overrides: %+v, %v", values, err)
	}
	values, err = UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		delete(values, "page_size")
		return nil
	})
	if err != nil || len(values) != 0 {
		t.Fatalf("empty reset: %+v, %v", values, err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM user_preferences", 0)

	values, err = UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("100")
		values["thread_view"] = json.RawMessage("false")
		values["timezone"] = json.RawMessage(`"Europe/Madrid"`)
		values["special_folders"] = json.RawMessage(`{"sent":"INBOX.Sent","trash":"INBOX.Trash"}`)
		return nil
	})
	if err != nil || len(values) != 4 {
		t.Fatalf("initial overrides: %+v, %v", values, err)
	}
	values, err = UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		delete(values, "timezone")
		delete(values, "page_size")
		var folders map[string]string
		if err := json.Unmarshal(values["special_folders"], &folders); err != nil {
			return err
		}
		delete(folders, "trash")
		updated, err := json.Marshal(folders)
		if err != nil {
			return err
		}
		values["special_folders"] = updated
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]json.RawMessage{
		"thread_view": json.RawMessage("false"),
		"special_folders": json.RawMessage(`{"sent":"INBOX.Sent"}`),
	}
	if !reflect.DeepEqual(values, expected) {
		t.Fatalf("partial reset: %+v", values)
	}
	stored, err := GetUserPreferenceOverrides(ctx, db, account)
	if err != nil || !reflect.DeepEqual(stored, expected) {
		t.Fatalf("stored overrides: %+v, %v", stored, err)
	}
	otherValues, err := GetUserPreferenceOverrides(ctx, db, other)
	if err != nil || len(otherValues) != 0 {
		t.Fatalf("unrelated account: %+v, %v", otherValues, err)
	}
	if _, err := UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		clear(values)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	schemaCount(t, db, "SELECT COUNT(*) FROM user_preferences WHERE account_id = ?", 0, account)
}

func TestUserPreferenceUpdateRollsBack(t *testing.T) {
	db := openAccountTestDB(t)
	ctx := context.Background()
	account, _ := identityTestAccounts(t, db)
	if _, err := UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("100")
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	rejected := errors.New("validation failed")
	if _, err := UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("200")
		return rejected
	}); !errors.Is(err, rejected) {
		t.Fatalf("expected validation failure: %v", err)
	}
	if _, err := UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("invalid JSON")
		return nil
	}); err == nil {
		t.Fatal("expected invalid JSON failure")
	}

	schemaExec(t, db, "CREATE TRIGGER reject_preference_update BEFORE UPDATE ON user_preferences BEGIN SELECT RAISE(ABORT, 'test failure'); END")
	if _, err := UpdateUserPreferenceOverrides(ctx, db, account, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("150")
		return nil
	}); err == nil {
		t.Fatal("expected persistence failure")
	}
	values, err := GetUserPreferenceOverrides(ctx, db, account)
	if err != nil || string(values["page_size"]) != "100" {
		t.Fatalf("stored overrides changed: %+v, %v", values, err)
	}
	if _, err := UpdateUserPreferenceOverrides(ctx, db, -1, func(values map[string]json.RawMessage) error {
		values["page_size"] = json.RawMessage("100")
		return nil
	}); err == nil {
		t.Fatal("expected missing account failure")
	}
}

func TestConcurrentUserPreferenceUpdatesPreserveUnrelatedKeys(t *testing.T) {
	db := openAccountTestDB(t)
	account, _ := identityTestAccounts(t, db)
	start := make(chan struct{})
	results := make(chan error, 3)
	var wg sync.WaitGroup
	for key, value := range map[string]string{"page_size":"100", "thread_view":"false", "message_format":`"text"`} {
		wg.Add(1)
		go func(key, value string) {
			defer wg.Done()
			<-start
			_, err := UpdateUserPreferenceOverrides(context.Background(), db, account, func(values map[string]json.RawMessage) error {
				values[key] = json.RawMessage(value)
				return nil
			})
			results <- err
		}(key, value)
	}
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	values, err := GetUserPreferenceOverrides(context.Background(), db, account)
	if err != nil || len(values) != 3 || string(values["page_size"]) != "100" ||
		string(values["thread_view"]) != "false" || string(values["message_format"]) != `"text"` {
		t.Fatalf("concurrent overrides: %+v, %v", values, err)
	}
}

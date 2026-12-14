package server

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestResolveGeneralPreferences(t *testing.T) {
	cfg := testLoginConfig()
	cfg.AccountPreferences.PageSize = 50
	cfg.AccountPreferences.DeleteToTrash = true
	cfg.AccountPreferences.ThreadView = true
	cfg.AccountPreferences.ThreadMultifolder = false
	cfg.AccountPreferences.MarkAsRead = true
	cfg.AccountPreferences.MessageFormat = "html"
	cfg.AccountPreferences.Sort.By = "date"
	cfg.AccountPreferences.Sort.Direction = "desc"

	defaults, unavailable, err := resolveGeneralPreferences(cfg, nil)
	if err != nil || unavailable {
		t.Fatalf("resolve defaults: %v, %v", unavailable, err)
	}
	expected := map[string]json.RawMessage{
		"page_size": json.RawMessage("50"),
		"delete_to_trash": json.RawMessage("true"),
		"thread_view": json.RawMessage("true"),
		"thread_multifolder": json.RawMessage("false"),
		"mark_as_read": json.RawMessage("true"),
		"message_format": json.RawMessage(`"html"`),
		"sort": json.RawMessage(`{"by":"date","direction":"desc"}`),
	}
	if !reflect.DeepEqual(defaults, expected) {
		t.Fatal("incorrect effective defaults")
	}
	if _, ok := defaults["timezone"]; ok {
		t.Fatal("timezone default was invented")
	}
	overrides := map[string]json.RawMessage{
		"page_size": json.RawMessage("100"),
		"thread_view": json.RawMessage("false"),
		"thread_multifolder": json.RawMessage("true"),
		"delete_to_trash": json.RawMessage("false"),
		"mark_as_read": json.RawMessage("false"),
		"message_format": json.RawMessage(`"text"`),
		"sort": json.RawMessage(`{"by":"subject","direction":"asc"}`),
		"timezone": json.RawMessage(`"UTC"`),
		"special_folders": json.RawMessage(`{"sent":"Sent"}`),
	}
	effective, unavailable, err := resolveGeneralPreferences(cfg, overrides)
	if err != nil || unavailable {
		t.Fatalf("resolve overrides: %v, %v", unavailable, err)
	}
	for key, raw := range overrides {
		if key == "special_folders" {
			if _, ok := effective[key]; ok {
				t.Fatal("unverified special folder mapping exposed as effective")
			}
			continue
		}
		if string(effective[key]) != string(raw) {
			t.Fatalf("override for %s not applied", key)
		}
	}
	effective["page_size"][0] = '9'
	if string(overrides["page_size"]) != "100" {
		t.Fatal("effective preference aliased persisted input")
	}
}

func TestResolveGeneralPreferencesPageSizeFallback(t *testing.T) {
	cfg := testLoginConfig()
	cfg.AccountPreferences.PageSize = 50
	overrides := map[string]json.RawMessage{"page_size":json.RawMessage("100")}
	cfg.Pagination.MaxPageSize = 80
	effective, unavailable, err := resolveGeneralPreferences(cfg, overrides)
	if err != nil || !unavailable || string(effective["page_size"]) != "50" {
		t.Fatal("out-of-range saved preference did not use configured default")
	}
	if string(overrides["page_size"]) != "100" {
		t.Fatal("saved override was changed")
	}
	cfg.Pagination.MaxPageSize = 100
	effective, unavailable, err = resolveGeneralPreferences(cfg, overrides)
	if err != nil || unavailable || string(effective["page_size"]) != "100" {
		t.Fatal("saved preference did not become effective again")
	}
	cfg.AccountPreferences.PageSize = 75
	effective, unavailable, err = resolveGeneralPreferences(cfg, nil)
	if err != nil || unavailable || string(effective["page_size"]) != "75" {
		t.Fatal("administrator default change was not reflected")
	}
}

func TestResolveGeneralPreferencesInvalidStoredValues(t *testing.T) {
	cfg := testLoginConfig()
	cfg.AccountPreferences.PageSize = 50
	for _, tc := range []struct{ key, value string }{
		{"page_size", "null"},
		{"page_size", "0"},
		{"page_size", "1.5"},
		{"thread_view", "null"},
		{"mark_as_read", `"true"`},
		{"message_format", `"markdown"`},
		{"sort", `{"by":"folder","direction":"asc"}`},
		{"sort", `{"by":"date","direction":"desc","extra":"value"}`},
		{"sort", `{"by":"date"}`},
		{"timezone", "null"},
		{"timezone", `"Local"`},
		{"timezone", `"Invalid/Unknown"`},
		{"theme", `"dark"`},
	} {
		got, _, err := resolveGeneralPreferences(cfg, map[string]json.RawMessage{tc.key:json.RawMessage(tc.value)})
		if err == nil || got != nil {
			t.Fatalf("invalid stored preference accepted: %s", tc.key)
		}
	}
}

package server

import (
	"encoding/json"
	"math"
	"time"
	"reflect"
	"strings"
	"testing"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
)

func testLoginConfig() config.Config {
	var cfg config.Config
	interval, timeout := int64(2000), int64(5000)
	cfg.WebSocket.ReconnectAttempts = 3
	cfg.WebSocket.ReconnectIntervalMS = &interval
	cfg.WebSocket.ConnectTimeoutMS = &timeout
	cfg.Pagination.MinPageSize = 10
	cfg.Pagination.MaxPageSize = 200
	cfg.Search.MaxResults = 10000
	cfg.Search.SortBy = "folder"
	cfg.Search.SortDirection = "asc"
	cfg.Folders.AllowDeleteNonemptyFolders = true
	cfg.Folders.AllowRecursiveFolderDeletion = false
	cfg.Folders.AllowDeleteSpecialFolders = true
	cfg.ClientPreferences.MaxPreferencesPerClient = 200
	cfg.ClientPreferences.MaxKeyChars = 128
	cfg.ClientPreferences.MaxValueBytes = 65536
	cfg.Composition.MaxAttachmentSize = config.ResourceLimit{Value: 1000000}
	cfg.Composition.MaxMessageSize = config.ResourceLimit{Value: 2000000}
	cfg.Server.PublicURL = "https://private.example.test:8443"
	cfg.Database.Path = "private-database-path"
	cfg.Mail.Domains = map[string]config.MailDomain{"private.example.test": {}}
	return cfg
}

func TestLoginServerConfigProjection(t *testing.T) {
	got, err := loginServerConfig(testLoginConfig())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	expected := map[string]any{
		"reconnect_attempts": float64(3),
		"reconnect_interval_ms": float64(2000),
		"connect_timeout_ms": float64(5000),
		"page_size_min": float64(10),
		"page_size_max": float64(200),
		"search_max_results": float64(10000),
		"allow_delete_nonempty_folders": true,
		"allow_recursive_folder_deletion": false,
		"allow_delete_special_folders": true,
		"search_sort_by": "folder",
		"search_sort_direction": "asc",
		"max_preferences_per_client": float64(200),
		"client_preferences_max_key_chars": float64(128),
		"client_preferences_max_value_bytes": float64(65536),
		"max_attachment_size": float64(1000000),
		"max_message_size": float64(2000000),
	}
	if !reflect.DeepEqual(fields, expected) {
		t.Fatalf("unexpected public server configuration: %s", encoded)
	}
}

func TestLoginServerConfigRejectsUnresolvedValues(t *testing.T) {
	for _, change := range []func(*config.Config){
		func(c *config.Config) { c.WebSocket.ReconnectIntervalMS = nil },
		func(c *config.Config) { c.WebSocket.ConnectTimeoutMS = nil },
		func(c *config.Config) { *c.WebSocket.ConnectTimeoutMS = 0 },
		func(c *config.Config) { c.WebSocket.ReconnectAttempts = 4 },
		func(c *config.Config) { c.Composition.MaxAttachmentSize = config.ResourceLimit{Automatic:true} },
		func(c *config.Config) { c.Composition.MaxMessageSize = config.ResourceLimit{} },
	} {
		cfg := testLoginConfig()
		change(&cfg)
		if _, err := loginServerConfig(cfg); err == nil {
			t.Fatal("unresolved runtime configuration accepted")
		}
	}
}

func TestLoginResponseTransportAndPreferences(t *testing.T) {
	cfg, err := loginServerConfig(testLoginConfig())
	if err != nil {
		t.Fatal(err)
	}
	userPrefs := map[string]json.RawMessage{"page_size": json.RawMessage("50")}
	clientPrefs := map[string]json.RawMessage{"theme": json.RawMessage(`"dark"`)}
	const token = "sensitive-session-token"
	for _, tc := range []struct {
		transport session.Transport
		clientID string
		prefs map[string]json.RawMessage
		wantClient string
	}{
		{session.TransportCookie, "", nil, "null"},
		{session.TransportCookie, "web", map[string]json.RawMessage{}, "{}"},
		{session.TransportBearer, "desktop", clientPrefs, `{"theme":"dark"}`},
		{session.TransportBearer, "", clientPrefs, "null"},
	} {
		identity := session.Identity{Email:"user@example.com", ClientID:tc.clientID, Transport:tc.transport}
		response, err := loginResponse(identity, token, cfg, userPrefs, tc.prefs)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(response)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		if string(fields["email"]) != `"user@example.com"` ||
			string(fields["user_preferences"]) != `{"page_size":50}` ||
			string(fields["client_preferences"]) != tc.wantClient ||
			fields["server_config"] == nil || fields["client_id"] != nil {
			t.Fatalf("unexpected login response fields")
		}
		if tc.transport == session.TransportCookie {
			if len(fields) != 4 || fields["token"] != nil || strings.Contains(string(encoded), token) {
				t.Fatal("cookie credential leaked in JSON")
			}
		} else if len(fields) != 5 || string(fields["token"]) != `"sensitive-session-token"` {
			t.Fatal("bearer credential omitted")
		}
	}
}

func TestLoginResponseRejectsIncompleteData(t *testing.T) {
	cfg, err := loginServerConfig(testLoginConfig())
	if err != nil {
		t.Fatal(err)
	}
	identity := session.Identity{Email:"user@example.com", ClientID:"desktop", Transport:session.TransportCookie}
	empty := map[string]json.RawMessage{}
	if _, err := loginResponse(identity, "token", cfg, empty, nil); err == nil {
		t.Fatal("unretrieved client preferences accepted")
	}
	if _, err := loginResponse(identity, "token", cfg, nil, empty); err == nil {
		t.Fatal("unresolved user preferences accepted")
	}
	if _, err := loginResponse(identity, "", cfg, empty, empty); err == nil {
		t.Fatal("missing token accepted")
	}
	identity.Transport = "invalid"
	if _, err := loginResponse(identity, "token", cfg, empty, empty); err == nil {
		t.Fatal("unsupported transport accepted")
	}
}

func TestLoginServerConfigRejectsOverflowingInitialConnectionWindow(t *testing.T) {
	cfg := testLoginConfig()
	cfg.WebSocket.ReconnectAttempts = 1
	*cfg.WebSocket.ConnectTimeoutMS = 1
	*cfg.WebSocket.ReconnectIntervalMS = math.MaxInt64/int64(time.Millisecond)-1001
	if _, err := cfg.SessionRetention(); err != nil {
		t.Fatal("retention should be representable")
	}
	if _, err := loginServerConfig(cfg); err == nil {
		t.Fatal("unrepresentable initial connection window exposed to client")
	}
}

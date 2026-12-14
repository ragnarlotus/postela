package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

func openLoginTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := storage.Open(ctx, dir, "data/postela.sqlite", 4, 5000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	backups, err := storage.NewBackups(db, dir, "automatic", "migration", 7)
	if err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, backups, slog.New(slog.NewJSONHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestReadLoginPreferences(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.AccountPreferences.PageSize = 50
	cfg.AccountPreferences.MessageFormat = "html"
	cfg.AccountPreferences.Sort.By = "date"
	cfg.AccountPreferences.Sort.Direction = "desc"
	cfg.Pagination.MaxPageSize = 80
	globalSent, domainSent := "Global Sent", "Domain Sent"
	cfg.Mail.SpecialFolders.Sent = &globalSent
	cfg.Mail.Domains["example.com"] = config.MailDomain{SpecialFolders: config.SpecialFolders{Sent: &domainSent}}
	inventory := []*wireimap.ListData{
		{Mailbox:"Global Sent"},
		{Mailbox:"Domain Sent"},
		{Mailbox:"User Sent"},
		{Mailbox:"Drafts", Attrs:[]wireimap.MailboxAttr{`\Drafts`}},
		{Mailbox:"Trash", Attrs:[]wireimap.MailboxAttr{`\Trash`}},
		{Mailbox:"Junk", Attrs:[]wireimap.MailboxAttr{`\Junk`}},
	}
	assertCount := func(query string, want int) {
		t.Helper()
		var count int
		if err := db.QueryRowContext(ctx, query).Scan(&count); err != nil || count != want {
			t.Fatalf("unexpected database count: got %d, want %d, error %v", count, want, err)
		}
	}

	id, effective, client, err := readLoginPreferences(ctx, db, cfg, "user@example.com", "Web", inventory)
	if err != nil || id != 0 || client == nil || len(client) != 0 {
		t.Fatalf("first login read: %v", err)
	}
	if string(effective.Values["page_size"]) != "50" ||
		string(effective.Values["special_folders"]) != `{"archive":null,"drafts":"Drafts","junk":"Junk","sent":"Domain Sent","trash":"Trash"}` ||
		!reflect.DeepEqual(effective.UnavailableSpecialFolders, []string{"archive"}) {
		t.Fatal("incorrect first login defaults")
	}
	assertCount("SELECT COUNT(*) FROM accounts", 0)
	assertCount("SELECT COUNT(*) FROM client_preferences", 0)

	accountID, err := storage.RecordSuccessfulLogin(ctx, db, "user@example.com", "User", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := storage.RecordSuccessfulLogin(ctx, db, "other@example.com", "Other", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	stored := `{"page_size":100,"special_folders":{"sent":"User Sent","trash":null},"timezone":"UTC"}`
	if _, err := db.ExecContext(ctx, "INSERT INTO user_preferences(account_id, preferences) VALUES (?, ?), (?, ?)", accountID, stored, otherID, `{"page_size":20}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO client_preferences(account_id, client_id, preferences, last_login_at) VALUES (?, 'Web', ?, 1000), (?, 'web', ?, 1000), (?, 'Web', ?, 1000)",
		accountID, `{"theme":"dark"}`, accountID, `{"theme":"light"}`, otherID, `{"theme":"other"}`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ clientID, want string }{
		{"Web", `{"theme":"dark"}`},
		{"web", `{"theme":"light"}`},
		{"New", "{}"},
		{"", "null"},
	} {
		id, effective, client, err = readLoginPreferences(ctx, db, cfg, "user@example.com", tc.clientID, inventory)
		if err != nil || id != accountID {
			t.Fatalf("existing login read: %v", err)
		}
		if !effective.PageSizeUnavailable || string(effective.Values["page_size"]) != "50" ||
			string(effective.Values["timezone"]) != `"UTC"` ||
			string(effective.Values["special_folders"]) != `{"archive":null,"drafts":"Drafts","junk":"Junk","sent":"User Sent","trash":null}` ||
			!reflect.DeepEqual(effective.UnavailableSpecialFolders, []string{"trash","archive"}) {
			t.Fatal("incorrect effective user preferences")
		}
		serverConfig, err := loginServerConfig(cfg)
		if err != nil {
			t.Fatal(err)
		}
		response, err := loginResponse(session.Identity{AccountID:id, Email:"user@example.com", ClientID:tc.clientID, Transport:session.TransportCookie},
			"token", serverConfig, effective.Values, client)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(response.ClientPreferences)
		if err != nil || string(raw) != tc.want {
			t.Fatalf("client preference snapshot did not match session: %s (%v)", raw, err)
		}
	}
	assertCount("SELECT COUNT(*) FROM accounts", 2)
	assertCount("SELECT COUNT(*) FROM client_preferences", 3)
	assertCount("SELECT COUNT(*) FROM accounts WHERE last_login_at = 1000", 2)
	assertCount("SELECT COUNT(*) FROM client_preferences WHERE last_login_at = 1000", 3)
	var unchanged string
	if err := db.QueryRowContext(ctx, "SELECT preferences FROM user_preferences WHERE account_id = ?", accountID).Scan(&unchanged); err != nil || unchanged != stored {
		t.Fatal("preference resolution rewrote persisted overrides")
	}
}

func TestReadLoginPreferencesFailure(t *testing.T) {
	ctx := context.Background()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	if _, _, _, err := readLoginPreferences(ctx, db, cfg, "user@unconfigured.example", "", nil); err == nil {
		t.Fatal("unconfigured account domain accepted")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := readLoginPreferences(ctx, db, cfg, "user@private.example.test", "", nil); err == nil {
		t.Fatal("database read failure treated as missing preferences")
	}
}

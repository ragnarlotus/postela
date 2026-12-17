package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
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

	accountID, err := storage.RecordSuccessfulLogin(ctx, db, "user@example.com", "", time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	otherID, err := storage.RecordSuccessfulLogin(ctx, db, "other@example.com", "", time.UnixMilli(1000))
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

func TestMonitoredLoginResolvesPreferencesBeforeAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db := openLoginTestDB(t)
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 3
	cfg.AccountPreferences.PageSize = 50
	cfg.AccountPreferences.MessageFormat = "html"
	cfg.AccountPreferences.Sort.By = "date"
	cfg.AccountPreferences.Sort.Direction = "desc"
	cfg.Mail.Domains["example.com"] = config.MailDomain{}
	registry, err := session.NewRegistry(4)
	if err != nil {
		t.Fatal(err)
	}
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	const email = "user@example.com"
	req := protocol.LoginRequest{Password: "password", ClientID: "Web", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
	var opened *imapclient.Client
	open := func(ctx context.Context) (*imapclient.Client, error) {
		c, err := loginTestMonitor(t, ctx)
		opened = c
		return c, err
	}
	failedInventory := errors.New("test LIST failure")
	readFailed := func(context.Context) ([]*wireimap.ListData, error) {
		return nil, failedInventory
	}
	got, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.UnixMilli(1000), open, readFailed, nil)
	if !errors.Is(err, failedInventory) || got.Token != "" || got.Session != (session.Session{}) {
		t.Fatalf("inventory failure did not prevent admission: %v", err)
	}
	if _, ok := monitors.Snapshot(email); ok || opened == nil {
		t.Fatal("inventory failure leaked or failed to open the initial monitor")
	}
	select {
	case <-opened.Done():
	case <-ctx.Done():
		t.Fatal("failed inventory left its initial monitor open")
	}
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM accounts")

	inventory := func(context.Context) ([]*wireimap.ListData, error) {
		if monitor, ok := monitors.Snapshot(email); !ok || monitor.Unavailable() {
			t.Error("inventory was read without an operational monitor")
		}
		return []*wireimap.ListData{{Mailbox: "Sent", Attrs: []wireimap.MailboxAttr{`\Sent`}}}, nil
	}
	first, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.UnixMilli(2000), open, inventory, nil)
	if err != nil || first.Token == "" || first.Session.AccountID <= 0 {
		t.Fatalf("first admission failed: %v", err)
	}
	if string(first.UserPreferences.Values["page_size"]) != "50" ||
		string(first.UserPreferences.Values["special_folders"]) != `{"archive":null,"drafts":null,"junk":null,"sent":"Sent","trash":null}` ||
		first.ClientPreferences == nil || len(first.ClientPreferences) != 0 ||
		first.ServerConfig.PageSizeMin != cfg.Pagination.MinPageSize {
		t.Fatal("first admission returned incorrect effective preferences")
	}
	assertLoginRows(t, db, 0, "SELECT COUNT(*) FROM client_preferences")
	if _, err := db.Exec("INSERT INTO client_preferences(account_id, client_id, preferences, last_login_at) VALUES (?, 'Web', '{\"theme\":\"dark\"}', 2000)", first.Session.AccountID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO user_preferences(account_id, preferences) VALUES (?, '{\"page_size\":75}')", first.Session.AccountID); err != nil {
		t.Fatal(err)
	}
	original, _ := monitors.Snapshot(email)
	got, err = registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.UnixMilli(3000), open, readFailed, nil)
	if !errors.Is(err, failedInventory) || got.Token != "" {
		t.Fatalf("additional login ignored inventory failure: %v", err)
	}
	if current, ok := monitors.Snapshot(email); !ok || current != original {
		t.Fatal("additional login failure affected existing monitoring")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 2000", first.Session.AccountID)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND last_login_at = 2000", first.Session.AccountID)
	second, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.UnixMilli(4000), open, inventory, nil)
	if err != nil || second.Token == "" || second.Session.AccountID != first.Session.AccountID {
		t.Fatalf("additional admission failed: %v", err)
	}
	if string(second.UserPreferences.Values["page_size"]) != "75" || string(second.ClientPreferences["theme"]) != `"dark"` {
		t.Fatal("stored preferences were not included in additional admission")
	}
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM accounts WHERE id = ? AND last_login_at = 4000", first.Session.AccountID)
	assertLoginRows(t, db, 1, "SELECT COUNT(*) FROM client_preferences WHERE account_id = ? AND last_login_at = 4000", first.Session.AccountID)
}

func TestHTTPSLoginRetainsInitialPreferenceDiagnostics(t *testing.T) {
	h,_,_,stop:=testHTTPSLoginHandler(t)
	defer stop()
	id,err:=storage.RecordSuccessfulLogin(context.Background(),h.db,"user@example.com","",time.Now())
	if err!=nil {t.Fatal(err)}
	stored:=`{"page_size":201}`
	if _,err:=h.db.Exec("INSERT INTO user_preferences(account_id, preferences) VALUES (?, ?)",id,stored);err!=nil {t.Fatal(err)}
	rec:=httptest.NewRecorder()
	h.ServeHTTP(rec,httpsLoginRequest(validLoginJSON))
	if rec.Code!=200 {t.Fatalf("login failed: %d",rec.Code)}
	var response protocol.LoginResponse
	if err:=json.Unmarshal(rec.Body.Bytes(),&response);err!=nil {t.Fatal(err)}
	if string(response.UserPreferences["page_size"])!="50" {t.Fatal("effective page size not returned")}
	cookies:=rec.Result().Cookies()
	if len(cookies)!=1 {t.Fatal("missing session cookie")}
	registry:=h.supervisor.registry
	_,attachment,err:=registry.ReserveAttachment(cookies[0].Value,session.TransportCookie,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=registry.ConfirmAttachment(attachment);err!=nil {t.Fatal(err)}
	diagnostics,err:=registry.TakeInitialPreferenceDiagnostics(attachment)
	if err!=nil || !diagnostics.PageSizeUnavailable || len(diagnostics.UnavailableSpecialFolders)!=4 {
		t.Fatalf("incorrect retained diagnostics: %+v, %v",diagnostics,err)
	}
	var unchanged string
	if err:=h.db.QueryRow("SELECT preferences FROM user_preferences WHERE account_id = ?",id).Scan(&unchanged);err!=nil||unchanged!=stored {
		t.Fatal("login rewrote the saved page size")
	}
}

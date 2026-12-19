package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func testHTTPSLoginHandler(t *testing.T) (*loginHandler, *atomic.Int32, *atomic.Int32, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cfg := testLoginConfig()
	cfg.Sessions.MaxSessionsPerAccount = 2
	cfg.AccountPreferences.PageSize = 50
	cfg.AccountPreferences.MessageFormat = "html"
	cfg.AccountPreferences.Sort.By = "date"
	cfg.AccountPreferences.Sort.Direction = "desc"
	cfg.Mail.Domains["example.com"] = config.MailDomain{Default: true}
	registry, err := session.NewRegistry(4)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	var lifecycle session.AccountLifecycle
	var monitors monitoring.Accounts
	var authenticated, opened atomic.Int32
	supervisor, err := newMonitorSupervisor(ctx, registry, &lifecycle, &monitors, time.Second, 5*time.Second,
		func(ctx context.Context, email, password string) (*imapclient.Client, error) {
			opened.Add(1)
			return loginTestMonitor(t, ctx)
		}, func(session.Session, *imapclient.Client) {}, func([]session.Session) {})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	handler, err := newLoginHandler(cfg, openLoginTestDB(t), testLoginProtection(t, true, io.Discard), origins, supervisor, 5*time.Second)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	// The IMAP package independently tests real encrypted authentication,
	// capability checks and LIST. Here use separate authenticated wire
	// clients with explicit fault injection at those three boundaries.
	handler.authenticate = func(ctx context.Context, server config.ResolvedMailServer, password string,
		_ *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		authenticated.Add(1)
		if server.Username != "user@example.com" || password != "sensitive-password" {
			t.Error("authentication did not receive the resolved independent credentials")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("unbounded authentication")
		}
		return loginTestMonitor(t, ctx)
	}
	handler.validateCapabilities = func(*imapclient.Client) error { return nil }
	handler.listInventory = func(ctx context.Context, client *imapclient.Client) ([]*wireimap.ListData, error) {
		monitor, ok := supervisor.monitors.Snapshot("user@example.com")
		if !ok || monitor.Client == client || monitor.Unavailable() {
			t.Error("inventory not read on the independent connection with operational monitoring")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Error("unbounded inventory query")
		}
		return []*wireimap.ListData{{Mailbox:"Sent", Attrs:[]wireimap.MailboxAttr{"\\Sent"}}}, nil
	}
	return handler, &authenticated, &opened, func() {
		cancel()
		supervisor.workers.Wait()
	}
}

func httpsLoginRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "https://mail.example.test:8443/login", strings.NewReader(body))
	req.RemoteAddr = "198.51.100.10:12345"
	req.Header.Set("Content-Type", "application/json")
	return req
}

func assertHTTPSLoginFailure(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status || rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected HTTP rejection: status=%d headers=%v", rec.Code, rec.Header())
	}
	var failure protocol.HTTPError
	if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil || failure.Error.Code != code {
		t.Fatalf("unexpected structured error: %v, %q", err, rec.Body.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil || len(fields) != 1 || fields["error"] == nil {
		t.Fatal("invalid HTTP error envelope")
	}
}

func TestHTTPSLoginHandlerSuccessfulTransports(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	for _, transport := range []session.Transport{session.TransportCookie, session.TransportBearer} {
		body := fmt.Sprintf(`{"email":"user","password":"sensitive-password","protocol_version":1,"session_transport":%q,"client_id":"Web"}`, transport)
		req := httpsLoginRequest(body)
		if transport == session.TransportCookie {
			req.Header.Set("Origin", "https://mail.example.test:8443")
		}
		rec := httptest.NewRecorder()
		result, err := h.serveLogin(rec, req)
		if err != nil || rec.Code != http.StatusOK || result.Session.AccountID <= 0 || result.Token != "" {
			t.Fatalf("login did not complete: %v", err)
		}
		var response protocol.LoginResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if response.Email != "user@example.com" || string(response.UserPreferences["special_folders"]) != `{"archive":null,"drafts":null,"junk":null,"sent":"Sent","trash":null}` ||
			response.ClientPreferences == nil || len(response.ClientPreferences) != 0 {
			t.Fatal("unexpected preference snapshot")
		}
		token := response.Token
		cookies := rec.Result().Cookies()
		if transport == session.TransportCookie {
			if token != "" || len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].Name != sessionCookieName {
				t.Fatal("incorrect cookie delivery")
			}
			token = cookies[0].Value
		} else if len(cookies) != 0 || token == "" {
			t.Fatal("incorrect bearer delivery")
		}
		if got, err := h.supervisor.registry.Lookup(token, transport, protocol.Version); err != nil || got != result.Session {
			t.Fatal("delivered credential does not identify the admitted session")
		}
	}
	if authenticated.Load() != 2 || opened.Load() != 1 {
		t.Fatal("independent authentication or shared monitoring not preserved")
	}
	rec := httptest.NewRecorder()
	if got, err := h.serveLogin(rec, httpsLoginRequest(validLoginJSON)); err != nil || got.Session != (session.Session{}) {
		t.Fatalf("session limit rejection failed: %v", err)
	}
	assertHTTPSLoginFailure(t, rec, http.StatusConflict, "account-session-limit-reached")
	assertLoginRows(t, h.db, 1, "SELECT COUNT(*) FROM accounts")
	assertLoginRows(t, h.db, 0, "SELECT COUNT(*) FROM client_preferences")
}

func TestHTTPSLoginHandlerCapabilityObservations(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	h.validateCapabilities = mailimap.ValidateRequiredCapabilities
	h.supervisor.open = func(ctx context.Context, _, _ string) (*imapclient.Client, error) {
		opened.Add(1)
		return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "MOVE")
	}
	h.authenticate = func(ctx context.Context, _ config.ResolvedMailServer, _ string, _ *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		switch authenticated.Add(1) {
		case 1:
			return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT")
		case 2:
			return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "UIDPLUS")
		case 3:
			return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "UIDPLUS")
		default:
			return nil, mailimap.ErrInvalidCredentials
		}
	}
	check := func(want map[string]bool) {
		t.Helper()
		got, ok := h.supervisor.monitors.Capabilities("user@example.com")
		if !ok || !maps.Equal(got, want) {
			t.Fatalf("account capabilities = %v, present=%v; want %v", got, ok, want)
		}
	}
	for i, want := range []map[string]bool{
		{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "ENABLE": true, "MOVE": true},
		{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "ENABLE": true, "UIDPLUS": true},
	} {
		rec := httptest.NewRecorder()
		if result, err := h.serveLogin(rec, httpsLoginRequest(validLoginJSON)); err != nil || result.Session.AccountID <= 0 || rec.Code != http.StatusOK {
			t.Fatalf("login %d failed: %v", i, err)
		}
		check(want)
	}
	// The third connection authenticated successfully, but failed a required
	// capability check. Its advertisement still describes the same account.
	rec := httptest.NewRecorder()
	if result, err := h.serveLogin(rec, httpsLoginRequest(validLoginJSON)); err != nil || result.Session != (session.Session{}) {
		t.Fatalf("missing capability rejection: %v", err)
	}
	assertHTTPSLoginFailure(t, rec, http.StatusServiceUnavailable, "imap-unsupported-capabilities")
	want := map[string]bool{"IMAP4REV1": true, "NOTIFY": true, "CONDSTORE": true, "UIDPLUS": true}
	check(want)
	rec = httptest.NewRecorder()
	if _, err := h.serveLogin(rec, httpsLoginRequest(validLoginJSON)); err != nil {
		t.Fatal(err)
	}
	assertHTTPSLoginFailure(t, rec, http.StatusForbidden, "invalid-credentials")
	check(want)
	if opened.Load() != 1 {
		t.Fatal("independent observations reopened the shared monitor")
	}
}

func TestHTTPSLoginHandlerGuardsAndAbuse(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	for _, tc := range []struct {
		change func(*http.Request)
		status int
		code string
	}{
		{func(r *http.Request){r.Method = http.MethodGet}, http.StatusMethodNotAllowed, "method-not-allowed"},
		{func(r *http.Request){r.TLS = nil; r.Header.Set("X-Forwarded-Proto", "https")}, http.StatusForbidden, "https-required"},
		{func(r *http.Request){r.TLS = nil; r.RemoteAddr = "127.0.0.1:8080"; r.Header.Set("X-Forwarded-Proto", "http")}, http.StatusForbidden, "https-required"},
		{func(r *http.Request){r.TLS = nil; r.RemoteAddr = "127.0.0.1:8080"}, http.StatusForbidden, "https-required"},
		{func(r *http.Request){r.Header.Set("Origin", "https://untrusted.example.test:8443")}, http.StatusForbidden, "origin-not-allowed"},
	} {
		req := httpsLoginRequest(validLoginJSON)
		tc.change(req)
		req.Body = forbiddenLoginBody{t:t}
		rec := httptest.NewRecorder()
		if result, err := h.serveLogin(rec, req); err != nil || result.Session != (session.Session{}) || result.Token != "" {
			t.Fatalf("transport rejection: %v", err)
		}
		assertHTTPSLoginFailure(t, rec, tc.status, tc.code)
		if tc.status == http.StatusMethodNotAllowed && rec.Header().Get("Allow") != http.MethodPost {
			t.Fatal("method rejection omitted Allow: POST")
		}
	}
	for _, tc := range []struct{ body, code string; status int }{
		{`{"email":"user@example.com","password":"sensitive-password","protocol_version":2}`, "incompatible-protocol", 409},
		{`{"email":"user@other.example","password":"sensitive-password","protocol_version":1}`, "invalid-credentials", 403},
		{`{"email":"user@@example.com","password":"sensitive-password","protocol_version":1}`, "invalid-login-request", 400},
	} {
		rec := httptest.NewRecorder()
		if _, err := h.serveLogin(rec, httpsLoginRequest(tc.body)); err != nil {
			t.Fatal(err)
		}
		assertHTTPSLoginFailure(t, rec, tc.status, tc.code)
	}
	if authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("rejected input contacted IMAP")
	}
	ip := netip.MustParseAddr("198.51.100.10")
	if until, err := h.protection.limiter.BlockedUntil(ip); err != nil || !until.IsZero() {
		t.Fatal("input failures counted as rejected credentials")
	}
	h.authenticate = func(context.Context, config.ResolvedMailServer, string, *imapclient.UnilateralDataHandler) (*imapclient.Client,error) {
		authenticated.Add(1)
		return nil, mailimap.ErrInvalidCredentials
	}
	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		if _, err := h.serveLogin(rec, httpsLoginRequest(validLoginJSON)); err != nil {t.Fatal(err)}
		assertHTTPSLoginFailure(t, rec, 403, "invalid-credentials")
	}
	req := httpsLoginRequest(validLoginJSON)
	req.Body = forbiddenLoginBody{t:t}
	rec := httptest.NewRecorder()
	if _, err := h.serveLogin(rec, req); err != nil {t.Fatal(err)}
	assertHTTPSLoginFailure(t, rec, 429, "authentication-blocked")
	if authenticated.Load() != 3 || opened.Load() != 0 || rec.Header().Get("Retry-After") == "" {
		t.Fatal("login protection not integrated")
	}
}

func TestHTTPSLoginHandlerTrustedProxyTLS(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	req := httpsLoginRequest(validLoginJSON)
	req.TLS = nil
	req.RemoteAddr = "127.0.0.1:8080"
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "198.51.100.10")
	req.Header.Set("Origin", "https://mail.example.test:8443")
	rec := httptest.NewRecorder()
	result, err := h.serveLogin(rec, req)
	if err != nil || rec.Code != http.StatusOK || result.Session.AccountID <= 0 ||
		authenticated.Load() != 1 || opened.Load() != 1 {
		t.Fatalf("trusted proxy HTTPS login failed: %v", err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatal("trusted proxy login did not deliver a secure session cookie")
	}
}

func TestHTTPSLoginHandlerPrerequisiteFailures(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		status int
		alter func(*testing.T, *loginHandler)
	}{
		{"connection","imap-connection-failed",503,func(t *testing.T,h *loginHandler){
			h.authenticate = func(context.Context, config.ResolvedMailServer,string,*imapclient.UnilateralDataHandler)(*imapclient.Client,error){
				return nil, mailimap.ErrConnectionFailed
			}
		}},
		{"capabilities","imap-unsupported-capabilities",503,func(t *testing.T,h *loginHandler){
			h.validateCapabilities = func(*imapclient.Client)error{return mailimap.ErrUnsupportedCapabilities}
		}},
		{"monitor","imap-monitoring-failed",503,func(t *testing.T,h *loginHandler){
			h.supervisor.open = func(context.Context,string,string)(*imapclient.Client,error){return nil,mailimap.ErrMonitoringFailed}
		}},
		{"inventory","folder-tree-retrieval-failed",503,func(t *testing.T,h *loginHandler){
			h.listInventory = func(context.Context,*imapclient.Client)([]*wireimap.ListData,error){return nil,mailimap.ErrConnectionFailed}
		}},
		{"preferences","preferences-read-failed",500,func(t *testing.T,h *loginHandler){
			if _,err:=h.db.Exec("DROP TABLE user_preferences");err!=nil{t.Fatal(err)}
		}},
		{"persistence","login-persistence-failed",500,func(t *testing.T,h *loginHandler){
			if _,err:=h.db.Exec("CREATE TRIGGER reject_identity BEFORE INSERT ON sender_identities BEGIN SELECT RAISE(ABORT, 'test failure'); END");err!=nil{t.Fatal(err)}
		}},
	} {
		t.Run(tc.name,func(t *testing.T){
			h, _, _, stop := testHTTPSLoginHandler(t)
			defer stop()
			tc.alter(t,h)
			for i:=0;i<3;i++ {
				rec:=httptest.NewRecorder()
				got,err:=h.serveLogin(rec,httpsLoginRequest(validLoginJSON))
				if err!=nil||got.Session!=(session.Session{})||got.Token!=""{t.Fatalf("failure admitted a session: %v",err)}
				assertHTTPSLoginFailure(t,rec,tc.status,tc.code)
			}
			assertLoginRows(t,h.db,0,"SELECT COUNT(*) FROM accounts")
			if _,ok:=h.supervisor.monitors.Snapshot("user@example.com");ok{t.Fatal("failed admission leaked monitoring")}
			ip:=netip.MustParseAddr("198.51.100.10")
			if until,err:=h.protection.limiter.BlockedUntil(ip);err!=nil||!until.IsZero(){t.Fatal("noncredential rejection counted")}
		})
	}
}

type failedLoginResponseWriter struct {
	*httptest.ResponseRecorder
}
func (w failedLoginResponseWriter) Write([]byte)(int,error){return 0,io.ErrClosedPipe}

func TestHTTPSLoginHandlerRevokesFailedDelivery(t *testing.T) {
	h,_,_,stop:=testHTTPSLoginHandler(t)
	defer stop()
	rec:=httptest.NewRecorder()
	got,err:=h.serveLogin(failedLoginResponseWriter{rec},httpsLoginRequest(validLoginJSON))
	if !errors.Is(err,io.ErrClosedPipe)||got.Session!=(session.Session{}){t.Fatalf("failed delivery: %v",err)}
	cookies:=rec.Result().Cookies()
	if len(cookies)!=1{t.Fatal("test did not reach delivery")}
	if _,err:=h.supervisor.registry.Lookup(cookies[0].Value,session.TransportCookie,protocol.Version);!errors.Is(err,session.ErrInvalidSession){
		t.Fatal("failed delivery left an active token")
	}
	if _,ok:=h.supervisor.monitors.Snapshot("user@example.com");ok{t.Fatal("failed delivery leaked monitoring")}
}

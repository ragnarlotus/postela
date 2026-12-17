package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/session"
)

const testLoginCORSOrigin = "https://mail.example.test:9443"

func configureTestLoginCORS(t *testing.T, h *loginHandler) {
	t.Helper()
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", []string{testLoginCORSOrigin})
	if err != nil {
		t.Fatal(err)
	}
	h.origins = origins
}

func loginPreflight(t *testing.T) *http.Request {
	t.Helper()
	r := httpsLoginRequest("")
	r.Method = http.MethodOptions
	r.Body = forbiddenLoginBody{t:t}
	r.Header.Set("Origin", testLoginCORSOrigin)
	r.Header.Set("Access-Control-Request-Method", "POST")
	r.Header.Set("Access-Control-Request-Headers", "content-type")
	return r
}

func TestLoginCORSPreflight(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	for _, change := range []func(*http.Request){
		func(r *http.Request){},
		func(r *http.Request){ r.Header.Del("Access-Control-Request-Headers") },
		func(r *http.Request){ r.Header.Set("Access-Control-Request-Headers", "CONTENT-TYPE") },
		func(r *http.Request){
			r.TLS = nil
			r.RemoteAddr = "127.0.0.1:8080"
			r.Header.Set("X-Forwarded-Proto", "https")
		},
	} {
		r := loginPreflight(t)
		change(r)
		rec := httptest.NewRecorder()
		result, err := h.serveLoginHTTP(rec, r)
		if err != nil || rec.Code != 204 || rec.Body.Len() != 0 ||
			result.Session != (session.Session{}) || result.Token != "" {
			t.Fatalf("preflight failed: %v, status %d", err, rec.Code)
		}
		for k, want := range map[string]string{
			"Access-Control-Allow-Origin": testLoginCORSOrigin,
			"Access-Control-Allow-Credentials": "true",
			"Access-Control-Allow-Methods": "POST",
			"Access-Control-Allow-Headers": "Content-Type",
			"Cache-Control": "no-store",
		} {
			if rec.Header().Get(k) != want {
				t.Fatalf("preflight header %s = %q, want %q", k, rec.Header().Get(k), want)
			}
		}
		vary := strings.Join(rec.Header().Values("Vary"), ",")
		for _, name := range []string{"Origin", "Access-Control-Request-Method", "Access-Control-Request-Headers"} {
			if !strings.Contains(vary, name) {
				t.Fatalf("preflight does not vary by %s", name)
			}
		}
		if rec.Header().Get("Set-Cookie") != "" {
			t.Fatal("preflight issued a cookie")
		}
	}
	if authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("preflight contacted IMAP")
	}
	assertLoginRows(t, h.db, 0, "SELECT COUNT(*) FROM accounts")
}

func TestLoginCORSRejectsInvalidPreflights(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	for _, tc := range []struct {
		change func(*http.Request)
		status int
		code string
	}{
		{func(r *http.Request){r.Header.Del("Origin")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Set("Origin", "https://unknown.example.test:8443")}, 403, "origin-not-allowed"},
		{func(r *http.Request){r.Header.Set("Origin", "null")}, 403, "origin-not-allowed"},
		{func(r *http.Request){r.Header.Add("Origin", testLoginCORSOrigin)}, 403, "origin-not-allowed"},
		{func(r *http.Request){r.Header.Del("Access-Control-Request-Method")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Set("Access-Control-Request-Method", "GET")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Add("Access-Control-Request-Method", "POST")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Set("Access-Control-Request-Headers", "authorization")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Set("Access-Control-Request-Headers", "content-type, x-extra")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.Header.Add("Access-Control-Request-Headers", "*")}, 400, "invalid-login-request"},
		{func(r *http.Request){r.TLS = nil; r.Header.Set("X-Forwarded-Proto", "https")}, 403, "https-required"},
	} {
		req := loginPreflight(t)
		tc.change(req)
		rec := httptest.NewRecorder()
		if result, err := h.serveLoginHTTP(rec, req); err != nil || result.Session != (session.Session{}) || result.Token != "" {
			t.Fatalf("invalid preflight: %v", err)
		}
		assertHTTPSLoginFailure(t, rec, tc.status, tc.code)
		if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Fatal("invalid preflight received CORS permission")
		}
	}
	if authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("invalid preflight contacted IMAP")
	}
	assertLoginRows(t, h.db, 0, "SELECT COUNT(*) FROM accounts")
}

func TestLoginCORSActualRequests(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	// Authorization must precede permission headers and authentication.
	req := httpsLoginRequest(validLoginJSON)
	req.Header.Set("Origin", "https://unknown.example.test:8443")
	req.Body = forbiddenLoginBody{t:t}
	rec := httptest.NewRecorder()
	if _, err := h.serveLoginHTTP(rec, req); err != nil {
		t.Fatal(err)
	}
	assertHTTPSLoginFailure(t, rec, 403, "origin-not-allowed")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" || authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("unauthorized origin was granted access")
	}

	// Both successful and failed login responses must be readable by the
	// explicitly authorized browser origin.
	req = httpsLoginRequest(validLoginJSON)
	req.Header.Set("Origin", testLoginCORSOrigin)
	rec = httptest.NewRecorder()
	got, err := h.serveLoginHTTP(rec, req)
	if err != nil || rec.Code != 200 || got.Session.AccountID <= 0 ||
		rec.Header().Get("Access-Control-Allow-Origin") != testLoginCORSOrigin ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "true" || len(rec.Result().Cookies()) != 1 {
		t.Fatalf("authorized browser login failed: %v", err)
	}

	req = httpsLoginRequest(`{"email":"user@example.com","password":"sensitive-password","protocol_version":1,"session_transport":"bearer"}`)
	req.Header.Set("Origin", testLoginCORSOrigin)
	rec = httptest.NewRecorder()
	if _, err := h.serveLoginHTTP(rec, req); err != nil {
		t.Fatal(err)
	}
	assertHTTPSLoginFailure(t, rec, 400, "invalid-login-request")
	if rec.Header().Get("Access-Control-Allow-Origin") != testLoginCORSOrigin || authenticated.Load() != 1 {
		t.Fatal("authorized browser error not readable or bearer authenticated")
	}

	req = httpsLoginRequest(validLoginJSON)
	rec = httptest.NewRecorder()
	if _, err := h.serveLoginHTTP(rec, req); err != nil || rec.Code != 200 {
		t.Fatalf("login without Origin failed: %v", err)
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" || rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatal("native request received CORS permission")
	}
}

func TestLoginCORSRetryAfter(t *testing.T) {
	h, authenticated, _, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	h.authenticate = func(context.Context, config.ResolvedMailServer, string, *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		authenticated.Add(1)
		return nil, mailimap.ErrInvalidCredentials
	}
	for i := 0; i < 3; i++ {
		req := httpsLoginRequest(validLoginJSON)
		req.Header.Set("Origin", testLoginCORSOrigin)
		rec := httptest.NewRecorder()
		if _, err := h.serveLoginHTTP(rec, req); err != nil { t.Fatal(err) }
		assertHTTPSLoginFailure(t, rec, 403, "invalid-credentials")
	}
	for _, expose := range []bool{true, false} {
		h.protection.exposeBlockExpiration = expose
		req := httpsLoginRequest(validLoginJSON)
		req.Header.Set("Origin", testLoginCORSOrigin)
		req.Body = forbiddenLoginBody{t:t}
		rec := httptest.NewRecorder()
		if _, err := h.serveLoginHTTP(rec, req); err != nil { t.Fatal(err) }
		assertHTTPSLoginFailure(t, rec, 429, "authentication-blocked")
		if rec.Header().Get("Access-Control-Allow-Origin") != testLoginCORSOrigin ||
			(rec.Header().Get("Retry-After") != "") != expose ||
			(rec.Header().Get("Access-Control-Expose-Headers") == "Retry-After") != expose {
			t.Fatal("cross-origin block-expiration policy changed")
		}
	}
	// A preflight does not consult the login limiter, even for a blocked IP.
	rec := httptest.NewRecorder()
	if _, err := h.serveLoginHTTP(rec, loginPreflight(t)); err != nil || rec.Code != 204 || authenticated.Load() != 3 {
		t.Fatalf("preflight affected authentication protection: %v", err)
	}
}

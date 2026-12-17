package server

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestHTTPRouterHealthAndDispatch(t *testing.T) {
	var ready atomic.Bool
	var loginCalls, websocketCalls int
	login := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		loginCalls++
		w.WriteHeader(http.StatusAccepted)
	})
	websocket := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		websocketCalls++
		w.WriteHeader(http.StatusSwitchingProtocols)
	})
	router, err := newHTTPRouter(login, websocket, ready.Load)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status int
		allow string
	}{
		{http.MethodGet, "/health/live", 200, ""},
		{http.MethodGet, "/health/ready", 503, ""},
		{http.MethodPost, "/health/live", 405, "GET"},
		{http.MethodHead, "/health/ready", 405, "GET"},
		{http.MethodGet, "/ws", 101, ""},
		{http.MethodPost, "/ws", 405, "GET"},
		{http.MethodHead, "/ws", 405, "GET"},
		{http.MethodPost, "/login", 202, ""},
		{http.MethodOptions, "/login", 202, ""},
		{http.MethodGet, "/login", 202, ""},
		{http.MethodGet, "/", 404, ""},
		{http.MethodGet, "/login/extra", 404, ""},
		{http.MethodGet, "/ws/extra", 404, ""},
		{http.MethodGet, "/health", 404, ""},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.status || rec.Header().Get("Allow") != tc.allow {
			t.Fatalf("%s %s: got %d Allow %q, want %d Allow %q", tc.method, tc.path, rec.Code, rec.Header().Get("Allow"), tc.status, tc.allow)
		}
		if tc.path == "/health/live" || tc.path == "/health/ready" {
			if rec.Body.Len() != 0 || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("health response was not minimal and non-cacheable")
			}
		}
	}
	if loginCalls != 3 || websocketCalls != 1 {
		t.Fatalf("unexpected route dispatch: login=%d, websocket=%d", loginCalls, websocketCalls)
	}
	// The service can update readiness without changing liveness.
	for _, state := range []bool{true, false} {
		ready.Store(state)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
		want := http.StatusServiceUnavailable
		if state { want = http.StatusOK }
		if rec.Code != want || rec.Body.Len() != 0 {
			t.Fatalf("readiness %v: got %d, want %d", state, rec.Code, want)
		}
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health/live", nil))
		if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
			t.Fatal("liveness depends on readiness")
		}
	}
}

func TestHTTPRouterRequiresDependencies(t *testing.T) {
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	ready := func() bool { return true }
	for _, tc := range []struct {
		login, websocket http.Handler
		ready func() bool
	}{
		{nil, handler, ready},
		{handler, nil, ready},
		{handler, handler, nil},
	} {
		if mux, err := newHTTPRouter(tc.login, tc.websocket, tc.ready); err == nil || mux != nil {
			t.Fatal("incomplete router dependencies accepted")
		}
	}
}

func TestHTTPRouterLoginEntryPoint(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	login := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := h.serveLoginHTTP(w, r); err != nil {
			t.Errorf("login HTTP error: %v", err)
		}
	})
	router, err := newHTTPRouter(login, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("login request reached WebSocket route")
	}), func() bool { return true })
	if err != nil { t.Fatal(err) }
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, loginPreflight(t))
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != testLoginCORSOrigin ||
		authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("router bypassed CORS preflight policy")
	}
	req := httpsLoginRequest(validLoginJSON)
	req.Method = http.MethodGet
	req.Body = forbiddenLoginBody{t:t}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	assertHTTPSLoginFailure(t, rec, http.StatusMethodNotAllowed, "method-not-allowed")
	if rec.Header().Get("Allow") != http.MethodPost || authenticated.Load() != 0 {
		t.Fatal("router bypassed structured login method rejection")
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httpsLoginRequest(validLoginJSON))
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 1 ||
		authenticated.Load() != 1 || opened.Load() != 1 {
		t.Fatal("router did not deliver successful login")
	}
}

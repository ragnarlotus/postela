package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestLoginHTTPAdapterResidualFailure(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	configureTestLoginCORS(t, h)
	var logs bytes.Buffer
	h.protection.logger = slog.New(slog.NewJSONHandler(&logs, nil))
	h.authenticate = func(context.Context, config.ResolvedMailServer, string, *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		authenticated.Add(1)
		return nil, errors.New("sensitive-password internal failure")
	}
	for i := 0; i < 3; i++ {
		req := httpsLoginRequest(validLoginJSON)
		req.Header.Set("Origin", testLoginCORSOrigin)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assertHTTPSLoginFailure(t, rec, http.StatusInternalServerError, "internal-error")
		if rec.Body.String() != `{"error":{"code":"internal-error"}}` ||
			rec.Header().Get("Access-Control-Allow-Origin") != testLoginCORSOrigin {
			t.Fatal("residual failure did not preserve the approved envelope or CORS")
		}
	}
	ip := netip.MustParseAddr("198.51.100.10")
	if until, err := h.protection.limiter.BlockedUntil(ip); err != nil || !until.IsZero() {
		t.Fatal("internal failure incremented the login limiter")
	}
	if authenticated.Load() != 3 || opened.Load() != 0 ||
		strings.Contains(logs.String(), "sensitive-password") || !strings.Contains(logs.String(), "internal-error") {
		t.Fatal("internal failure triggered monitoring or unsafe logging")
	}
	assertLoginRows(t, h.db, 0, "SELECT COUNT(*) FROM accounts")

	h.authenticate = func(context.Context, config.ResolvedMailServer, string, *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		return nil, mailimap.ErrConnectionFailed
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httpsLoginRequest(validLoginJSON))
	assertHTTPSLoginFailure(t, rec, http.StatusServiceUnavailable, "imap-connection-failed")
}

type shortLoginResponseWriter struct {
	*httptest.ResponseRecorder
}
func (w shortLoginResponseWriter) Write(body []byte) (int,error) {
	return w.ResponseRecorder.Write(body[:1])
}

func assertLoginHTTPAbort(t *testing.T, run func()) {
	t.Helper()
	defer func(){
		if got := recover(); got != http.ErrAbortHandler {
			t.Errorf("expected HTTP response abort, got %v", got)
		}
	}()
	run()
}

func TestLoginHTTPAdapterAbortsFailedSuccessDelivery(t *testing.T) {
	for _, short := range []bool{false,true} {
		h, _, _, stop := testHTTPSLoginHandler(t)
		rec := httptest.NewRecorder()
		var w http.ResponseWriter = failedLoginResponseWriter{rec}
		if short { w = shortLoginResponseWriter{rec} }
		assertLoginHTTPAbort(t, func(){h.ServeHTTP(w, httpsLoginRequest(validLoginJSON))})
		cookies := rec.Result().Cookies()
		if rec.Code != http.StatusOK || len(cookies) != 1 || strings.Contains(rec.Body.String(),"internal-error") {
			t.Fatal("failed success response was replaced")
		}
		if _, err := h.supervisor.registry.Lookup(cookies[0].Value,session.TransportCookie,protocol.Version); !errors.Is(err,session.ErrInvalidSession){
			t.Fatal("failed success delivery left an active token")
		}
		if _,ok := h.supervisor.monitors.Snapshot("user@example.com");ok{
			t.Fatal("failed success delivery leaked monitoring")
		}
		stop()
	}
}

func TestLoginHTTPAdapterAbortsFailedErrorDelivery(t *testing.T) {
	h, authenticated, opened, stop := testHTTPSLoginHandler(t)
	defer stop()
	req := httpsLoginRequest(validLoginJSON)
	req.Method = http.MethodGet
	rec := httptest.NewRecorder()
	assertLoginHTTPAbort(t,func(){h.ServeHTTP(failedLoginResponseWriter{rec},req)})
	if rec.Code != http.StatusMethodNotAllowed || rec.Body.Len() != 0 ||
		authenticated.Load() != 0 || opened.Load() != 0 {
		t.Fatal("failed specific error response was replaced")
	}
}

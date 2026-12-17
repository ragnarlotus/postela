package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

// ServeHTTP adapts the login entry point to net/http. Specific protocol
// errors have already been written by the underlying handler. The future
// WebSocket integration still needs to retain initial preference diagnostics
// at session admission, before the successful login response is delivered.
func (h *loginHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, err := h.serveLoginHTTP(w, r)
	if err == nil {
		return
	}
	if errors.Is(err, errLoginResponseStarted) {
		h.protection.logger.Error("login HTTP delivery failed", "subsystem", "authentication", "operation", "login",
			"error_type", fmt.Sprintf("%T", err))
		panic(http.ErrAbortHandler)
	}
	h.protection.logger.Error("unexpected login failure", "subsystem", "authentication", "operation", "login",
		"code", "internal-error", "error_type", fmt.Sprintf("%T", err))
	// No final response has started. Never carry a session credential into
	// the fallback response. Existing authorized CORS headers remain intact.
	w.Header().Del("Set-Cookie")
	if err := writeLoginFailure(w, loginHTTPError(http.StatusInternalServerError, "internal-error")); err != nil {
		h.protection.logger.Error("login fallback delivery failed", "subsystem", "authentication", "operation", "login")
		panic(http.ErrAbortHandler)
	}
}

// serveLoginHTTP is the HTTP routing entry point for login. CORS preflights
// are resolved here and never enter authentication or session admission.
// Keep the application handler's independent transport and Origin checks.
func (h *loginHandler) serveLoginHTTP(w http.ResponseWriter, r *http.Request) (loginAdmission, error) {
	header := w.Header()
	header.Add("Vary", "Origin")
	origins := r.Header.Values("Origin")

	if r.Method == http.MethodOptions {
		header.Add("Vary", "Access-Control-Request-Method")
		header.Add("Vary", "Access-Control-Request-Headers")
		if !h.protection.proxies.IsHTTPS(r) {
			return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusForbidden, "https-required"))
		}
		if len(origins) == 0 {
			return loginAdmission{}, writeLoginFailure(w, invalidLoginRequest())
		}
		if !h.origins.AllowsRequest(r) {
			return loginAdmission{}, writeLoginFailure(w, loginHTTPError(http.StatusForbidden, "origin-not-allowed"))
		}
		methods := r.Header.Values("Access-Control-Request-Method")
		if len(methods) != 1 || methods[0] != http.MethodPost ||
			!allowsLoginPreflightHeaders(r.Header.Values("Access-Control-Request-Headers")) {
			return loginAdmission{}, writeLoginFailure(w, invalidLoginRequest())
		}
		header.Set("Access-Control-Allow-Origin", origins[0])
		header.Set("Access-Control-Allow-Credentials", "true")
		header.Set("Access-Control-Allow-Methods", http.MethodPost)
		header.Set("Access-Control-Allow-Headers", "Content-Type")
		header.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
		return loginAdmission{}, nil
	}

	// Only authorized public HTTPS requests receive CORS permission. Set it
	// before invoking login so permitted browsers can read failures as well
	// as success. Native requests without Origin receive no CORS headers.
	if len(origins) == 1 && h.protection.proxies.IsHTTPS(r) && h.origins.AllowsRequest(r) {
		header.Set("Access-Control-Allow-Origin", origins[0])
		header.Set("Access-Control-Allow-Credentials", "true")
		if h.protection.exposeBlockExpiration {
			header.Set("Access-Control-Expose-Headers", "Retry-After")
		}
	}
	return h.serveLogin(w, r)
}

// Header names are case-insensitive. An omitted requested-header list is
// valid; every explicitly requested header must be Content-Type.
func allowsLoginPreflightHeaders(values []string) bool {
	for _, value := range values {
		for _, name := range strings.Split(value, ",") {
			if !strings.EqualFold(strings.TrimSpace(name), "Content-Type") {
				return false
			}
		}
	}
	return true
}

package server

import (
	"fmt"
	"net/http"
)

// newHTTPRouter assembles the fixed initial HTTP routes. The service must
// supply the completed login and WebSocket HTTP handlers and a readiness
// predicate backed by its own lifecycle, not by external mail servers.
// This function does not open a listener or install placeholder handlers.
func newHTTPRouter(login, websocket http.Handler, ready func() bool) (*http.ServeMux, error) {
	if login == nil || websocket == nil || ready == nil {
		return nil, fmt.Errorf("HTTP router requires login, WebSocket and readiness dependencies")
	}
	mux := http.NewServeMux()
	// Delegate all methods to the login HTTP entry point, including OPTIONS
	// preflight and its structured method-not-allowed response.
	mux.Handle("/login", login)
	mux.Handle("/ws", getOnly(websocket))
	mux.Handle("/health/live", getOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
	})))
	mux.Handle("/health/ready", getOnly(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})))
	return mux, nil
}

// The approved health and WebSocket routes accept GET only. Login has its
// own method and CORS policy. Do not silently treat HEAD as a WebSocket GET.
func getOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

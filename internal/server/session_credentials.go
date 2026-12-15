package server

import (
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/ragnarlotus/postela/internal/session"
)

const sessionCookieName = "__Host-postela_session"

// validSessionToken accepts the canonical opaque token format emitted by
// the session registry: 32 random bytes, unpadded URL-safe base64.
// Format validation alone never authenticates a session.
func validSessionToken(token string) bool {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(raw) == 32 && base64.RawURLEncoding.EncodeToString(raw) == token
}

func sessionCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name: sessionCookieName,
		Value: token,
		Path: "/",
		HttpOnly: true,
		Secure: true,
		SameSite: http.SameSiteStrictMode,
	}
}

// requestSessionCredentials accepts only the approved credential sources,
// after verifying the public HTTPS scheme and allowed Origin. Reject any
// ambiguous presentation, even when both supplied tokens are identical.
// It deliberately does not read URLs, subprotocols or request bodies.
// The caller must pass the returned token and transport to the session
// registry with the current protocol revision before authorizing a request.
func requestSessionCredentials(r *http.Request, proxies TrustedProxies, origins AllowedOrigins) (string, session.Transport, error) {
	if !proxies.IsHTTPS(r) || !origins.AllowsRequest(r) {
		return "", "", session.ErrInvalidSession
	}
	var cookieToken string
	var cookiePresent bool
	// Inspect named cookie pairs directly: net/http may discard malformed
	// pairs, which must not conceal a conflicting session credential.
	for _, header := range r.Header.Values("Cookie") {
		for _, part := range strings.Split(header, ";") {
			name, value, assigned := strings.Cut(strings.TrimSpace(part), "=")
			if strings.TrimSpace(name) != sessionCookieName {
				continue
			}
			if cookiePresent || !assigned || !validSessionToken(value) {
				return "", "", session.ErrInvalidSession
			}
			cookiePresent = true
			cookieToken = value
		}
	}
	authorization := r.Header.Values("Authorization")
	if len(authorization) != 0 {
		if cookiePresent || len(authorization) != 1 {
			return "", "", session.ErrInvalidSession
		}
		scheme, token, ok := strings.Cut(authorization[0], " ")
		token = strings.TrimLeft(token, " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || !validSessionToken(token) {
			return "", "", session.ErrInvalidSession
		}
		return token, session.TransportBearer, nil
	}
	if cookiePresent {
		return cookieToken, session.TransportCookie, nil
	}
	return "", "", session.ErrInvalidSession
}

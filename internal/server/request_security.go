package server

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// IsHTTPS recognizes direct TLS or a secure public request reported by the
// trusted immediate reverse proxy. The proxy must overwrite the protocol
// header with its verified public request scheme. Ambiguous values fail closed.
func (p TrustedProxies) IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !p.contains(peer.Addr().WithZone("").Unmap()) {
		return false
	}
	values := r.Header.Values("X-Forwarded-Proto")
	return len(values) == 1 && strings.EqualFold(strings.TrimSpace(values[0]), "https")
}

// AllowedOrigins contains canonical HTTP origins configured by the
// administrator, including the origin of the public URL.
type AllowedOrigins struct {
	origins map[string]struct{}
}

func NewAllowedOrigins(publicURL string, additional []string) (AllowedOrigins, error) {
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" ||
		u.ForceQuery || strings.Contains(publicURL, "#") {
		return AllowedOrigins{}, fmt.Errorf("invalid public HTTPS URL")
	}
	publicOrigin, err := canonicalOrigin(u.Scheme + "://" + u.Host)
	if err != nil {
		return AllowedOrigins{}, fmt.Errorf("invalid public HTTPS origin")
	}
	result := AllowedOrigins{origins: map[string]struct{}{publicOrigin: {}}}
	for i, value := range additional {
		origin, err := canonicalOrigin(value)
		if err != nil {
			return AllowedOrigins{}, fmt.Errorf("server.allowed_origins[%d]: invalid origin", i)
		}
		result.origins[origin] = struct{}{}
	}
	return result, nil
}

// AllowsRequest rejects invalid, opaque, multiple and unauthorized origins.
// Requests without Origin are allowed here for non-browser clients; the
// endpoint must separately enforce the session's credential transport.
// In particular, bearer-mode login must reject any supplied Origin header.
func (a AllowedOrigins) AllowsRequest(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	origin, err := canonicalOrigin(values[0])
	if err != nil {
		return false
	}
	_, ok := a.origins[origin]
	return ok
}

func canonicalOrigin(value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Hostname() == "" || u.Path != "" || u.RawPath != "" ||
		strings.ContainsAny(value, "?#") || strings.HasSuffix(u.Host, ":") {
		return "", fmt.Errorf("invalid HTTP origin")
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, "%") {
		return "", fmt.Errorf("scoped origin address")
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	} else if strings.ContainsAny(host, "[]:") {
		return "", fmt.Errorf("invalid origin host")
	}

	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid origin port")
	}
	return u.Scheme + "://" + net.JoinHostPort(host, strconv.Itoa(n)), nil
}

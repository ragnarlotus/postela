package server

import (
	"crypto/tls"
	"net/http/httptest"
	"testing"
)

func TestTrustedHTTPS(t *testing.T) {
	proxies, err := NewTrustedProxies([]string{"127.0.0.1", "2001:db8:1::/64"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote string
		directTLS bool
		forwarded []string
		want bool
	}{
		{"direct TLS", "198.51.100.10:12345", true, nil, true},
		{"direct plaintext", "198.51.100.10:12345", false, nil, false},
		{"untrusted spoofing", "198.51.100.10:12345", false, []string{"https"}, false},
		{"trusted TLS termination", "127.0.0.1:8080", false, []string{"https"}, true},
		{"trusted IPv6", "[2001:db8:1::1]:8080", false, []string{"HTTPS"}, true},
		{"trusted plaintext", "127.0.0.1:8080", false, []string{"http"}, false},
		{"missing protocol", "127.0.0.1:8080", false, nil, false},
		{"ambiguous protocol", "127.0.0.1:8080", false, []string{"https, http"}, false},
		{"multiple headers", "127.0.0.1:8080", false, []string{"https", "http"}, false},
		{"invalid peer", "invalid", false, []string{"https"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "http://example.test/", nil)
			req.RemoteAddr = tc.remote
			if tc.directTLS {
				req.TLS = &tls.ConnectionState{}
			}
			for _, value := range tc.forwarded {
				req.Header.Add("X-Forwarded-Proto", value)
			}
			req.Header.Set("Forwarded", "proto=https")
			if got := proxies.IsHTTPS(req); got != tc.want {
				t.Fatalf("IsHTTPS = %v; want %v", got, tc.want)
			}
		})
	}
}

func TestAllowedOrigins(t *testing.T) {
	origins, err := NewAllowedOrigins("https://mail.example.test:8443/postela", []string{
		"https://client.example.test:443",
		"http://localhost:5173",
		"https://[2001:db8::1]:9443",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		values []string
		want bool
	}{
		{"no origin", nil, true},
		{"public origin", []string{"https://mail.example.test:8443"}, true},
		{"host case", []string{"https://MAIL.EXAMPLE.TEST:8443"}, true},
		{"wrong public port", []string{"https://mail.example.test"}, false},
		{"wrong scheme", []string{"http://mail.example.test:8443"}, false},
		{"additional origin", []string{"https://client.example.test"}, true},
		{"explicit default port", []string{"https://client.example.test:443"}, true},
		{"development origin", []string{"http://localhost:5173"}, true},
		{"IPv6 origin", []string{"https://[2001:0db8::1]:9443"}, true},
		{"unlisted origin", []string{"https://attacker.example.test:8443"}, false},
		{"lookalike domain", []string{"https://mail.example.test.attacker.test:8443"}, false},
		{"opaque origin", []string{"null"}, false},
		{"empty origin", []string{""}, false},
		{"multiple origins", []string{"https://mail.example.test:8443", "https://attacker.example.test:8443"}, false},
		{"space separated origins", []string{"https://mail.example.test:8443 https://attacker.example.test:8443"}, false},
		{"userinfo", []string{"https://user@mail.example.test:8443"}, false},
		{"path", []string{"https://mail.example.test:8443/"}, false},
		{"query", []string{"https://mail.example.test:8443?"}, false},
		{"fragment", []string{"https://mail.example.test:8443#"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "http://example.test/login", nil)
			for _, value := range tc.values {
				req.Header.Add("Origin", value)
			}
			if got := origins.AllowsRequest(req); got != tc.want {
				t.Fatalf("AllowsRequest = %v; want %v", got, tc.want)
			}
		})
	}
}

func TestAllowedOriginsConfiguration(t *testing.T) {
	for _, value := range []string{"", "null", "*", "https://example.test:0", "https://example.test:65536", "https://example.test:", "https://example.test/path", "https://example.test#"} {
		if _, err := NewAllowedOrigins("https://mail.example.test:8443", []string{value}); err == nil {
			t.Fatalf("invalid origin accepted: %q", value)
		}
	}
	if _, err := NewAllowedOrigins("http://mail.example.test:8080", nil); err == nil {
		t.Fatal("plaintext public URL accepted")
	}
}

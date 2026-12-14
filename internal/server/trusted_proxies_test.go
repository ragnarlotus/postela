package server

import (
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestTrustedProxyClientIP(t *testing.T) {
	proxies, err := NewTrustedProxies([]string{"127.0.0.1", "10.0.0.0/24", "2001:db8:1::/64", "::ffff:192.0.2.0/120"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, remote string
		forwarded []string
		want string
	}{
		{"direct client ignores spoofing", "198.51.100.10:54321", []string{"203.0.113.1"}, "198.51.100.10"},
		{"direct client ignores malformed header", "198.51.100.10:54321", []string{"garbage"}, "198.51.100.10"},
		{"trusted proxy", "127.0.0.1:8080", []string{"198.51.100.10"}, "198.51.100.10"},
		{"untrusted prefix ignored", "10.0.0.2:8080", []string{"203.0.113.1, 198.51.100.10"}, "198.51.100.10"},
		{"multiple trusted proxies", "10.0.0.2:8080", []string{"203.0.113.1, 198.51.100.10, 10.0.0.3"}, "198.51.100.10"},
		{"multiple header lines", "10.0.0.2:8080", []string{"203.0.113.1, 198.51.100.10", "10.0.0.3"}, "198.51.100.10"},
		{"ignore malformed untrusted prefix", "127.0.0.1:8080", []string{"garbage, 198.51.100.10"}, "198.51.100.10"},
		{"all hops trusted", "10.0.0.2:8080", []string{"10.0.0.4, 10.0.0.3"}, "10.0.0.4"},
		{"no forwarded address", "127.0.0.1:8080", nil, "127.0.0.1"},
		{"IPv6 proxy", "[2001:db8:1::1]:8080", []string{"2001:db8:2::1"}, "2001:db8:2::1"},
		{"mapped proxy and mapped client", "[::ffff:192.0.2.1]:8080", []string{"::ffff:198.51.100.10"}, "198.51.100.10"},
		{"mapped prefix matches IPv4 peer", "192.0.2.1:8080", []string{"198.51.100.10"}, "198.51.100.10"},
		{"similar but untrusted subnet", "10.0.1.1:8080", []string{"203.0.113.1"}, "10.0.1.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.remote
			for _, value := range tc.forwarded {
				req.Header.Add("X-Forwarded-For", value)
			}
			req.Header.Set("X-Real-IP", "203.0.113.250")
			req.Header.Set("Forwarded", "for=203.0.113.251")
			got, err := proxies.ClientIP(req)
			if err != nil || got != netip.MustParseAddr(tc.want) {
				t.Fatalf("client IP = %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestTrustedProxyRejectsMalformedChain(t *testing.T) {
	proxies, err := NewTrustedProxies([]string{"127.0.0.1", "10.0.0.0/24"})
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "unknown", "198.51.100.10,", "198.51.100.10:1234", "fe80::1%eth0", "198.51.100.10, garbage, 10.0.0.2"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.RemoteAddr = "127.0.0.1:8080"
		req.Header.Set("X-Forwarded-For", value)
		if ip, err := proxies.ClientIP(req); err == nil || ip.IsValid() {
			t.Fatalf("accepted malformed chain %q: %v, %v", value, ip, err)
		}
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "invalid"
	if ip, err := proxies.ClientIP(req); err == nil || ip.IsValid() {
		t.Fatalf("accepted malformed peer: %v, %v", ip, err)
	}
}

func TestTrustedProxyConfiguration(t *testing.T) {
	for _, entries := range [][]string{{"garbage"}, {"10.0.0.0/33"}, {"fe80::1%eth0"}} {
		if _, err := NewTrustedProxies(entries); err == nil {
			t.Fatalf("invalid trusted proxy configuration accepted: %v", entries)
		}
	}
	proxies, err := NewTrustedProxies(nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "127.0.0.1:8080"
	req.Header.Set("X-Forwarded-For", "203.0.113.1")
	ip, err := proxies.ClientIP(req)
	if err != nil || ip != netip.MustParseAddr("127.0.0.1") {
		t.Fatalf("empty trust list did not ignore forwarding header: %v, %v", ip, err)
	}
}

package server

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
)

// newHTTPServer prepares the transport after configuration validation.
// It loads direct TLS credentials before opening any socket and enforces
// the network access policy before routing. The caller must complete
// service initialization before serving requests and own coordinated shutdown.
func newHTTPServer(cfg config.Config, handler http.Handler) (*http.Server, error) {
	if handler == nil {
		return nil, fmt.Errorf("HTTP transport requires a handler")
	}
	proxies, err := NewTrustedProxies(cfg.Server.TrustedProxies)
	if err != nil {
		return nil, err
	}
	server := &http.Server{
		Addr: cfg.Server.ListenAddress,
		Handler: restrictPlaintextPeers(proxies, handler),
		ReadHeaderTimeout: time.Duration(cfg.Server.ReadHeaderTimeoutSeconds) * time.Second,
		ReadTimeout: time.Duration(cfg.Server.ReadTimeoutSeconds) * time.Second,
		IdleTimeout: time.Duration(cfg.Server.IdleTimeoutSeconds) * time.Second,
	}
	if cfg.Server.TLS.Enabled {
		certificate, err := tls.LoadX509KeyPair(cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("server.tls: load certificate and private key: %w", err)
		}
		server.TLSConfig = &tls.Config{
			Certificates: []tls.Certificate{certificate},
		}
	}
	return server, nil
}

// restrictPlaintextPeers enforces RTCA042 independently of public HTTPS
// validation. Only actual TLS bypasses the plaintext peer allowlist;
// forwarding headers cannot grant transport access.
func restrictPlaintextPeers(proxies TrustedProxies, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			peer, err := netip.ParseAddrPort(r.RemoteAddr)
			if err != nil {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			ip := peer.Addr().WithZone("").Unmap()
			if !ip.IsLoopback() && !proxies.contains(ip) {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

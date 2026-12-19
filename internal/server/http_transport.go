package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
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

// bindHTTPTransport prepares the real service router and opens the configured
// TCP listener. No requests are dispatched here. The runtime owner starts
// maintenance and serving, and closes the listener if startup cannot finish.
func (s *httpService) bindHTTPTransport() (*http.Server, net.Listener, error) {
	server, err := newHTTPServer(s.login.cfg, s.router)
	if err != nil {
		return nil, nil, err
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return nil, nil, fmt.Errorf("server.listen_address: %w", err)
	}
	return server, listener, nil
}

// runHTTPTransport owns a previously bound listener for one service lifetime.
// The stop context signals intentional shutdown; it must be separate from
// the worker lifetime so that admitted operations and recovery can finish
// under the existing coordinated shutdown deadline. Pass the same backup
// manager initialized for the database and completed startup migrations.
func (s *httpService) runHTTPTransport(stop context.Context, server *http.Server, listener net.Listener,
	backups *storage.Backups, onExpired func([]session.Session), stopOperations func(), drainOperations func(context.Context) error) error {
	if listener == nil {
		return fmt.Errorf("HTTP transport requires a listener")
	}
	defer listener.Close()
	if stop == nil || server == nil || stopOperations == nil || drainOperations == nil {
		return fmt.Errorf("invalid HTTP runtime dependencies")
	}
	if err := stop.Err(); err != nil {
		return err
	}
	hours := s.login.cfg.Database.Backup.IntervalHours
	if hours <= 0 || hours > math.MaxInt64/int64(time.Hour) {
		return fmt.Errorf("invalid database.backup.interval_hours")
	}
	if err := s.startRuntimeMaintenance(backups, time.Duration(hours)*time.Hour, onExpired); err != nil {
		return err
	}

	served := make(chan error, 1)
	go func() {
		if s.login.cfg.Server.TLS.Enabled {
			served <- server.ServeTLS(listener, "", "")
		} else {
			served <- server.Serve(listener)
		}
	}()

	select {
	case err := <-served:
		// An unsolicited listener failure is not an intentional shutdown.
		// Still drain the already accepted work and finalize owned resources.
		return errors.Join(fmt.Errorf("HTTP transport stopped unexpectedly: %w", err),
			s.shutdown(server, stopOperations, drainOperations))
	case <-stop.Done():
		if err := s.shutdown(server, stopOperations, drainOperations); err != nil {
			return err
		}
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("HTTP transport stopped unexpectedly: %w", err)
		}
		return nil
	}
}

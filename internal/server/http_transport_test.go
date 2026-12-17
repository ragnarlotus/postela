package server

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
)

func testTransportCertificate(t *testing.T) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil { t.Fatal(err) }
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil { t.Fatal(err) }
	privateDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil { t.Fatal(err) }
	certificate := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	privateKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER})
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, certificate, 0600); err != nil { t.Fatal(err) }
	if err := os.WriteFile(keyPath, privateKey, 0600); err != nil { t.Fatal(err) }
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certificate) { t.Fatal("failed to trust test certificate") }
	return certPath, keyPath, roots
}

func TestPreparedHTTPTransport(t *testing.T) {
	for _, directTLS := range []bool{false, true} {
		name := "proxy"
		if directTLS { name = "direct TLS" }
		t.Run(name, func(t *testing.T) {
			var cfg config.Config
			cfg.Server.ListenAddress = "127.0.0.1:8080"
			cfg.Server.ReadHeaderTimeoutSeconds = 5
			cfg.Server.ReadTimeoutSeconds = 10
			cfg.Server.IdleTimeoutSeconds = 60
			cfg.Server.TLS.Enabled = directTLS
			cfg.Server.TLS.CertFile = filepath.Join(t.TempDir(), "missing.pem")
			cfg.Server.TLS.KeyFile = cfg.Server.TLS.CertFile
			var roots *x509.CertPool
			if directTLS {
				cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile, roots = testTransportCertificate(t)
			}
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if (r.TLS != nil) != directTLS {
					t.Error("unexpected request transport")
				}
				w.WriteHeader(http.StatusNoContent)
			})
			server, err := newHTTPServer(cfg, handler)
			if err != nil { t.Fatal(err) }
			if server.Addr != cfg.Server.ListenAddress || (server.TLSConfig != nil) != directTLS {
				t.Fatal("incorrect transport configuration")
			}
			if server.ReadHeaderTimeout != 5*time.Second || server.ReadTimeout != 10*time.Second || server.IdleTimeout != 60*time.Second || server.WriteTimeout != 0 {
				t.Fatal("incorrect HTTP timeouts")
			}
			// Remove the source files to prove that TLS serving uses the
			// preloaded key pair, rather than loading it after binding.
			if directTLS {
				if err := os.Remove(cfg.Server.TLS.CertFile); err != nil { t.Fatal(err) }
				if err := os.Remove(cfg.Server.TLS.KeyFile); err != nil { t.Fatal(err) }
			}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil { t.Fatal(err) }
			defer listener.Close()
			done := make(chan error, 1)
			go func() {
				if directTLS {
					done <- server.ServeTLS(listener, "", "")
				} else {
					done <- server.Serve(listener)
				}
			}()
			defer server.Close()
			transport := &http.Transport{}
			scheme := "http"
			if directTLS {
				scheme = "https"
				transport.TLSClientConfig = &tls.Config{RootCAs: roots}
			}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 5*time.Second}
			response, err := client.Get(scheme + "://" + listener.Addr().String())
			if err != nil { t.Fatal(err) }
			response.Body.Close()
			if response.StatusCode != http.StatusNoContent {
				t.Fatalf("unexpected HTTP status: %d", response.StatusCode)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil { t.Fatal(err) }
			select {
			case err := <-done:
				if !errors.Is(err, http.ErrServerClosed) { t.Fatal(err) }
			case <-ctx.Done():
				t.Fatal("HTTP serving did not stop")
			}
		})
	}
}

func TestPrepareHTTPTransportRejectsInvalidCredentials(t *testing.T) {
	var cfg config.Config
	cfg.Server.ListenAddress = "127.0.0.1:8080"
	cfg.Server.TLS.Enabled = true
	cfg.Server.TLS.CertFile = filepath.Join(t.TempDir(), "missing.pem")
	cfg.Server.TLS.KeyFile = cfg.Server.TLS.CertFile
	handler := http.HandlerFunc(func(http.ResponseWriter, *http.Request){})
	if server, err := newHTTPServer(cfg, handler); err == nil || server != nil {
		t.Fatal("missing TLS credentials accepted")
	}
	cert, key, _ := testTransportCertificate(t)
	_, otherKey, _ := testTransportCertificate(t)
	cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile = cert, otherKey
	if server, err := newHTTPServer(cfg, handler); err == nil || server != nil {
		t.Fatal("mismatched TLS credentials accepted")
	}
	cfg.Server.TLS.KeyFile = key
	if server, err := newHTTPServer(cfg, nil); err == nil || server != nil {
		t.Fatal("nil handler accepted")
	}
}

func TestHTTPTransportPeerPolicy(t *testing.T) {
	var cfg config.Config
	cfg.Server.ListenAddress = "127.0.0.1:8080"
	cfg.Server.TrustedProxies = []string{"192.0.2.10", "2001:db8:1::/48"}
	for _, tc := range []struct {
		name, peer, forwardedFor, forwardedProto string
		tls, allowed bool
	}{
		{"IPv4 loopback", "127.0.0.1:1234", "", "", false, true},
		{"IPv6 loopback", "[::1]:1234", "", "", false, true},
		{"mapped loopback", "[::ffff:127.0.0.1]:1234", "", "", false, true},
		{"trusted IPv4", "192.0.2.10:1234", "203.0.113.8", "https", false, true},
		{"mapped trusted IPv4", "[::ffff:192.0.2.10]:1234", "", "", false, true},
		{"trusted IPv6 network", "[2001:db8:1::2]:1234", "", "", false, true},
		{"untrusted private IP", "192.168.1.50:1234", "", "", false, false},
		{"untrusted public IP", "203.0.113.8:1234", "", "", false, false},
		{"spoofed proxy", "203.0.113.8:1234", "192.0.2.10", "https", false, false},
		{"spoofed loopback", "203.0.113.8:1234", "127.0.0.1", "https", false, false},
		{"untrusted IPv6", "[2001:db8:2::2]:1234", "", "", false, false},
		{"invalid peer", "invalid", "192.0.2.10", "https", false, false},
		{"direct TLS", "203.0.113.8:1234", "", "", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			server, err := newHTTPServer(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.WriteHeader(http.StatusNoContent)
			}))
			if err != nil { t.Fatal(err) }
			for _, route := range []struct{ method, path string }{
				{http.MethodPost, "/login"}, {http.MethodOptions, "/login"},
				{http.MethodGet, "/ws"}, {http.MethodGet, "/health/live"},
				{http.MethodGet, "/health/ready"},
			} {
				req := httptest.NewRequest(route.method, route.path, nil)
				req.RemoteAddr = tc.peer
				req.Header.Set("X-Forwarded-For", tc.forwardedFor)
				req.Header.Set("X-Forwarded-Proto", tc.forwardedProto)
				if tc.tls { req.TLS = &tls.ConnectionState{} }
				rec := httptest.NewRecorder()
				server.Handler.ServeHTTP(rec, req)
				want := http.StatusForbidden
				if tc.allowed { want = http.StatusNoContent }
				if rec.Code != want || rec.Body.Len() != 0 {
					t.Fatalf("%s %s: unexpected response %d %q", route.method, route.path, rec.Code, rec.Body.String())
				}
			}
			wantCalls := 0
			if tc.allowed { wantCalls = 5 }
			if calls != wantCalls { t.Fatalf("router calls = %d, want %d", calls, wantCalls) }
		})
	}
}

func TestHTTPTransportWithoutTrustedProxies(t *testing.T) {
	var cfg config.Config
	cfg.Server.ListenAddress = "127.0.0.1:8080"
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	server, err := newHTTPServer(cfg, handler)
	if err != nil { t.Fatal(err) }
	req := httptest.NewRequest(http.MethodGet, "/health/live", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	rec := httptest.NewRecorder()
	server.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden { t.Fatal("unconfigured proxy accepted") }
	cfg.Server.TrustedProxies = []string{"invalid"}
	if server, err := newHTTPServer(cfg, handler); err == nil || server != nil {
		t.Fatal("invalid proxy configuration accepted")
	}
}

func TestHTTPTransportReadAndIdleDeadlines(t *testing.T) {
	var cfg config.Config
	cfg.Server.ListenAddress = "127.0.0.1:8080"
	cfg.Server.ReadHeaderTimeoutSeconds = 1
	cfg.Server.ReadTimeoutSeconds = 2
	cfg.Server.IdleTimeoutSeconds = 1
	bodyResult := make(chan error, 1)
	server, err := newHTTPServer(cfg, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, err := io.ReadAll(r.Body)
			bodyResult <- err
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	if err != nil { t.Fatal(err) }
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil { t.Fatal(err) }
	t.Cleanup(func() { _ = listener.Close() })
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Close()
		select {
		case err := <-done:
			if !errors.Is(err, http.ErrServerClosed) { t.Error(err) }
		case <-time.After(5*time.Second):
			t.Error("HTTP server did not stop")
		}
	})
	dial := func(t *testing.T) net.Conn {
		t.Helper()
		conn, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
		if err != nil { t.Fatal(err) }
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(5*time.Second)); err != nil { t.Fatal(err) }
		return conn
	}
	t.Run("incomplete header", func(t *testing.T) {
		conn := dial(t)
		if _, err := fmt.Fprint(conn, "GET / HTTP/1.1\r\nHost: localhost\r\nX-Slow: "); err != nil { t.Fatal(err) }
		// The server may close immediately after its timeout or send a
		// rejection first. A local client-side deadline is not success.
		_, err := io.ReadAll(conn)
		if err != nil { t.Fatalf("server did not terminate header read: %v", err) }
	})
	t.Run("incomplete body", func(t *testing.T) {
		conn := dial(t)
		if _, err := fmt.Fprint(conn, "POST /login HTTP/1.1\r\nHost: localhost\r\nContent-Length: 4\r\n\r\na"); err != nil { t.Fatal(err) }
		select {
		case err := <-bodyResult:
			var timeout net.Error
			if !errors.As(err, &timeout) || !timeout.Timeout() { t.Fatalf("body read did not time out: %v", err) }
		case <-time.After(5*time.Second):
			t.Fatal("body read remained blocked")
		}
	})
	t.Run("idle keep-alive", func(t *testing.T) {
		conn := dial(t)
		if _, err := fmt.Fprint(conn, "GET /health/live HTTP/1.1\r\nHost: localhost\r\n\r\n"); err != nil { t.Fatal(err) }
		reader := bufio.NewReader(conn)
		response, err := http.ReadResponse(reader, nil)
		if err != nil { t.Fatal(err) }
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent || response.Close { t.Fatal("expected reusable HTTP connection") }
		if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) { t.Fatalf("idle connection did not close: %v", err) }
	})
}

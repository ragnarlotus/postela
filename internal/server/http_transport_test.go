package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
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

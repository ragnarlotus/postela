package server

import (
	"crypto/tls"
	"fmt"
	"net/http"

	"github.com/ragnarlotus/postela/internal/config"
)

// newHTTPServer prepares the transport after configuration validation.
// It loads direct TLS credentials before opening any socket. The caller
// must enforce listener restrictions and complete service initialization
// before serving requests, and must own the coordinated shutdown.
func newHTTPServer(cfg config.Config, handler http.Handler) (*http.Server, error) {
	if handler == nil {
		return nil, fmt.Errorf("HTTP transport requires a handler")
	}
	server := &http.Server{
		Addr: cfg.Server.ListenAddress,
		Handler: handler,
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

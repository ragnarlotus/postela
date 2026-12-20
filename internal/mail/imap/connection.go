package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strconv"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

var ErrConnectionFailed = errors.New("imap-connection-failed")

// Connect establishes an encrypted, not-yet-authenticated IMAP connection.
// The caller owns the returned client and must close it when finished.
// Supply a bounded context for TCP, TLS and greeting/STARTTLS negotiation.
// The optional unilateral handler must not block the library's reader.
func Connect(ctx context.Context, server config.ResolvedMailServer, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	return connect(ctx, server, imapclient.Options{UnilateralData: handler})
}

// Connection options distinguish operation connections from persistent ones
// and support trusted test certificates. TLS verification remains mandatory.
func connect(ctx context.Context, server config.ResolvedMailServer, options imapclient.Options) (*imapclient.Client, error) {
	if server.Host == "" || server.Port < 1 || server.Port > 65535 {
		return nil, fmt.Errorf("%w: invalid server endpoint", ErrConnectionFailed)
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, fmt.Errorf("%w: connection context requires a deadline", ErrConnectionFailed)
	}

	tlsConfig := options.TLSConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	} else {
		tlsConfig = tlsConfig.Clone()
	}
	tlsConfig.ServerName = server.Host
	tlsConfig.InsecureSkipVerify = false
	if tlsConfig.MinVersion < tls.VersionTLS12 {
		tlsConfig.MinVersion = tls.VersionTLS12
	}
	options.TLSConfig = tlsConfig
	options.InsecureSkipVerify = false
	options.AllowInsecureAuth = false
	address := net.JoinHostPort(server.Host, strconv.FormatInt(server.Port, 10))
	var client *imapclient.Client
	var err error
	switch server.Encryption {
	case "tls":
		client, err = imapclient.DialTLS(ctx, address, &options)
	case "starttls":
		client, err = imapclient.DialStartTLS(ctx, address, &options)
	default:
		return nil, fmt.Errorf("%w: unsupported encryption mode", ErrConnectionFailed)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrConnectionFailed, err)
	}
	// A PREAUTH greeting must never bypass independent authentication.
	if client.State() != imapclient.StateNotAuthenticated {
		_ = client.Close()
		<-client.Done()
		return nil, fmt.Errorf("%w: expected an unauthenticated IMAP session", ErrConnectionFailed)
	}
	if err := ctx.Err(); err != nil {
		_ = client.Close()
		<-client.Done()
		return nil, fmt.Errorf("%w: %w", ErrConnectionFailed, err)
	}
	return client, nil
}

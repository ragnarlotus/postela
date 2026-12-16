package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"slices"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

var (
	ErrUnsupportedCapabilities = errors.New("imap-unsupported-capabilities")
	ErrMonitoringFailed         = errors.New("imap-monitoring-failed")
)

// OpenMonitoring opens, authenticates and subscribes a dedicated persistent
// connection. Supply an overall setup deadline and the effective TCP keepalive
// settings; the caller owns the returned client and supervises Client.Done().
// The setup context does not control the lifetime of a successfully opened
// monitor. Account ownership and recovery are coordinated by the service.
// This is not independent login authentication: a monitoring credential
// rejection must not be counted as a rejected login attempt.
func OpenMonitoring(ctx context.Context, server config.ResolvedMailServer, password string, handler *imapclient.UnilateralDataHandler, keepAlive net.KeepAliveConfig) (*imapclient.Client, error) {
	return openMonitoring(ctx, server, password, handler, keepAlive, nil)
}

func openMonitoring(ctx context.Context, server config.ResolvedMailServer, password string, handler *imapclient.UnilateralDataHandler, keepAlive net.KeepAliveConfig, tlsConfig *tls.Config) (*imapclient.Client, error) {
	if !keepAlive.Enable {
		return nil, fmt.Errorf("%w: TCP keepalive must be enabled", ErrMonitoringFailed)
	}
	client, err := authenticate(ctx, server, password, imapclient.Options{
		TLSConfig:          tlsConfig,
		UnilateralData:     handler,
		DisableReadTimeout: true,
		Dialer:             &net.Dialer{KeepAliveConfig: keepAlive},
	})
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			return nil, fmt.Errorf("%w: monitoring authentication rejected", ErrMonitoringFailed)
		}
		return nil, err
	}
	if err := PrepareMonitoring(ctx, client); err != nil {
		return nil, err
	}
	return client, nil
}

// PrepareMonitoring establishes the required subscription on a dedicated,
// independently authenticated, unselected connection. The caller must install
// nonblocking unilateral handlers before connecting and coordinate account
// ownership and the lifetime of monitoring. On failure the connection is
// closed; on success it remains owned by the caller.
func PrepareMonitoring(ctx context.Context, client *imapclient.Client) error {
	if client == nil {
		return fmt.Errorf("%w: missing authenticated connection", ErrMonitoringFailed)
	}
	success := false
	defer func() {
		if !success {
			_ = client.Close()
		}
	}()
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("%w: monitoring setup requires a deadline", ErrMonitoringFailed)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrMonitoringFailed, err)
	}
	if err := ValidateRequiredCapabilities(client); err != nil {
		return err
	}

	stop := context.AfterFunc(ctx, func() { _ = client.Close() })
	defer stop()

	enabled, err := client.Enable(nil, "CONDSTORE").Wait(ctx)
	if err != nil {
		return fmt.Errorf("%w: ENABLE CONDSTORE failed", ErrMonitoringFailed)
	}
	if !slices.Contains(enabled, "CONDSTORE") {
		return fmt.Errorf("%w: server did not enable CONDSTORE", ErrMonitoringFailed)
	}

	err = client.Notify(ctx, []imapclient.NotifyFilter{{
		Specifier: imapclient.NotifyPersonal,
		Events: []imapclient.NotifyEventName{
			imapclient.NotifyEventMessageNew,
			imapclient.NotifyEventMessageExpunge,
			imapclient.NotifyEventFlagChange,
			imapclient.NotifyEventMailboxName,
			imapclient.NotifyEventSubscriptionChange,
		},
	}}, nil)
	if err != nil {
		return fmt.Errorf("%w: NOTIFY PERSONAL failed", ErrMonitoringFailed)
	}
	if !stop() || ctx.Err() != nil || client.State() != imapclient.StateAuthenticated {
		return fmt.Errorf("%w: monitoring setup interrupted", ErrMonitoringFailed)
	}
	success = true
	return nil
}

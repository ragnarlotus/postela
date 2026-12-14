package imap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kiliant/go-imap/imapclient"
)

var (
	ErrUnsupportedCapabilities = errors.New("imap-unsupported-capabilities")
	ErrMonitoringFailed         = errors.New("imap-monitoring-failed")
)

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
	if client.State() != imapclient.StateAuthenticated {
		return fmt.Errorf("%w: expected an authenticated unselected connection", ErrMonitoringFailed)
	}

	// RTSN003 requires actual advertisement after authentication, not
	// capabilities inferred from another protocol revision.
	capabilities := client.Capabilities()
	var missing []string
	for _, name := range []string{"NOTIFY", "CONDSTORE", "ENABLE"} {
		if !capabilities[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("%w: missing %s", ErrUnsupportedCapabilities, strings.Join(missing, ", "))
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

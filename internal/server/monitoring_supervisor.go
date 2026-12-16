package server

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/session"
)

// monitorSupervisor belongs to the service, not to an HTTPS request. It
// retains no password and starts a single worker when a new account monitor
// is admitted. Stop admitting logins before cancelling ctx and waiting for
// workers during shutdown. Closing all live monitors is a separate shutdown
// responsibility.
type monitorSupervisor struct {
	ctx context.Context
	registry *session.Registry
	lifecycle *session.AccountLifecycle
	monitors *monitoring.Accounts
	interval, timeout time.Duration
	open func(context.Context, string, string) (*imapclient.Client, error)
	onRestored func(session.Session, *imapclient.Client)
	onRevoked func([]session.Session)
	workers sync.WaitGroup
}

func newMonitorSupervisor(ctx context.Context, registry *session.Registry, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts, interval, timeout time.Duration,
	open func(context.Context, string, string) (*imapclient.Client, error),
	onRestored func(session.Session, *imapclient.Client), onRevoked func([]session.Session)) (*monitorSupervisor, error) {
	if ctx == nil || registry == nil || lifecycle == nil || monitors == nil || interval <= 0 || timeout <= 0 || open == nil || onRestored == nil || onRevoked == nil {
		return nil, fmt.Errorf("invalid monitoring supervisor configuration")
	}
	return &monitorSupervisor{
		ctx: ctx, registry: registry, lifecycle: lifecycle, monitors: monitors,
		interval: interval, timeout: timeout, open: open,
		onRestored: onRestored, onRevoked: onRevoked,
	}, nil
}

// start is called under the account lifecycle lease only for a newly
// admitted monitor. Recovery itself never starts another supervisor.
func (s *monitorSupervisor) start(account session.Session, client *imapclient.Client) {
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		s.run(account, client)
	}()
}

func (s *monitorSupervisor) run(account session.Session, client *imapclient.Client) {
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-client.Done():
		}
		next, revoked, err := recoverMonitoredAccount(s.ctx, s.registry, s.lifecycle, s.monitors, account, client,
			s.interval, s.timeout, func(ctx context.Context, password string) (*imapclient.Client, error) {
				return s.open(ctx, account.Email, password)
			})
		if len(revoked) != 0 {
			// The sessions have already been invalidated. Their transport
			// closure must not be skipped if shutdown races with exhaustion.
			s.onRevoked(revoked)
		}
		if err != nil || next == nil {
			return
		}
		// Track the exact replacement returned by this recovery; a later
		// admission may already have retired it. The restored-state hook
		// must check that this generation remains current before refreshing.
		s.onRestored(account, next)
		client = next
	}
}

package server

import (
	"context"
	"errors"
	"sync"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/session"
)

var errIMAPOperationReservation = errors.New("operation has no available IMAP reservation")

type imapOperationContextKey struct{}

// The scope is private to one promoted work item. It is not another slot
// counter: its only purpose is to bind credential use to the granted
// reservation and prevent overlapping connections within that reservation.
type imapOperationScope struct {
	registry *session.Registry
	identity session.Session
	mu       sync.Mutex
	finished bool
}

func operationIMAPScope(ctx context.Context) *imapOperationScope {
	scope, _ := ctx.Value(imapOperationContextKey{}).(*imapOperationScope)
	return scope
}

// Called only after scheduler admission. finish must complete before
// releasing the slot, including any connection cleanup still in progress.
func (work operationWork) executionContext(ctx context.Context, registry *session.Registry) (context.Context, func()) {
	if !work.usesIMAP {
		return ctx, func() {}
	}
	scope := &imapOperationScope{registry: registry, identity: work.identity}
	return context.WithValue(ctx, imapOperationContextKey{}, scope), func() {
		scope.mu.Lock()
		scope.finished = true
		scope.mu.Unlock()
	}
}

// Mixed operations borrow the same reservation in both phases, but the
// effect must use the service lifetime, never the cancelable display context.
func imapEffectContext(display, service context.Context) context.Context {
	if scope := operationIMAPScope(display); scope != nil {
		return context.WithValue(service, imapOperationContextKey{}, scope)
	}
	return service
}

// withOperationIMAP uses the authenticated session identity from the
// scheduler, not request parameters. A retained detached session can still
// supply credentials for an admitted effect. A revoked or expired session
// cannot open a new connection. Only one connection can be borrowed per
// reservation at a time; successive synchronous phases may open their own.
func withOperationIMAP(ctx context.Context, cfg config.Config,
	run func(context.Context, *imapclient.Client) error) error {
	return withOperationIMAPUsing(ctx, cfg, run, mailimap.WithOperationConnection)
}

func withOperationIMAPUsing(ctx context.Context, cfg config.Config,
	run func(context.Context, *imapclient.Client) error,
	open func(context.Context, config.ResolvedMailServer, string, func(context.Context, *imapclient.Client) error) error) error {
	if ctx == nil || run == nil {
		return errors.New("IMAP operation requires a context and handler")
	}
	scope := operationIMAPScope(ctx)
	if scope == nil || !scope.mu.TryLock() {
		return errIMAPOperationReservation
	}
	defer scope.mu.Unlock()
	if scope.finished {
		return errIMAPOperationReservation
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Reject an unbounded operation before even looking up credentials.
	if _, ok := ctx.Deadline(); !ok {
		return errors.New("IMAP operation requires a deadline")
	}
	account, err := cfg.ResolveMailAccount(scope.identity.Email)
	if err != nil {
		return err
	}
	password, err := scope.registry.Password(scope.identity.ID)
	if err != nil {
		return err
	}
	return open(ctx, account.IMAP, password, run)
}

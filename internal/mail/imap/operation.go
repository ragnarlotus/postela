package imap

import (
	"context"
	"fmt"
	"sync"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

// WithOperationConnection owns one independent authenticated connection for
// a synchronous operation phase. The caller must supply a deadline covering
// authentication and commands, and use that context for all command waits.
// It must not retain the client or start work that outlives run.
//
// Cancellation closes the transport, including when a command is blocked
// writing its prelude. Join the close and response reader before returning
// so the caller may safely release its shared operation reservation. Never
// replay commands or replace an already confirmed result with a cleanup error.
func WithOperationConnection(ctx context.Context, server config.ResolvedMailServer, password string,
	run func(context.Context, *imapclient.Client) error) error {
	return withOperationConnection(ctx, server, password, imapclient.Options{}, run)
}

func withOperationConnection(ctx context.Context, server config.ResolvedMailServer, password string,
	options imapclient.Options, run func(context.Context, *imapclient.Client) error) error {
	if ctx == nil || run == nil {
		return fmt.Errorf("%w: missing operation context or handler", ErrConnectionFailed)
	}
	if _, ok := ctx.Deadline(); !ok {
		return fmt.Errorf("%w: operation context requires a deadline", ErrConnectionFailed)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	client, err := authenticate(ctx, server, password, options)
	if err != nil {
		return err
	}
	closeClient := sync.OnceFunc(func() {
		_ = client.Close()
		<-client.Done()
	})
	stop := context.AfterFunc(ctx, closeClient)
	defer func() {
		stop()
		closeClient()
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	return run(ctx, client)
}

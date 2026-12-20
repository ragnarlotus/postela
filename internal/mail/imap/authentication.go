package imap

import (
	"context"
	"errors"
	"fmt"
	"sync"

	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

var ErrInvalidCredentials = errors.New("invalid-credentials")

// Authenticate opens a fresh encrypted connection for each attempt, even if
// another session for the same account exists. It returns an authenticated
// client with refreshed capabilities; the caller owns the connection.
// A successful IMAP authentication alone does not complete a Postela login.
func Authenticate(ctx context.Context, server config.ResolvedMailServer, password string, handler *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
	return authenticate(ctx, server, password, imapclient.Options{UnilateralData: handler})
}

func authenticate(ctx context.Context, server config.ResolvedMailServer, password string, options imapclient.Options) (*imapclient.Client, error) {
	client, err := connect(ctx, server, options)
	if err != nil {
		return nil, err
	}
	// The command prelude may perform synchronous writes. Close the
	// transport on cancellation as well as relying on command Wait.
	closeClient := sync.OnceFunc(func() {
		_ = client.Close()
		<-client.Done()
	})
	stop := context.AfterFunc(ctx, closeClient)

	success := false
	defer func() {
		stop()
		if !success {
			closeClient()
		}
	}()

	// Do not depend on CAPABILITY being present in the greeting.
	if err := client.Capability(ctx, nil); err != nil {
		return nil, authenticationFailure(ctx, client, err, false)
	}

	// Restrict SASL selection to password mechanisms. Otherwise this
	// library may send the user's password as an OAuth bearer token.
	err = client.Authenticate(ctx, server.Username, password, &imapclient.AuthenticateOptions{
		CredentialKind: imapclient.CredentialPassword,
	})
	var protocolError *wireimap.Error
	if errors.As(err, &protocolError) &&
		protocolError.Type == wireimap.ErrorTypeProtocol &&
		protocolError.Code == imapclient.CodeNoCompatibleAuthMechanism &&
		!client.Supports("LOGINDISABLED") && ctx.Err() == nil {
		// This synthetic error means no SASL exchange was sent. Never
		// retry with LOGIN after a server rejection or a transport error.
		err = client.Login(ctx, server.Username, password, nil)
	}
	if err != nil {
		return nil, authenticationFailure(ctx, client, err, true)
	}
	if !stop() || ctx.Err() != nil {
		return nil, fmt.Errorf("%w: authentication cancelled", ErrConnectionFailed)
	}
	if client.State() != imapclient.StateAuthenticated {
		return nil, fmt.Errorf("%w: IMAP session is not authenticated", ErrConnectionFailed)
	}
	success = true
	return client, nil
}

// Only a tagged authentication NO in the unauthenticated state may count
// as a rejected credential. In particular, the library refreshes CAPABILITY
// after authentication, and a failure of that command is not a rejection.
// Do not propagate server-supplied response text, arguments or underlying
// authentication errors: these can contain sensitive credential material.
func authenticationFailure(ctx context.Context, client *imapclient.Client, err error, duringAuthentication bool) error {
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ErrConnectionFailed, ctx.Err())
	}
	var protocolError *wireimap.Error
	if duringAuthentication && client.State() == imapclient.StateNotAuthenticated &&
		errors.As(err, &protocolError) && protocolError.Type == wireimap.ErrorTypeNo && protocolError.Tag != "" &&
		(protocolError.Code == "" || protocolError.Code == wireimap.CodeAuthenticationFailed) {
		return ErrInvalidCredentials
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("%w: authentication interrupted", ErrConnectionFailed)
	}
	if errors.As(err, &protocolError) {
		return fmt.Errorf("%w: IMAP authentication protocol failure", ErrConnectionFailed)
	}
	return fmt.Errorf("%w: IMAP authentication transport or mechanism failure", ErrConnectionFailed)
}

package imap

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
)

func TestOperationConnectionLifecycle(t *testing.T) {
	failure := errors.New("operation failed")
	for _, tc := range []struct {
		name string
		reply bool
		want error
	}{
		{name: "success", reply: true},
		{name: "handler failure", reply: true, want: failure},
		{name: "command deadline"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serverTLS, clientTLS := testTLS(t)
			server, done := testIMAPServer(t, "tls", func(conn net.Conn) error {
				secure := tls.Server(conn, serverTLS)
				if _, err := fmt.Fprint(secure, "* OK ready\r\n"); err != nil {
					return err
				}
				reader := bufio.NewReader(secure)
				if err := authTestCapability(secure, reader, "IMAP4rev1 AUTH=PLAIN SASL-IR", true); err != nil {
					return err
				}
				line, err := reader.ReadString('\n')
				if err != nil {
					return err
				}
				fields := strings.Fields(line)
				if len(fields) != 4 || fields[1] != "AUTHENTICATE" || fields[2] != "PLAIN" {
					return fmt.Errorf("expected independent authentication")
				}
				if _, err := fmt.Fprintf(secure, "%s OK authenticated\r\n", fields[0]); err != nil {
					return err
				}
				if err := authTestCapability(secure, reader, "IMAP4rev1 CONDSTORE NOTIFY", true); err != nil {
					return err
				}
				line, err = reader.ReadString('\n')
				if err != nil {
					return err
				}
				fields = strings.Fields(line)
				if len(fields) != 2 || fields[1] != "NOOP" {
					return fmt.Errorf("expected operation command")
				}
				if tc.reply {
					if _, err := fmt.Fprintf(secure, "%s OK complete\r\n", fields[0]); err != nil {
						return err
					}
				}
				// No command retry or LOGOUT round trip is needed. The
				// connection must be closed even when NOOP never replies.
				if _, err := reader.ReadString('\n'); err == nil {
					return fmt.Errorf("unexpected command after operation")
				} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
					return fmt.Errorf("connection not closed before wire deadline")
				}
				return nil
			})
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			var used *imapclient.Client
			err := withOperationConnection(ctx, server, "password", imapclient.Options{TLSConfig: clientTLS},
				func(commandCtx context.Context, client *imapclient.Client) error {
					used = client
					if client.State() != imapclient.StateAuthenticated {
						return errors.New("operation client not authenticated")
					}
					if err := client.Noop(nil).Wait(commandCtx); err != nil {
						return err
					}
					return tc.want
				})
			if used == nil {
				t.Fatalf("operation never obtained a client: %v", err)
			}
			if tc.reply {
				if !errors.Is(err, tc.want) {
					t.Fatalf("operation outcome changed: %v, want %v", err, tc.want)
				}
			} else if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				t.Fatalf("stalled operation did not fail on deadline: %v", err)
			}
			select {
			case <-used.Done():
			default:
				t.Fatal("operation returned before the IMAP reader stopped")
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOperationConnectionRequiresBoundedContext(t *testing.T) {
	called := false
	run := func(context.Context, *imapclient.Client) error {
		called = true
		return nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	cancel()
	for _, tc := range []struct {
		ctx context.Context
		want error
	}{
		{context.Background(), ErrConnectionFailed},
		{ctx, context.Canceled},
	} {
		if err := WithOperationConnection(tc.ctx, config.ResolvedMailServer{}, "password", run); !errors.Is(err, tc.want) {
			t.Fatalf("unusable context accepted: %v", err)
		}
	}
	if called {
		t.Fatal("operation ran without a usable context")
	}
}

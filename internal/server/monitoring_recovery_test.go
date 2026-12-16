package server

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	mailimap "github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestRecoverMonitoredAccount(t *testing.T) {
	for _, succeed := range []bool{true, false} {
		name := "exhaustion"
		if succeed {
			name = "restored"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			db := openLoginTestDB(t)
			cfg := testLoginConfig()
			cfg.Sessions.MaxSessionsPerAccount = 2
			registry, err := session.NewRegistry(4)
			if err != nil {
				t.Fatal(err)
			}
			var lifecycle session.AccountLifecycle
			var monitors monitoring.Accounts
			open := func(ctx context.Context) (*imapclient.Client, error) {
				return loginTestMonitor(t, ctx)
			}
			req := protocol.LoginRequest{Password: "first-password", SessionTransport: "bearer", ProtocolVersion: protocol.Version}
			const email = "user@example.com"
			first, _, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open)
			if err != nil {
				t.Fatal(err)
			}
			req.Password = "second-password"
			second, token, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, email, req, time.Now(), open)
			if err != nil {
				t.Fatal(err)
			}
			other, otherToken, err := registerMonitoredLogin(ctx, db, cfg, registry, &lifecycle, &monitors, "other@example.com", req, time.Now(), open)
			if err != nil {
				t.Fatal(err)
			}
			old, ok := monitors.Snapshot(email)
			if !ok {
				t.Fatal("missing monitor")
			}
			if removed, err := invalidateMonitoredSession(ctx, registry, &lifecycle, &monitors, first); err != nil || !removed {
				t.Fatal("owner invalidation failed")
			}
			_ = old.Client.Close()
			<-old.Client.Done()
			var attempts atomic.Int32
			reconnect := func(attemptCtx context.Context, password string) (*imapclient.Client, error) {
				if password != "second-password" {
					t.Error("recovery used invalidated owner credentials")
				}
				n := attempts.Add(1)
				if _, ok := attemptCtx.Deadline(); !ok {
					t.Error("attempt lacks deadline")
				}
				if n == 1 {
					<-attemptCtx.Done()
					return nil, attemptCtx.Err()
				}
				if succeed && n == 2 {
					return loginTestMonitor(t, attemptCtx)
				}
				return nil, mailimap.ErrMonitoringFailed
			}
			removed, err := recoverMonitoredAccount(ctx, registry, &lifecycle, &monitors, first, old.Client, time.Millisecond, 100*time.Millisecond, reconnect)
			if succeed {
				if err != nil || len(removed) != 0 || attempts.Load() != 2 {
					t.Fatalf("recovery failed: %v, attempts %d", err, attempts.Load())
				}
				current, ok := monitors.Snapshot(email)
				if !ok || current.Client == old.Client || current.Owner != second.ID || current.Recovering {
					t.Fatal("restoration failed to publish the new monitor")
				}
				if got, err := registry.Lookup(token, session.TransportBearer, protocol.Version); err != nil || got != second {
					t.Fatal("restored session was invalidated")
				}
			} else {
				if !errors.Is(err, mailimap.ErrMonitoringFailed) || len(removed) != 1 || removed[0] != second || attempts.Load() != 3 {
					t.Fatalf("incorrect exhaustion: %v, attempts %d", err, attempts.Load())
				}
				if _, ok := monitors.Snapshot(email); ok {
					t.Fatal("exhausted monitor was retained")
				}
				if _, err := registry.Lookup(token, session.TransportBearer, protocol.Version); !errors.Is(err, session.ErrInvalidSession) {
					t.Fatal("affected session was not invalidated")
				}
			}
			n := attempts.Load()
			if removed, err := recoverMonitoredAccount(ctx, registry, &lifecycle, &monitors, first, old.Client, time.Millisecond, time.Second, reconnect); err != nil || len(removed) != 0 || attempts.Load() != n {
				t.Fatal("stale termination restarted recovery")
			}
			if got, err := registry.Lookup(otherToken, session.TransportBearer, protocol.Version); err != nil || got != other {
				t.Fatal("recovery affected unrelated account")
			}
		})
	}
}

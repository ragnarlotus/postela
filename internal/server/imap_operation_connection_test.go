package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestOperationIMAPBindsSessionAndReservation(t *testing.T) {
	var cfg config.Config
	const settings = `
[mail.domains."example.com".imap]
host = "imap.example.com"
port = 993
encryption = "tls"
[mail.accounts."user@example.com".imap]
username = "imap-user"
`
	if _, err := toml.Decode(settings, &cfg); err != nil {
		t.Fatal(err)
	}
	registry, err := session.NewRegistry(2)
	if err != nil {
		t.Fatal(err)
	}
	identity, _, err := registry.Register(session.Identity{Email: "user@example.com", Transport: session.TransportBearer,
		ProtocolVersion: protocol.Version}, "session-password", 2, time.Minute, func() (int64, error) { return 1, nil })
	if err != nil {
		t.Fatal(err)
	}
	work := operationWork{identity: identity, usesIMAP: true}
	parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx, finish := work.executionContext(parent, registry)
	defer finish()
	run := func(context.Context, *imapclient.Client) error { return nil }
	calls := 0
	open := func(_ context.Context, server config.ResolvedMailServer, password string,
		_ func(context.Context, *imapclient.Client) error) error {
		calls++
		if server.Username != "imap-user" || server.Host != "imap.example.com" || password != "session-password" {
			t.Error("operation did not use the reserved session's credentials and resolved account")
		}
		// A nested acquisition in the same reservation cannot dial.
		if err := withOperationIMAP(ctx, cfg, run); !errors.Is(err, errIMAPOperationReservation) {
			t.Errorf("overlapping acquisition not rejected: %v", err)
		}
		return nil
	}
	if err := withOperationIMAPUsing(ctx, cfg, run, open); err != nil {
		t.Fatal(err)
	}
	if err := withOperationIMAPUsing(ctx, cfg, run, open); err != nil {
		t.Fatal("successive acquisition failed:", err)
	}
	if _, ok := registry.Invalidate(identity.ID); !ok {
		t.Fatal("session invalidation failed")
	}
	if err := withOperationIMAPUsing(ctx, cfg, run, open); !errors.Is(err, session.ErrInvalidSession) {
		t.Fatalf("revoked session could acquire a connection: %v", err)
	}
	finish()
	if err := withOperationIMAPUsing(ctx, cfg, run, open); !errors.Is(err, errIMAPOperationReservation) {
		t.Fatalf("released reservation could acquire a connection: %v", err)
	}
	if err := withOperationIMAPUsing(parent, cfg, run, open); !errors.Is(err, errIMAPOperationReservation) {
		t.Fatalf("unreserved work could acquire a connection: %v", err)
	}
	if calls != 2 {
		t.Fatalf("unexpected connection attempts: %d", calls)
	}
}

func TestExecutorsBindOperationIMAPScope(t *testing.T) {
	queries, effects := newSharedIMAPTestExecutors(t, 1, 2, time.Minute)
	_, token := registerOperationTestSession(t, queries.connections)
	current := attachOperationTestSession(t, queries.connections, token)
	contexts := make(chan context.Context, 4)
	q := queryTestWork(current, "query", func(ctx context.Context) protocol.Result {
		contexts <- ctx
		return protocol.Result{Type: "success"}
	})
	q.usesIMAP = true
	e := effectTestWork(current, "effect", func(ctx context.Context) protocol.Result {
		contexts <- ctx
		return protocol.Result{Type: "success"}
	})
	e.usesIMAP = true
	local := queryTestWork(current, "local", func(ctx context.Context) protocol.Result {
		contexts <- ctx
		return protocol.Result{Type: "success"}
	})
	if !queries.submit(q) || !effects.submit(e) || !queries.submit(local) {
		t.Fatal("work rejected")
	}
	queries.stopAdmission()
	effects.stopAdmission()
	drainQueryTestExecutor(t, queries)
	drainEffectTestExecutor(t, effects)

	scopes := make(map[*imapOperationScope]bool)
	for i := 0; i < 3; i++ {
		select {
		case ctx := <-contexts:
			if scope := operationIMAPScope(ctx); scope != nil {
				if scope.identity.ID != current.identity.ID || scope.registry != queries.connections.registry || !scope.finished {
					t.Fatal("scope not bound to the exact completed reservation")
				}
				scopes[scope] = true
			}
		default:
			t.Fatal("handler did not run")
		}
	}
	if len(scopes) != 2 {
		t.Fatal("IMAP and local execution were not isolated")
	}
}

func TestMixedIMAPEffectRetainsReservationWithoutDisplayCancellation(t *testing.T) {
	queries, effects := newSharedIMAPTestExecutors(t, 1, 2, time.Minute)
	_, token := registerOperationTestSession(t, queries.connections)
	current := attachOperationTestSession(t, queries.connections, token)
	type phaseContexts struct {
		display context.Context
		effect context.Context
	}
	phases := make(chan phaseContexts, 1)
	release := make(chan struct{})
	mixed := mixedTestWork(current, "mixed", func(display context.Context, effect runSideEffect) protocol.Result {
		if !effect(func(effectCtx context.Context) {
			phases <- phaseContexts{display, effectCtx}
			select {
			case <-release:
			case <-queries.ctx.Done():
			}
		}) {
			return protocol.Result{Type: "error"}
		}
		return protocol.Result{Type: "success"}
	})
	mixed.usesIMAP = true
	if !queries.submit(mixed) {
		t.Fatal("mixed operation rejected")
	}
	var first phaseContexts
	select {
	case first = <-phases:
	case <-time.After(5 * time.Second):
		t.Fatal("mixed effect did not start")
	}
	scope := operationIMAPScope(first.display)
	if scope == nil || operationIMAPScope(first.effect) != scope {
		t.Error("mixed effect did not inherit the same reservation")
	}
	next := queryTestWork(current, "mixed", queryTestResult("latest"))
	next.usesIMAP = true
	if !queries.submit(next) {
		t.Error("replacement rejected")
	}
	select {
	case <-first.display.Done():
	case <-time.After(5 * time.Second):
		t.Error("display context not cancelled")
	}
	if first.effect.Err() != nil {
		t.Error("supersession cancelled the admitted effect")
	}
	close(release)
	drainQueryTestExecutor(t, queries)
	drainEffectTestExecutor(t, effects)
	if scope != nil && !scope.finished {
		t.Error("mixed reservation not closed")
	}
	expectOperationTestResponse(t, current, `{"type":"response","operation":"mixed","result":{"type":"success","data":"latest"}}`)
}

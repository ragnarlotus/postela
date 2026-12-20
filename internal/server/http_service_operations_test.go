package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestHTTPServiceOperationLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	cfg.IMAP.MaxConnectionsPerSession = config.ResourceLimit{Value: 1}
	queryStarted, queryCanceled, effectStarted, effectRelease := make(chan struct{}), make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer func() {
		select { case <-effectRelease: default: close(effectRelease) }
	}()
	newDefinition := func(class operationClass, run operationHandler) operationDefinition {
		return operationDefinition{class: class, usesIMAP: true,
			prepare: func(session.Session, session.Connection, json.RawMessage) (operationHandler, *protocol.Result) {
				return run, nil
			}}
	}
	definitions := map[string]operationDefinition{
		"query": newDefinition(replaceableQuery, func(ctx context.Context) protocol.Result {
			if operationIMAPScope(ctx) == nil { t.Error("query missing reservation") }
			close(queryStarted)
			<-ctx.Done()
			close(queryCanceled)
			return protocol.Result{Type: "success"}
		}),
		"effect": newDefinition(sideEffectingOperation, func(ctx context.Context) protocol.Result {
			if operationIMAPScope(ctx) == nil { t.Error("effect missing reservation") }
			close(effectStarted)
			select {
			case <-effectRelease:
			case <-ctx.Done(): t.Error("accepted effect cancelled before drain")
			}
			return protocol.Result{Type: "success"}
		}),
	}
	service, err := newHTTPService(ctx, cfg, openLoginTestDB(t), slog.New(slog.NewJSONHandler(io.Discard, nil)),
		func(context.Context, string, string) (*imapclient.Client, error) {
			return nil, errors.New("unexpected monitor")
		}, func(session.Session, *imapclient.Client) {}, testLocalQueryLimit, definitions, func() bool { return true })
	if err != nil { t.Fatal(err) }
	defer service.cancelWorkers()
	_, token := registerOperationTestSession(t, service.connections)
	first := attachOperationTestSession(t, service.connections, token)
	receive := func(current *activeWebSocket, operation string) {
		service.connections.receive(ctx, current.identity, current.attachment, websocket.MessageText,
			[]byte(`{"type":"request","operation":"`+operation+`"}`))
	}
	receive(first, "query")
	expectOperationTestSignal(t, queryStarted)
	// Detaching the real service transport must cancel the running query,
	// not leave it occupying the account's only reservation after return.
	service.connections.unregister(first.attachment)
	if !service.registry.Detach(first.attachment, time.Minute) {
		t.Fatal("detach failed")
	}
	expectOperationTestSignal(t, queryCanceled)
	second := attachOperationTestSession(t, service.connections, token)
	receive(second, "effect")
	expectOperationTestSignal(t, effectStarted)
	service.stopOperationAdmission()
	// The effect is still running, so draining must not finish early.
	short, stop := context.WithCancel(ctx)
	stop()
	if err := service.drainOperations(short); !errors.Is(err, context.Canceled) {
		t.Fatalf("drain ignored active effect: %v", err)
	}
	// A recognized request received after the admission stop cannot enter
	// either scheduler; the real dispatcher must not execute it.
	receive(second, "query")
	receive(second, "effect")
	close(effectRelease)
	if err := service.drainOperations(ctx); err != nil { t.Fatal(err) }
	expectOperationTestResponse(t, second, `{"type":"response","operation":"effect","result":{"type":"success"}}`)
	select {
	case body := <-second.queue.messages:
		t.Fatalf("unexpected result after admission stop: %s", body)
	default:
	}
	select {
	case body := <-first.queue.messages:
		t.Fatalf("stale attachment received a result: %s", body)
	default:
	}
	if service.workerCtx.Err() != nil {
		t.Fatal("draining the executors cancelled the worker lifetime")
	}
	service.connections.unregister(second.attachment)
	service.registry.Detach(second.attachment, time.Minute)
}

func TestHTTPServiceRejectsUnresolvedLocalQueryLimit(t *testing.T) {
	for _, limit := range []config.ResourceLimit{{Automatic:true}, {Value:0}} {
		service, err := newHTTPService(t.Context(), testHTTPServiceConfig(), openLoginTestDB(t),
			slog.New(slog.NewJSONHandler(io.Discard, nil)),
			func(context.Context,string,string)(*imapclient.Client,error) {
				return nil, errors.New("unexpected monitor")
			}, func(session.Session,*imapclient.Client){}, limit, nil, func()bool{return true})
		if err == nil || service != nil {
			t.Fatal("unresolved local query execution bound was accepted")
		}
	}
}

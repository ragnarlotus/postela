package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func newEffectTestExecutor(t *testing.T,capacity int64,wait time.Duration) *sideEffectExecutor {
	t.Helper()
	registry,err := session.NewRegistry(4)
	if err != nil { t.Fatal(err) }
	connections,err := newWebSocketConnections(registry,config.ResourceLimit{Value:16},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err != nil { t.Fatal(err) }
	executor,err := newSideEffectExecutor(t.Context(),connections,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		config.ResourceLimit{Value:capacity},wait)
	if err != nil { t.Fatal(err) }
	connections.onDetached = executor.discardAttachment
	return executor
}

func registerEffectTestSession(t *testing.T,e *sideEffectExecutor) (session.Session,string) {
	t.Helper()
	identity,token,err := e.connections.registry.Register(session.Identity{
		Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version,
	},"password",4,time.Minute,func()(int64,error){return 1,nil})
	if err != nil { t.Fatal(err) }
	return identity,token
}

func attachEffectTestSession(t *testing.T,e *sideEffectExecutor,token string) *activeWebSocket {
	t.Helper()
	identity,attachment,err := e.connections.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err != nil { t.Fatal(err) }
	if err := e.connections.registry.ConfirmAttachment(attachment);err != nil { t.Fatal(err) }
	queue,err := newOutboundQueue(config.ResourceLimit{Value:16})
	if err != nil { t.Fatal(err) }
	current := &activeWebSocket{identity:identity,attachment:attachment,queue:queue}
	if !e.connections.register(current) { t.Fatal("attach failed") }
	return current
}

func effectTestWork(current *activeWebSocket,name string,run operationHandler) operationWork {
	return operationWork{name:name,class:sideEffectingOperation,identity:current.identity,attachment:current.attachment,run:run}
}

func effectTestSuccess(context.Context) protocol.Result { return protocol.Result{Type:"success"} }

func expectEffectResponse(t *testing.T,current *activeWebSocket,want string) {
	t.Helper()
	select {
	case body := <-current.queue.messages:
		if string(body) != want { t.Fatalf("response: %s; want %s",body,want) }
	case <-time.After(5*time.Second):
		t.Fatalf("response not delivered: %s",want)
	}
}

func expectEffectSignal(t *testing.T,signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5*time.Second): t.Fatal("handler did not start")
	}
}

func drainEffectTestExecutor(t *testing.T,e *sideEffectExecutor) {
	t.Helper()
	e.stopAdmission()
	ctx,cancel := context.WithTimeout(t.Context(),5*time.Second)
	defer cancel()
	if err := e.drain(ctx);err != nil { t.Fatal(err) }
}

func TestSideEffectExecutorFIFOAndIndependentSessions(t *testing.T) {
	e := newEffectTestExecutor(t,2,time.Minute)
	_,token := registerEffectTestSession(t,e)
	a := attachEffectTestSession(t,e,token)
	_,token = registerEffectTestSession(t,e)
	b := attachEffectTestSession(t,e,token)
	started,release := make(chan struct{}),make(chan struct{})
	order := make(chan string,3)
	first := effectTestWork(a,"first",func(ctx context.Context) protocol.Result {
		order <- "first"
		close(started)
		select { case <-release: case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})
	if !e.submit(first) { t.Fatal("first operation rejected") }
	expectEffectSignal(t,started)
	for _,name := range []string{"second","third"} {
		if !e.submit(effectTestWork(a,name,func(ctx context.Context) protocol.Result {
			order <- name
			return effectTestSuccess(ctx)
		})) { t.Fatalf("%s rejected despite free pending slot",name) }
	}
	if e.submit(effectTestWork(a,"overflow",func(context.Context) protocol.Result {
		order <- "overflow"
		return protocol.Result{Type:"success"}
	})) { t.Fatal("queue accepted more than the pending limit") }
	expectEffectResponse(t,a,`{"type":"response","operation":"overflow","result":{"type":"error","code":"operation-queue-full"}}`)
	if !e.submit(effectTestWork(b,"other",effectTestSuccess)) { t.Fatal("separate session was blocked") }
	expectEffectResponse(t,b,`{"type":"response","operation":"other","result":{"type":"success"}}`)
	select {
	case name := <-order:
		if name != "first" { t.Fatalf("first operation was %s",name) }
	default: t.Fatal("first did not execute")
	}
	select { case name := <-order: t.Fatalf("operation %s started ahead of first completion",name); default: }

	e.stopAdmission()
	if e.submit(effectTestWork(b,"after-stop",effectTestSuccess)) { t.Fatal("shutdown accepted new work") }
	ctx,cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.drain(ctx); !errors.Is(err,context.Canceled) { t.Fatalf("drain returned with a blocked handler: %v",err) }
	close(release)
	drainEffectTestExecutor(t,e)
	for _,name := range []string{"second","third"} {
		select {
		case got := <-order:
			if got != name { t.Fatalf("execution order %s, expected %s",got,name) }
		default: t.Fatalf("accepted operation %s did not execute",name)
		}
	}
	for _,name := range []string{"first","second","third"} {
		expectEffectResponse(t,a,`{"type":"response","operation":"`+name+`","result":{"type":"success"}}`)
	}
	select { case name := <-order: t.Fatalf("unexpected execution: %s",name); default: }
}

func TestSideEffectExecutorPendingTimeout(t *testing.T) {
	e := newEffectTestExecutor(t,1,time.Second)
	_,token := registerEffectTestSession(t,e)
	current := attachEffectTestSession(t,e,token)
	started,release,expiredRan := make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(effectTestWork(current,"first",func(ctx context.Context) protocol.Result {
		close(started)
		select { case <-release: case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})) { t.Fatal("first rejected") }
	expectEffectSignal(t,started)
	if !e.submit(effectTestWork(current,"expired",func(ctx context.Context) protocol.Result {
		close(expiredRan)
		return effectTestSuccess(ctx)
	})) { t.Fatal("pending rejected") }
	// The error must arrive while first is still executing, not when it finishes.
	expectEffectResponse(t,current,`{"type":"response","operation":"expired","result":{"type":"error","code":"operation-queue-timeout"}}`)
	if !e.submit(effectTestWork(current,"replacement",effectTestSuccess)) {
		t.Fatal("expired work did not release its pending slot")
	}
	close(release)
	drainEffectTestExecutor(t,e)
	expectEffectResponse(t,current,`{"type":"response","operation":"first","result":{"type":"success"}}`)
	expectEffectResponse(t,current,`{"type":"response","operation":"replacement","result":{"type":"success"}}`)
	select { case <-expiredRan: t.Fatal("expired operation executed"); default: }
}

func TestSideEffectExecutorDisconnectAndReattach(t *testing.T) {
	e := newEffectTestExecutor(t,1,time.Minute)
	_,token := registerEffectTestSession(t,e)
	old := attachEffectTestSession(t,e,token)
	started,release,queuedRan,runningFinished := make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(effectTestWork(old,"running",func(ctx context.Context) protocol.Result {
		close(started)
		select { case <-release: close(runningFinished); case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})) { t.Fatal("running rejected") }
	expectEffectSignal(t,started)
	if !e.submit(effectTestWork(old,"discarded",func(ctx context.Context) protocol.Result {
		close(queuedRan)
		return effectTestSuccess(ctx)
	})) { t.Fatal("pending rejected") }
	e.connections.unregister(old.attachment)
	if !e.connections.registry.Detach(old.attachment,time.Minute) { t.Fatal("detach failed") }
	next := attachEffectTestSession(t,e,token)
	if e.submit(effectTestWork(old,"stale",effectTestSuccess)) { t.Fatal("stale attachment accepted") }
	newStarted := make(chan struct{})
	if !e.submit(effectTestWork(next,"new",func(ctx context.Context) protocol.Result {
		close(newStarted)
		return effectTestSuccess(ctx)
	})) { t.Fatal("detached work retained pending capacity") }
	// The new generation must not overlap a running effect of the same session.
	e.discardAttachment(old.attachment)
	select { case <-newStarted: t.Fatal("new generation overtook running effect"); default: }
	close(release)
	drainEffectTestExecutor(t,e)
	expectEffectSignal(t,runningFinished)
	expectEffectResponse(t,next,`{"type":"response","operation":"new","result":{"type":"success"}}`)
	select { case body := <-next.queue.messages: t.Fatalf("replayed response: %s",body); default: }
	select { case body := <-old.queue.messages: t.Fatalf("response delivered to detached transport: %s",body); default: }
	select { case <-queuedRan: t.Fatal("disconnected pending operation executed"); default: }
}

func TestSideEffectExecutorRejectsUnresolvedLimits(t *testing.T) {
	e:=newEffectTestExecutor(t,1,time.Minute)
	for _,limit := range []config.ResourceLimit{{Automatic:true},{Value:0},{Value:-1}} {
		if executor,err:=newSideEffectExecutor(t.Context(),e.connections,e.logger,limit,time.Second);err==nil || executor!=nil {
			t.Fatalf("invalid capacity accepted: %+v",limit)
		}
	}
	if executor,err:=newSideEffectExecutor(t.Context(),e.connections,e.logger,config.ResourceLimit{Value:1},0);err==nil || executor!=nil {
		t.Fatal("invalid wait accepted")
	}
}

package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
)

func newEffectTestExecutor(t *testing.T,capacity int64,wait time.Duration) *sideEffectExecutor {
	t.Helper()
	connections := newOperationTestConnections(t)
	executor,err := newSideEffectExecutor(t.Context(),connections,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		config.ResourceLimit{Value:capacity},wait,newOperationTestSlots(t,1))
	if err != nil { t.Fatal(err) }
	connections.onDetached = executor.discardAttachment
	return executor
}

func effectTestWork(current *activeWebSocket,name string,run operationHandler) operationWork {
	return operationWork{name:name,class:sideEffectingOperation,identity:current.identity,attachment:current.attachment,run:run}
}

func effectTestSuccess(context.Context) protocol.Result { return protocol.Result{Type:"success"} }

func drainEffectTestExecutor(t *testing.T,e *sideEffectExecutor) {
	t.Helper()
	e.stopAdmission()
	ctx,cancel := context.WithTimeout(t.Context(),5*time.Second)
	defer cancel()
	if err := e.drain(ctx);err != nil { t.Fatal(err) }
}

func TestSideEffectExecutorFIFOAndIndependentSessions(t *testing.T) {
	e := newEffectTestExecutor(t,2,time.Minute)
	_,token := registerOperationTestSession(t,e.connections)
	a := attachOperationTestSession(t,e.connections,token)
	_,token = registerOperationTestSession(t,e.connections)
	b := attachOperationTestSession(t,e.connections,token)
	started,release := make(chan struct{}),make(chan struct{})
	order := make(chan string,3)
	first := effectTestWork(a,"first",func(ctx context.Context) protocol.Result {
		order <- "first"
		close(started)
		select { case <-release: case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})
	if !e.submit(first) { t.Fatal("first operation rejected") }
	expectOperationTestSignal(t,started)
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
	expectOperationTestResponse(t,a,`{"type":"response","operation":"overflow","result":{"type":"error","code":"operation-queue-full"}}`)
	if !e.submit(effectTestWork(b,"other",effectTestSuccess)) { t.Fatal("separate session was blocked") }
	expectOperationTestResponse(t,b,`{"type":"response","operation":"other","result":{"type":"success"}}`)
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
		expectOperationTestResponse(t,a,`{"type":"response","operation":"`+name+`","result":{"type":"success"}}`)
	}
	select { case name := <-order: t.Fatalf("unexpected execution: %s",name); default: }
}

func TestSideEffectExecutorPendingTimeout(t *testing.T) {
	e := newEffectTestExecutor(t,1,time.Second)
	_,token := registerOperationTestSession(t,e.connections)
	current := attachOperationTestSession(t,e.connections,token)
	started,release,expiredRan := make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(effectTestWork(current,"first",func(ctx context.Context) protocol.Result {
		close(started)
		select { case <-release: case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})) { t.Fatal("first rejected") }
	expectOperationTestSignal(t,started)
	if !e.submit(effectTestWork(current,"expired",func(ctx context.Context) protocol.Result {
		close(expiredRan)
		return effectTestSuccess(ctx)
	})) { t.Fatal("pending rejected") }
	// The error must arrive while first is still executing, not when it finishes.
	expectOperationTestResponse(t,current,`{"type":"response","operation":"expired","result":{"type":"error","code":"operation-queue-timeout"}}`)
	if !e.submit(effectTestWork(current,"replacement",effectTestSuccess)) {
		t.Fatal("expired work did not release its pending slot")
	}
	close(release)
	drainEffectTestExecutor(t,e)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"first","result":{"type":"success"}}`)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"replacement","result":{"type":"success"}}`)
	select { case <-expiredRan: t.Fatal("expired operation executed"); default: }
}

func TestSideEffectExecutorDisconnectAndReattach(t *testing.T) {
	e := newEffectTestExecutor(t,1,time.Minute)
	_,token := registerOperationTestSession(t,e.connections)
	old := attachOperationTestSession(t,e.connections,token)
	started,release,queuedRan,runningFinished := make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(effectTestWork(old,"running",func(ctx context.Context) protocol.Result {
		close(started)
		select { case <-release: close(runningFinished); case <-ctx.Done(): }
		return effectTestSuccess(ctx)
	})) { t.Fatal("running rejected") }
	expectOperationTestSignal(t,started)
	if !e.submit(effectTestWork(old,"discarded",func(ctx context.Context) protocol.Result {
		close(queuedRan)
		return effectTestSuccess(ctx)
	})) { t.Fatal("pending rejected") }
	e.connections.unregister(old.attachment)
	if !e.connections.registry.Detach(old.attachment,time.Minute) { t.Fatal("detach failed") }
	next := attachOperationTestSession(t,e.connections,token)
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
	expectOperationTestSignal(t,runningFinished)
	expectOperationTestResponse(t,next,`{"type":"response","operation":"new","result":{"type":"success"}}`)
	select { case body := <-next.queue.messages: t.Fatalf("replayed response: %s",body); default: }
	select { case body := <-old.queue.messages: t.Fatalf("response delivered to detached transport: %s",body); default: }
	select { case <-queuedRan: t.Fatal("disconnected pending operation executed"); default: }
}

func TestSideEffectExecutorRejectsUnresolvedLimits(t *testing.T) {
	e:=newEffectTestExecutor(t,1,time.Minute)
	for _,limit := range []config.ResourceLimit{{Automatic:true},{Value:0},{Value:-1}} {
		if executor,err:=newSideEffectExecutor(t.Context(),e.connections,e.logger,limit,time.Second,newOperationTestSlots(t,1));err==nil || executor!=nil {
			t.Fatalf("invalid capacity accepted: %+v",limit)
		}
	}
	if executor,err:=newSideEffectExecutor(t.Context(),e.connections,e.logger,config.ResourceLimit{Value:1},0,newOperationTestSlots(t,1));err==nil || executor!=nil {
		t.Fatal("invalid wait accepted")
	}
}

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

func newQueryTestExecutor(t *testing.T,capacity int64) *queryExecutor {
	t.Helper()
	connections := newOperationTestConnections(t)
	e,err := newQueryExecutor(t.Context(),connections,slog.New(slog.NewJSONHandler(io.Discard,nil)),config.ResourceLimit{Value:capacity},newOperationTestSlots(t,capacity))
	if err != nil { t.Fatal(err) }
	connections.onDetached = e.discardAttachment
	return e
}

func queryTestWork(current *activeWebSocket,name string,run operationHandler) operationWork {
	return operationWork{name:name,class:replaceableQuery,identity:current.identity,attachment:current.attachment,run:run}
}

func queryTestResult(data string) operationHandler {
	return func(context.Context) protocol.Result { return protocol.Result{Type:"success",Data:data} }
}

func drainQueryTestExecutor(t *testing.T,e *queryExecutor) {
	t.Helper()
	e.stopAdmission()
	ctx,cancel := context.WithTimeout(t.Context(),5*time.Second)
	defer cancel()
	if err := e.drain(ctx);err != nil { t.Fatal(err) }
}

func TestQueryExecutorSupersessionAndIndependence(t *testing.T) {
	e := newQueryTestExecutor(t,2)
	_,token := registerOperationTestSession(t,e.connections)
	a := attachOperationTestSession(t,e.connections,token)
	_,token = registerOperationTestSession(t,e.connections)
	b := attachOperationTestSession(t,e.connections,token)
	started,canceled,release := make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(queryTestWork(a,"list",func(ctx context.Context) protocol.Result {
		close(started)
		<-ctx.Done()
		close(canceled)
		// Simulate a read that cannot be interrupted immediately.
		select { case <-release: case <-e.ctx.Done(): }
		return protocol.Result{Type:"success",Data:"obsolete"}
	})) { t.Fatal("initial query rejected") }
	expectOperationTestSignal(t,started)

	if !e.submit(queryTestWork(a,"quota",queryTestResult("independent"))) { t.Fatal("independent operation rejected") }
	expectOperationTestResponse(t,a,`{"type":"response","operation":"quota","result":{"type":"success","data":"independent"}}`)
	if !e.submit(queryTestWork(b,"list",queryTestResult("other session"))) { t.Fatal("other session rejected") }
	expectOperationTestResponse(t,b,`{"type":"response","operation":"list","result":{"type":"success","data":"other session"}}`)
	select { case <-canceled: t.Fatal("independent operation or session canceled the query"); default: }

	if !e.submit(queryTestWork(a,"list",queryTestResult("latest"))) { t.Fatal("new query rejected") }
	expectOperationTestSignal(t,canceled)
	// The free slot permits the latest result before the old read returns.
	expectOperationTestResponse(t,a,`{"type":"response","operation":"list","result":{"type":"success","data":"latest"}}`)
	e.stopAdmission()
	if e.submit(queryTestWork(b,"after-stop",queryTestResult("late"))) { t.Fatal("accepted after shutdown") }
	ctx,cancel := context.WithCancel(t.Context())
	cancel()
	if err := e.drain(ctx);!errors.Is(err,context.Canceled) { t.Fatalf("ignored obsolete running query during drain: %v",err) }
	close(release)
	drainQueryTestExecutor(t,e)
	select { case body := <-a.queue.messages: t.Fatalf("obsolete response delivered: %s",body); default: }
}

func TestQueryExecutorRetainsOnlyLatestPending(t *testing.T) {
	e := newQueryTestExecutor(t,1)
	_,token := registerOperationTestSession(t,e.connections)
	current := attachOperationTestSession(t,e.connections,token)
	started,canceled,release,obsoleteRan := make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{},10)
	if !e.submit(queryTestWork(current,"list",func(ctx context.Context) protocol.Result {
		close(started)
		<-ctx.Done()
		close(canceled)
		select { case <-release: case <-e.ctx.Done(): }
		return protocol.Result{Type:"success",Data:"old"}
	})) { t.Fatal("initial query rejected") }
	expectOperationTestSignal(t,started)
	for i:=0;i<10;i++ {
		if !e.submit(queryTestWork(current,"list",func(context.Context) protocol.Result {
			obsoleteRan <- struct{}{}
			return protocol.Result{Type:"success",Data:"obsolete pending"}
		})) { t.Fatal("pending query rejected") }
	}
	if !e.submit(queryTestWork(current,"list",queryTestResult("latest"))) { t.Fatal("latest pending rejected") }
	if !e.submit(queryTestWork(current,"quota",queryTestResult("independent"))) { t.Fatal("independent pending rejected") }
	expectOperationTestSignal(t,canceled)
	e.slots.mu.Lock()
	state:=e.sessions[current.identity.ID]
	running,pending:=state.running,len(state.pending)
	e.slots.mu.Unlock()
	if running!=1 || pending!=2 { t.Fatalf("retained running=%d pending=%d; want one running and two distinct pending",running,pending) }
	e.stopAdmission()
	close(release)
	drainQueryTestExecutor(t,e)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"list","result":{"type":"success","data":"latest"}}`)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"quota","result":{"type":"success","data":"independent"}}`)
	select { case <-obsoleteRan: t.Fatal("superseded pending query executed"); default: }
	select { case body:=<-current.queue.messages: t.Fatalf("obsolete response: %s",body); default: }
}

func TestQueryExecutorDisconnect(t *testing.T) {
	e := newQueryTestExecutor(t,1)
	_,token := registerOperationTestSession(t,e.connections)
	old := attachOperationTestSession(t,e.connections,token)
	started,canceled,release,discardedRan := make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{})
	if !e.submit(queryTestWork(old,"list",func(ctx context.Context) protocol.Result {
		close(started)
		<-ctx.Done()
		close(canceled)
		select { case <-release: case <-e.ctx.Done(): }
		return protocol.Result{Type:"success",Data:"old"}
	})) { t.Fatal("initial query rejected") }
	expectOperationTestSignal(t,started)
	if !e.submit(queryTestWork(old,"quota",func(context.Context) protocol.Result {
		close(discardedRan)
		return protocol.Result{Type:"success"}
	})) { t.Fatal("pending query rejected") }
	e.connections.unregister(old.attachment)
	expectOperationTestSignal(t,canceled)
	if !e.connections.registry.Detach(old.attachment,time.Minute) { t.Fatal("detach failed") }
	next := attachOperationTestSession(t,e.connections,token)
	if e.submit(queryTestWork(old,"list",queryTestResult("stale"))) { t.Fatal("stale query accepted") }
	if !e.submit(queryTestWork(next,"list",queryTestResult("new attachment"))) { t.Fatal("new attachment rejected") }
	e.discardAttachment(old.attachment)
	close(release)
	drainQueryTestExecutor(t,e)
	expectOperationTestResponse(t,next,`{"type":"response","operation":"list","result":{"type":"success","data":"new attachment"}}`)
	select { case body:=<-next.queue.messages: t.Fatalf("old response replayed: %s",body); default: }
	select { case body:=<-old.queue.messages: t.Fatalf("response sent to old transport: %s",body); default: }
	select { case <-discardedRan: t.Fatal("disconnected query executed"); default: }
}

type blockedQueryEncoding struct {
	started,release chan struct{}
}

func (b blockedQueryEncoding) MarshalJSON() ([]byte,error) {
	close(b.started)
	<-b.release
	return nil,errors.New("obsolete encoding failure")
}

func TestQueryExecutorSupersedesDuringResponseEncoding(t *testing.T) {
	e:=newQueryTestExecutor(t,2)
	_,token:=registerOperationTestSession(t,e.connections)
	current:=attachOperationTestSession(t,e.connections,token)
	data:=blockedQueryEncoding{started:make(chan struct{}),release:make(chan struct{})}
	defer func(){
		select { case <-data.release: default: close(data.release) }
	}()
	if !e.submit(queryTestWork(current,"list",func(context.Context)protocol.Result{
		return protocol.Result{Type:"success",Data:data}
	})) { t.Fatal("initial query rejected") }
	expectOperationTestSignal(t,data.started)
	if !e.submit(queryTestWork(current,"list",queryTestResult("latest"))) { t.Fatal("replacement rejected") }
	expectOperationTestResponse(t,current,`{"type":"response","operation":"list","result":{"type":"success","data":"latest"}}`)
	close(data.release)
	drainQueryTestExecutor(t,e)
	if current.queue.closeStatus()!=0 { t.Fatal("obsolete response encoding failure closed transport") }
	select { case body:=<-current.queue.messages: t.Fatalf("obsolete response delivered: %s",body); default: }
}

func TestQueryExecutorRejectsUnresolvedLimits(t *testing.T) {
	e:=newQueryTestExecutor(t,1)
	for _,limit:=range []config.ResourceLimit{{Automatic:true},{Value:0},{Value:-1}} {
		if executor,err:=newQueryExecutor(t.Context(),e.connections,e.logger,limit,newOperationTestSlots(t,1));err==nil || executor!=nil {
			t.Fatalf("invalid capacity accepted: %+v",limit)
		}
	}
}

func mixedTestWork(current *activeWebSocket,name string,run mixedOperationHandler) operationWork {
	return operationWork{name:name,class:mixedReadWriteOperation,identity:current.identity,attachment:current.attachment,runMixed:run}
}

func TestMixedOperationDoesNotStartObsoleteEffect(t *testing.T) {
	e:=newQueryTestExecutor(t,1)
	_,token:=registerOperationTestSession(t,e.connections)
	current:=attachOperationTestSession(t,e.connections,token)
	started,release,obsoleteEffect:=make(chan struct{}),make(chan struct{}),make(chan struct{})
	admitted:=make(chan bool,1)
	if !e.submit(mixedTestWork(current,"mixed",func(display context.Context,effect runSideEffect)protocol.Result{
		close(started)
		<-display.Done()
		select { case <-release: case <-e.ctx.Done(): }
		admitted<-effect(func(context.Context){close(obsoleteEffect)})
		return protocol.Result{Type:"success",Data:"obsolete"}
	})) {t.Fatal("initial mixed query rejected")}
	expectOperationTestSignal(t,started)
	discarded:=make(chan struct{})
	if !e.submit(mixedTestWork(current,"mixed",func(context.Context,runSideEffect)protocol.Result{
		close(discarded)
		return protocol.Result{Type:"success",Data:"discarded pending"}
	})) {t.Fatal("pending mixed query rejected")}
	latestEffect:=make(chan struct{})
	if !e.submit(mixedTestWork(current,"mixed",func(_ context.Context,effect runSideEffect)protocol.Result{
		if !effect(func(context.Context){close(latestEffect)}) {return protocol.Result{Type:"error"}}
		return protocol.Result{Type:"success",Data:"latest"}
	})) {t.Fatal("replacement mixed query rejected")}
	close(release)
	drainQueryTestExecutor(t,e)
	select {case got:=<-admitted: if got {t.Fatal("obsolete read admitted a new side effect")};default:t.Fatal("old handler did not finish")}
	select {case <-obsoleteEffect:t.Fatal("obsolete side effect executed");default:}
	select {case <-discarded:t.Fatal("superseded pending mixed work executed");default:}
	expectOperationTestSignal(t,latestEffect)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"mixed","result":{"type":"success","data":"latest"}}`)
	select {case body:=<-current.queue.messages:t.Fatalf("obsolete mixed result: %s",body);default:}
}

func TestMixedOperationPreservesAdmittedEffect(t *testing.T) {
	for _,disconnect:=range []bool{false,true} {
		name:="supersession"
		if disconnect {name="disconnect"}
		t.Run(name,func(t *testing.T){
			e:=newQueryTestExecutor(t,2)
			_,token:=registerOperationTestSession(t,e.connections)
			old:=attachOperationTestSession(t,e.connections,token)
			started,displayCanceled,release:=make(chan struct{}),make(chan struct{}),make(chan struct{})
			synchronized:=make(chan bool,1)
			secondAdmitted:=make(chan bool,1)
			if !e.submit(mixedTestWork(old,"mixed",func(display context.Context,effect runSideEffect)protocol.Result{
				if !effect(func(effectCtx context.Context){
					close(started)
					<-display.Done()
					close(displayCanceled)
					// An admitted effect must finish with its own lifetime,
					// including required synchronization/error handling.
					select {
					case <-release: synchronized<-effectCtx.Err()==nil
					case <-effectCtx.Done(): synchronized<-false
					}
				}) {return protocol.Result{Type:"error"}}
				secondAdmitted<-effect(func(context.Context){})
				return protocol.Result{Type:"success",Data:"old display"}
			})) {t.Fatal("initial mixed query rejected")}
			expectOperationTestSignal(t,started)
			current:=old
			if disconnect {
				e.connections.unregister(old.attachment)
				if !e.connections.registry.Detach(old.attachment,time.Minute) {t.Fatal("detach failed")}
				current=attachOperationTestSession(t,e.connections,token)
			}
			if !e.submit(mixedTestWork(current,"mixed",func(context.Context,runSideEffect)protocol.Result{
				return protocol.Result{Type:"success",Data:"new display"}
			})) {t.Fatal("replacement mixed query rejected")}
			expectOperationTestSignal(t,displayCanceled)
			expectOperationTestResponse(t,current,`{"type":"response","operation":"mixed","result":{"type":"success","data":"new display"}}`)
			e.stopAdmission()
			ctx,cancel:=context.WithCancel(t.Context())
			cancel()
			if err:=e.drain(ctx);!errors.Is(err,context.Canceled) {t.Fatalf("drain ignored admitted effect: %v",err)}
			close(release)
			drainQueryTestExecutor(t,e)
			select {case ok:=<-synchronized:if !ok {t.Fatal("display cancellation interrupted admitted effect")};default:t.Fatal("effect did not synchronize")}
			select {case allowed:=<-secondAdmitted:if allowed {t.Fatal("obsolete work initiated another effect")};default:t.Fatal("handler did not finish")}
			select {case body:=<-old.queue.messages:t.Fatalf("obsolete display response: %s",body);default:}
			if disconnect {
				select {case body:=<-current.queue.messages:t.Fatalf("old response replayed: %s",body);default:}
			}
		})
	}
}

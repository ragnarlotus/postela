package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func newSharedIMAPTestExecutors(t *testing.T,capacity,pending int64,wait time.Duration) (*queryExecutor,*sideEffectExecutor) {
	t.Helper()
	connections:=newOperationTestConnections(t)
	logger:=slog.New(slog.NewJSONHandler(io.Discard,nil))
	slots:=newOperationTestSlots(t,capacity)
	queries,err:=newQueryExecutor(t.Context(),connections,logger,config.ResourceLimit{Value:1},slots)
	if err!=nil {t.Fatal(err)}
	effects,err:=newSideEffectExecutor(t.Context(),connections,logger,config.ResourceLimit{Value:pending},wait,slots)
	if err!=nil {t.Fatal(err)}
	connections.onDetached=func(attachment session.Connection){
		queries.discardAttachment(attachment)
		effects.discardAttachment(attachment)
	}
	return queries,effects
}

func TestSharedIMAPSlotsAcrossOperationClasses(t *testing.T) {
	queries,effects:=newSharedIMAPTestExecutors(t,1,2,time.Minute)
	_,token:=registerOperationTestSession(t,queries.connections)
	a:=attachOperationTestSession(t,queries.connections,token)
	_,token=registerOperationTestSession(t,queries.connections)
	b:=attachOperationTestSession(t,queries.connections,token)
	effectStarted,effectRelease:=make(chan struct{}),make(chan struct{})
	first:=effectTestWork(a,"effect",func(ctx context.Context)protocol.Result{
		close(effectStarted)
		select {case <-effectRelease:case <-ctx.Done():}
		return effectTestSuccess(ctx)
	})
	first.usesIMAP=true
	if !effects.submit(first) {t.Fatal("initial effect rejected")}
	expectOperationTestSignal(t,effectStarted)

	obsoleteRan:=make(chan struct{})
	old:=queryTestWork(a,"list",func(ctx context.Context)protocol.Result{
		close(obsoleteRan)
		return effectTestSuccess(ctx)
	})
	old.usesIMAP=true
	if !queries.submit(old) {t.Fatal("initial pending query rejected")}
	queryStarted,queryRelease:=make(chan struct{}),make(chan struct{})
	latest:=queryTestWork(a,"list",func(ctx context.Context)protocol.Result{
		close(queryStarted)
		select{case <-queryRelease:case <-ctx.Done():}
		return protocol.Result{Type:"success",Data:"latest"}
	})
	latest.usesIMAP=true
	if !queries.submit(latest) {t.Fatal("replacement pending query rejected")}
	// Local queries are not held behind an exhausted IMAP budget.
	if !queries.submit(queryTestWork(a,"local",queryTestResult("local"))) {t.Fatal("local query rejected")}
	expectOperationTestResponse(t,a,`{"type":"response","operation":"local","result":{"type":"success","data":"local"}}`)
	// Same account, distinct session: its own IMAP reservation is available.
	other:=queryTestWork(b,"other",queryTestResult("other session"))
	other.usesIMAP=true
	if !queries.submit(other) {t.Fatal("other session rejected")}
	expectOperationTestResponse(t,b,`{"type":"response","operation":"other","result":{"type":"success","data":"other session"}}`)
	select {case <-queryStarted:t.Fatal("query started while effect owned the only slot");default:}
	select {case <-obsoleteRan:t.Fatal("obsolete query executed");default:}
	close(effectRelease)
	expectOperationTestSignal(t,queryStarted)
	expectOperationTestResponse(t,a,`{"type":"response","operation":"effect","result":{"type":"success"}}`)

	nextStarted:=make(chan struct{})
	next:=effectTestWork(a,"next",func(ctx context.Context)protocol.Result{
		close(nextStarted)
		return effectTestSuccess(ctx)
	})
	next.usesIMAP=true
	if !effects.submit(next) {t.Fatal("second effect rejected")}
	select {case <-nextStarted:t.Fatal("effect started while query owned the only slot");default:}
	close(queryRelease)
	queries.stopAdmission()
	effects.stopAdmission()
	drainQueryTestExecutor(t,queries)
	drainEffectTestExecutor(t,effects)
	expectOperationTestSignal(t,nextStarted)
	expectOperationTestResponse(t,a,`{"type":"response","operation":"list","result":{"type":"success","data":"latest"}}`)
	expectOperationTestResponse(t,a,`{"type":"response","operation":"next","result":{"type":"success"}}`)
	select {case <-obsoleteRan:t.Fatal("obsolete query executed after resource release");default:}
	queries.slots.mu.Lock()
	remaining:=len(queries.slots.sessions)
	queries.slots.mu.Unlock()
	if remaining!=0 {t.Fatal("IMAP reservations retained after drain")}
}

func TestIMAPResourceWaitCountsTowardQueueCapacityAndDeadline(t *testing.T) {
	queries,effects:=newSharedIMAPTestExecutors(t,1,1,time.Second)
	_,token:=registerOperationTestSession(t,queries.connections)
	current:=attachOperationTestSession(t,queries.connections,token)
	started,release,expiredRan:=make(chan struct{}),make(chan struct{}),make(chan struct{})
	hold:=queryTestWork(current,"hold",func(ctx context.Context)protocol.Result{
		close(started)
		select {case <-release:case <-ctx.Done():}
		return protocol.Result{Type:"success"}
	})
	hold.usesIMAP=true
	if !queries.submit(hold) {t.Fatal("initial query rejected")}
	expectOperationTestSignal(t,started)
	expired:=effectTestWork(current,"expired",func(ctx context.Context)protocol.Result{
		close(expiredRan)
		return effectTestSuccess(ctx)
	})
	expired.usesIMAP=true
	if !effects.submit(expired) {t.Fatal("first pending effect rejected")}
	// Even a local side effect cannot overtake the resource-blocked FIFO head.
	if effects.submit(effectTestWork(current,"overflow",effectTestSuccess)) {t.Fatal("resource wait did not occupy pending capacity")}
	expectOperationTestResponse(t,current,`{"type":"response","operation":"overflow","result":{"type":"error","code":"operation-queue-full"}}`)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"expired","result":{"type":"error","code":"operation-queue-timeout"}}`)
	replacement:=effectTestWork(current,"replacement",effectTestSuccess)
	replacement.usesIMAP=true
	if !effects.submit(replacement) {t.Fatal("expired effect did not release pending capacity")}
	close(release)
	queries.stopAdmission()
	effects.stopAdmission()
	drainQueryTestExecutor(t,queries)
	drainEffectTestExecutor(t,effects)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"hold","result":{"type":"success"}}`)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"replacement","result":{"type":"success"}}`)
	select {case <-expiredRan:t.Fatal("expired effect executed after resource release");default:}
}

func TestObsoleteIMAPQueryRetainsReservationUntilReturn(t *testing.T) {
	queries,effects:=newSharedIMAPTestExecutors(t,1,1,time.Minute)
	_,token:=registerOperationTestSession(t,queries.connections)
	current:=attachOperationTestSession(t,queries.connections,token)
	started,canceled,release:=make(chan struct{}),make(chan struct{}),make(chan struct{})
	old:=queryTestWork(current,"list",func(ctx context.Context)protocol.Result{
		close(started)
		<-ctx.Done()
		close(canceled)
		select {case <-release:case <-queries.ctx.Done():}
		return protocol.Result{Type:"success",Data:"old"}
	})
	old.usesIMAP=true
	if !queries.submit(old) {t.Fatal("initial query rejected")}
	expectOperationTestSignal(t,started)
	latestStarted,effectStarted:=make(chan struct{}),make(chan struct{})
	latest:=queryTestWork(current,"list",func(context.Context)protocol.Result{
		close(latestStarted)
		return protocol.Result{Type:"success",Data:"latest"}
	})
	latest.usesIMAP=true
	if !queries.submit(latest) {t.Fatal("replacement rejected")}
	expectOperationTestSignal(t,canceled)
	effect:=effectTestWork(current,"effect",func(ctx context.Context)protocol.Result{
		close(effectStarted)
		return effectTestSuccess(ctx)
	})
	effect.usesIMAP=true
	if !effects.submit(effect) {t.Fatal("effect rejected")}
	select {case <-latestStarted:t.Fatal("cancellation released an occupied IMAP reservation");default:}
	select {case <-effectStarted:t.Fatal("effect started before obsolete query returned");default:}
	close(release)
	queries.stopAdmission()
	effects.stopAdmission()
	drainQueryTestExecutor(t,queries)
	drainEffectTestExecutor(t,effects)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"list","result":{"type":"success","data":"latest"}}`)
	expectOperationTestResponse(t,current,`{"type":"response","operation":"effect","result":{"type":"success"}}`)
	select {case body:=<-current.queue.messages:t.Fatalf("obsolete response delivered: %s",body);default:}
}

func TestIMAPOperationSlotsRejectUnresolvedLimit(t *testing.T) {
	for _,limit:=range []config.ResourceLimit{{Automatic:true},{Value:0},{Value:-1}} {
		if slots,err:=newIMAPOperationSlots(limit);err==nil || slots!=nil {t.Fatalf("invalid IMAP capacity accepted: %+v",limit)}
	}
}

func TestIMAPResourceWaitDoesNotSurviveDisconnect(t *testing.T) {
	queries,effects:=newSharedIMAPTestExecutors(t,1,1,time.Minute)
	_,token:=registerOperationTestSession(t,queries.connections)
	old:=attachOperationTestSession(t,queries.connections,token)
	started,canceled,release,discardedRan:=make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{})
	hold:=queryTestWork(old,"list",func(ctx context.Context)protocol.Result{
		close(started)
		<-ctx.Done()
		close(canceled)
		select {case <-release:case <-queries.ctx.Done():}
		return protocol.Result{Type:"success",Data:"old"}
	})
	hold.usesIMAP=true
	if !queries.submit(hold) {t.Fatal("initial query rejected")}
	expectOperationTestSignal(t,started)
	discarded:=effectTestWork(old,"discarded",func(ctx context.Context)protocol.Result{
		close(discardedRan)
		return effectTestSuccess(ctx)
	})
	discarded.usesIMAP=true
	if !effects.submit(discarded) {t.Fatal("pending effect rejected")}
	queries.connections.unregister(old.attachment)
	expectOperationTestSignal(t,canceled)
	if !queries.connections.registry.Detach(old.attachment,time.Minute) {t.Fatal("detach failed")}
	next:=attachOperationTestSession(t,queries.connections,token)
	newEffect:=effectTestWork(next,"new",effectTestSuccess)
	newEffect.usesIMAP=true
	if !effects.submit(newEffect) {t.Fatal("disconnected work retained pending capacity")}
	close(release)
	queries.stopAdmission()
	effects.stopAdmission()
	drainQueryTestExecutor(t,queries)
	drainEffectTestExecutor(t,effects)
	expectOperationTestResponse(t,next,`{"type":"response","operation":"new","result":{"type":"success"}}`)
	select {case <-discardedRan:t.Fatal("disconnected effect executed");default:}
	select {case body:=<-old.queue.messages:t.Fatalf("response sent to old attachment: %s",body);default:}
	select {case body:=<-next.queue.messages:t.Fatalf("obsolete response replayed: %s",body);default:}
}

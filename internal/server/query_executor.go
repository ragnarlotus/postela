package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// queryExecutor retains at most one relevant display/query result per
// operation name in each authenticated session. Superseded running work
// still occupies a slot until it returns, including any started mixed
// operation effect. Declared IMAP queries additionally reserve a shared
// on-demand connection slot before promotion. Independent local query
// work has its own existing execution bound and does not occupy IMAP slots.
type queryExecutor struct {
	ctx context.Context
	connections *websocketConnections
	logger *slog.Logger
	localCapacity int

	slots *imapOperationSlots
	sessions map[session.ID]*querySession
	stopped bool
	drained chan struct{}
}

type querySession struct {
	latest map[string]*queryExecution
	pending []*queryExecution
	running int
	localRunning int
}

type queryExecution struct {
	work operationWork
	// Non-nil only after promotion into a running slot.
	cancel context.CancelFunc
}

func newQueryExecutor(ctx context.Context,connections *websocketConnections,logger *slog.Logger,
	limit config.ResourceLimit,slots *imapOperationSlots) (*queryExecutor,error) {
	if ctx == nil || connections == nil || logger == nil || slots == nil || limit.Automatic ||
		limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) {
		return nil,fmt.Errorf("invalid query executor dependencies or limits")
	}
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.queries!=nil {return nil,fmt.Errorf("query executor already configured")}
	e:=&queryExecutor{
		ctx:ctx,connections:connections,logger:logger,localCapacity:int(limit.Value),slots:slots,
		sessions:make(map[session.ID]*querySession),drained:make(chan struct{}),
	}
	slots.queries=e
	return e,nil
}

// submit replaces only earlier accepted queries of the same name and
// session. An obsolete running query requests cancellation immediately;
// its successor can use any otherwise free execution slot. Pending queries
// do not create goroutines waiting for resources.
func (e *queryExecutor) submit(work operationWork) bool {
	validRead := work.class == replaceableQuery && work.run != nil && work.runMixed == nil
	validMixed := work.class == mixedReadWriteOperation && work.runMixed != nil && work.run == nil
	if (!validRead && !validMixed) || work.identity.ID != work.attachment.SessionID {
		e.logger.Error("invalid query work","subsystem","operations","operation",work.name)
		e.connections.failAttachment(work.attachment)
		return false
	}
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	if e.stopped || e.ctx.Err() != nil || !e.connections.acceptsOperation(work.attachment) {
		return false
	}
	id := work.identity.ID
	state := e.sessions[id]
	if state == nil {
		state = &querySession{latest:make(map[string]*queryExecution)}
		e.sessions[id] = state
	}
	if previous := state.latest[work.name]; previous != nil {
		if previous.cancel != nil {
			previous.cancel()
		} else {
			state.pending = slices.DeleteFunc(state.pending,func(item *queryExecution)bool{return item==previous})
		}
	}
	item := &queryExecution{work:work}
	state.latest[work.name] = item
	state.pending = append(state.pending,item)
	e.startLocked(id,state)
	return true
}

// startLocked promotes retained queries only when an execution slot is
// available. It never waits on the handler or transport.
func (e *queryExecutor) startLocked(id session.ID,state *querySession) {
	for index:=0;index<len(state.pending); {
		item := state.pending[index]
		if e.ctx.Err() != nil || !e.connections.acceptsOperation(item.work.attachment) {
			state.pending = slices.Delete(state.pending,index,index+1)
			delete(state.latest,item.work.name)
			continue
		}
		if item.work.usesIMAP {
			if !e.slots.tryAcquireLocked(id) {
				index++
				continue
			}
		} else {
			if state.localRunning>=e.localCapacity {
				index++
				continue
			}
			state.localRunning++
		}
		state.pending = slices.Delete(state.pending,index,index+1)
		ctx,cancel := context.WithCancel(e.ctx)
		item.cancel = cancel
		state.running++
		go e.execute(ctx,id,state,item)
	}
	if state.running == 0 && len(state.pending) == 0 {
		delete(e.sessions,id)
		e.checkDrainedLocked()
	}
}

func (e *queryExecutor) execute(ctx context.Context,id session.ID,state *querySession,item *queryExecution) {
	work := item.work
	var body []byte
	var encodingErr error
	completed := false
	if ctx.Err() == nil && e.connections.acceptsOperation(work.attachment) {
		var result protocol.Result
		executionCtx,finishIMAP := work.executionContext(ctx,e.connections.registry)
		if work.class == mixedReadWriteOperation {
			result = work.runMixed(executionCtx,func(effect func(context.Context)) bool {
				return e.runEffect(executionCtx,state,item,effect)
			})
		} else {
			result = work.run(executionCtx)
		}
		finishIMAP()
		if ctx.Err() == nil {
			// Potentially large response encoding does not hold a scheduler
			// lock. Relevance must be checked again after encoding.
			body,encodingErr = json.Marshal(protocol.NewResponse(work.name,result))
			completed = true
		}
	}

	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	if state.latest[work.name] == item {
		// Check and enqueue under the same lock as supersession. Once the
		// response enters the outbound queue it is no longer unfinished work.
		if completed && ctx.Err() == nil && e.connections.acceptsOperation(work.attachment) {
			e.connections.sendEncodedOperationResponse(work.attachment,work.name,body,encodingErr,e.logger)
		}
		delete(state.latest,work.name)
	}
	item.cancel()
	state.running--
	if work.usesIMAP {
		e.slots.releaseLocked(id)
	} else {
		state.localRunning--
		e.startLocked(id,state)
	}
}

// runEffect is the mixed handler's explicit side-effect admission boundary.
// A supersession or disconnect that wins this check prevents a new effect
// from starting. Once admitted, the effect runs synchronously with the
// service context, including any synchronization or safe outcome handling.
// No handler or IMAP command runs while the scheduler lock is held.
func (e *queryExecutor) runEffect(ctx context.Context,state *querySession,item *queryExecution,effect func(context.Context)) bool {
	if effect == nil { return false }
	e.slots.mu.Lock()
	allowed := state.latest[item.work.name] == item && ctx.Err() == nil &&
		e.connections.acceptsOperation(item.work.attachment)
	e.slots.mu.Unlock()
	if !allowed { return false }
	effect(imapEffectContext(ctx,e.ctx))
	return true
}

// discardAttachment cancels only the departing generation's display work.
// Obsolete running queries have already had cancellation requested; an
// admitted mixed side effect has its independent service context and still
// occupies its slot until completion. A later attachment cannot receive old
// results or be canceled by the old callback.
func (e *queryExecutor) discardAttachment(attachment session.Connection) {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	state := e.sessions[attachment.SessionID]
	if state == nil { return }
	for name,item := range state.latest {
		if item.work.attachment != attachment { continue }
		if item.cancel != nil { item.cancel() }
		delete(state.latest,name)
	}
	state.pending = slices.DeleteFunc(state.pending,func(item *queryExecution)bool{return item.work.attachment==attachment})
	e.startLocked(attachment.SessionID,state)
}

func (e *queryExecutor) checkDrainedLocked() {
	if e.stopped && len(e.sessions) == 0 {
		select {
		case <-e.drained:
		default: close(e.drained)
		}
	}
}

func (e *queryExecutor) stopAdmission() {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	e.stopped = true
	e.checkDrainedLocked()
}

func (e *queryExecutor) drain(ctx context.Context) error {
	if ctx == nil { return fmt.Errorf("query drain requires a context") }
	select {
	case <-e.drained: return nil
	default:
	}
	select {
	case <-e.drained: return nil
	case <-ctx.Done(): return ctx.Err()
	}
}

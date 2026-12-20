package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sync"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// queryExecutor retains at most one relevant display/query result per
// operation name in each authenticated session. Superseded running work
// still occupies a slot until it returns, including any started mixed
// operation effect. The shared on-demand IMAP limit is separate.
type queryExecutor struct {
	ctx context.Context
	connections *websocketConnections
	logger *slog.Logger
	capacity int

	mu sync.Mutex
	sessions map[session.ID]*querySession
	stopped bool
	drained chan struct{}
}

type querySession struct {
	latest map[string]*queryExecution
	pending []*queryExecution
	running int
}

type queryExecution struct {
	work operationWork
	// Non-nil only after promotion into a running slot.
	cancel context.CancelFunc
}

func newQueryExecutor(ctx context.Context,connections *websocketConnections,logger *slog.Logger,
	limit config.ResourceLimit) (*queryExecutor,error) {
	if ctx == nil || connections == nil || logger == nil || limit.Automatic ||
		limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) {
		return nil,fmt.Errorf("invalid query executor dependencies or limits")
	}
	return &queryExecutor{
		ctx:ctx,connections:connections,logger:logger,capacity:int(limit.Value),
		sessions:make(map[session.ID]*querySession),drained:make(chan struct{}),
	},nil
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
	e.mu.Lock()
	defer e.mu.Unlock()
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
	for state.running < e.capacity && len(state.pending) > 0 {
		item := state.pending[0]
		state.pending = slices.Delete(state.pending,0,1)
		if e.ctx.Err() != nil || !e.connections.acceptsOperation(item.work.attachment) {
			delete(state.latest,item.work.name)
			continue
		}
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
		if work.class == mixedReadWriteOperation {
			result = work.runMixed(ctx,func(effect func(context.Context)) bool {
				return e.runEffect(ctx,state,item,effect)
			})
		} else {
			result = work.run(ctx)
		}
		if ctx.Err() == nil {
			// Potentially large response encoding does not hold a scheduler
			// lock. Relevance must be checked again after encoding.
			body,encodingErr = json.Marshal(protocol.NewResponse(work.name,result))
			completed = true
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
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
	e.startLocked(id,state)
}

// runEffect is the mixed handler's explicit side-effect admission boundary.
// A supersession or disconnect that wins this check prevents a new effect
// from starting. Once admitted, the effect runs synchronously with the
// service context, including any synchronization or safe outcome handling.
// No handler or IMAP command runs while the scheduler lock is held.
func (e *queryExecutor) runEffect(ctx context.Context,state *querySession,item *queryExecution,effect func(context.Context)) bool {
	if effect == nil { return false }
	e.mu.Lock()
	allowed := state.latest[item.work.name] == item && ctx.Err() == nil &&
		e.connections.acceptsOperation(item.work.attachment)
	e.mu.Unlock()
	if !allowed { return false }
	effect(e.ctx)
	return true
}

// discardAttachment cancels only the departing generation's display work.
// Obsolete running queries have already had cancellation requested; an
// admitted mixed side effect has its independent service context and still
// occupies its slot until completion. A later attachment cannot receive old
// results or be canceled by the old callback.
func (e *queryExecutor) discardAttachment(attachment session.Connection) {
	e.mu.Lock()
	defer e.mu.Unlock()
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
	e.mu.Lock()
	defer e.mu.Unlock()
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

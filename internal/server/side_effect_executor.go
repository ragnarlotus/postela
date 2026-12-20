package server

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// sideEffectExecutor serializes accepted side effects per authenticated
// session. Different sessions can execute concurrently; the shared lock
// protects only admission, ownership and queue transitions, not handlers.
type sideEffectExecutor struct {
	ctx context.Context
	connections *websocketConnections
	logger *slog.Logger
	capacity int
	wait time.Duration

	mu sync.Mutex
	sessions map[session.ID]*sideEffectSession
	stopped bool
	outstanding int
	drained chan struct{}
}

type sideEffectSession struct {
	current *queuedEffect
	pending []*queuedEffect
}

type queuedEffect struct {
	work operationWork
	deadline time.Time
	timer *time.Timer
}

// The assembly owner supplies a resolved positive capacity, the configured
// wait duration, and a service lifetime context independent of WebSockets.
func newSideEffectExecutor(ctx context.Context, connections *websocketConnections, logger *slog.Logger,
	limit config.ResourceLimit, wait time.Duration) (*sideEffectExecutor,error) {
	if ctx == nil || connections == nil || logger == nil || limit.Automatic ||
		limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) || wait <= 0 {
		return nil,fmt.Errorf("invalid side-effect executor dependencies or limits")
	}
	return &sideEffectExecutor{
		ctx:ctx,connections:connections,logger:logger,capacity:int(limit.Value),wait:wait,
		sessions:make(map[session.ID]*sideEffectSession),drained:make(chan struct{}),
	},nil
}

// submit never waits for a preceding handler. The worker's current slot is
// independent of the pending limit. Validate the attachment again at actual
// execution admission, not merely when the dispatcher prepared its handler.
func (e *sideEffectExecutor) submit(work operationWork) bool {
	if work.class != sideEffectingOperation || work.run == nil || work.runMixed != nil || work.identity.ID != work.attachment.SessionID {
		e.logger.Error("invalid side-effect work","subsystem","operations","operation",work.name)
		e.connections.failAttachment(work.attachment)
		return false
	}

	e.mu.Lock()
	if e.stopped || e.ctx.Err() != nil || !e.connections.acceptsOperation(work.attachment) {
		e.mu.Unlock()
		return false
	}
	item := &queuedEffect{work:work,deadline:time.Now().Add(e.wait)}
	id := work.identity.ID
	state := e.sessions[id]
	if state == nil {
		state = &sideEffectSession{current:item}
		e.sessions[id] = state
		e.outstanding++
		e.mu.Unlock()
		go e.execute(id,state)
		return true
	}
	if len(state.pending) >= e.capacity {
		e.mu.Unlock()
		e.reject(work,"operation-queue-full")
		return false
	}
	state.pending = append(state.pending,item)
	e.outstanding++
	// Expiration is independent of the preceding operation's duration.
	item.timer = time.AfterFunc(time.Until(item.deadline),func(){e.expire(id,state,item)})
	e.mu.Unlock()
	return true
}

// execute owns exactly one current slot per session and advances it in FIFO
// order. Pending timers cannot remove a promoted item; the deadline is
// checked again before invoking the handler. A started side effect is not
// canceled when its WebSocket disconnects or when the wait deadline passes.
func (e *sideEffectExecutor) execute(id session.ID,state *sideEffectSession) {
	for {
		e.mu.Lock()
		item := state.current
		// The successful active/deadline check is the execution admission
		// boundary. A subsequent disconnect never cancels admitted work.
		active := e.ctx.Err() == nil && e.connections.acceptsOperation(item.work.attachment)
		expired := !time.Now().Before(item.deadline)
		e.mu.Unlock()

		if active {
			if expired {
				e.reject(item.work,"operation-queue-timeout")
			} else {
				result := item.work.run(e.ctx)
				e.connections.sendOperationResponse(item.work.attachment,
					protocol.NewResponse(item.work.name,result),e.logger)
			}
		}

		e.mu.Lock()
		e.completedLocked()
		if len(state.pending) == 0 {
			delete(e.sessions,id)
			e.mu.Unlock()
			return
		}
		state.current = state.pending[0]
		state.pending = slices.Delete(state.pending,0,1)
		state.current.timer.Stop()
		state.current.timer = nil
		e.mu.Unlock()
	}
}

// expire removes only an item that is still pending. If promotion or
// disconnection already removed it, the timer callback does nothing.
// The outstanding count includes the error response handoff.
func (e *sideEffectExecutor) expire(id session.ID,state *sideEffectSession,item *queuedEffect) {
	e.mu.Lock()
	if e.sessions[id] != state {
		e.mu.Unlock()
		return
	}
	index := slices.Index(state.pending,item)
	if index < 0 {
		e.mu.Unlock()
		return
	}
	state.pending = slices.Delete(state.pending,index,index+1)
	e.mu.Unlock()

	if e.connections.acceptsOperation(item.work.attachment) {
		e.reject(item.work,"operation-queue-timeout")
	}
	e.mu.Lock()
	e.completedLocked()
	e.mu.Unlock()
}

// discardAttachment is the transport's exact-generation detach callback.
// It removes pending work immediately without touching the current handler.
// If the current slot has not started yet, execute's active check drops it.
func (e *sideEffectExecutor) discardAttachment(attachment session.Connection) {
	e.mu.Lock()
	defer e.mu.Unlock()
	state := e.sessions[attachment.SessionID]
	if state == nil { return }
	state.pending = slices.DeleteFunc(state.pending,func(item *queuedEffect) bool {
		if item.work.attachment != attachment { return false }
		item.timer.Stop()
		e.completedLocked()
		return true
	})
}

func (e *sideEffectExecutor) reject(work operationWork,code string) {
	e.logger.Warn("side-effect operation rejected","subsystem","operations","operation",work.name,
		"account_id",work.identity.AccountID,"code",code)
	e.connections.sendOperationResponse(work.attachment,protocol.ErrorResponse(work.name,code),e.logger)
}

// completedLocked must be called once per accepted item, after response
// handoff or discard. No response FIFO beyond the transport queue is added.
func (e *sideEffectExecutor) completedLocked() {
	e.outstanding--
	e.checkDrainedLocked()
}

func (e *sideEffectExecutor) checkDrainedLocked() {
	if e.stopped && e.outstanding == 0 {
		select {
		case <-e.drained:
		default: close(e.drained)
		}
	}
}

func (e *sideEffectExecutor) stopAdmission() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopped = true
	e.checkDrainedLocked()
}

func (e *sideEffectExecutor) drain(ctx context.Context) error {
	if ctx == nil { return fmt.Errorf("operation drain requires a context") }
	select {
	case <-e.drained: return nil
	default:
	}
	select {
	case <-e.drained: return nil
	case <-ctx.Done(): return ctx.Err()
	}
}

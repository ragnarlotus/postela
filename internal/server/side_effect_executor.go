package server

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// sideEffectExecutor serializes accepted side effects per authenticated
// session. Different sessions can execute concurrently. A work item is
// pending until it owns both the FIFO execution slot and any required IMAP
// reservation; the configured capacity and wait budget cover that interval.
type sideEffectExecutor struct {
	ctx context.Context
	connections *websocketConnections
	logger *slog.Logger
	capacity int
	wait time.Duration
	slots *imapOperationSlots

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
// wait duration, a shared IMAP gate and a service lifetime context independent
// of WebSockets.
func newSideEffectExecutor(ctx context.Context, connections *websocketConnections, logger *slog.Logger,
	limit config.ResourceLimit, wait time.Duration,slots *imapOperationSlots) (*sideEffectExecutor,error) {
	if ctx == nil || connections == nil || logger == nil || slots == nil || limit.Automatic ||
		limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) || wait <= 0 {
		return nil,fmt.Errorf("invalid side-effect executor dependencies or limits")
	}
	slots.mu.Lock()
	defer slots.mu.Unlock()
	if slots.effects!=nil {return nil,fmt.Errorf("side-effect executor already configured")}
	e:=&sideEffectExecutor{
		ctx:ctx,connections:connections,logger:logger,capacity:int(limit.Value),wait:wait,slots:slots,
		sessions:make(map[session.ID]*sideEffectSession),drained:make(chan struct{}),
	}
	slots.effects=e
	return e,nil
}

// submit never waits for a preceding handler or an IMAP resource. The
// pending capacity excludes work already granted execution, not work
// waiting for a shared connection slot.
func (e *sideEffectExecutor) submit(work operationWork) bool {
	if work.class != sideEffectingOperation || work.run == nil || work.runMixed != nil || work.identity.ID != work.attachment.SessionID {
		e.logger.Error("invalid side-effect work","subsystem","operations","operation",work.name)
		e.connections.failAttachment(work.attachment)
		return false
	}
	e.slots.mu.Lock()
	if e.stopped || e.ctx.Err() != nil || !e.connections.acceptsOperation(work.attachment) {
		e.slots.mu.Unlock()
		return false
	}
	id := work.identity.ID
	state := e.sessions[id]
	if state == nil {
		state = &sideEffectSession{}
		e.sessions[id] = state
	}
	if len(state.pending) >= e.capacity {
		e.slots.mu.Unlock()
		e.reject(work,"operation-queue-full")
		return false
	}
	item := &queuedEffect{work:work,deadline:time.Now().Add(e.wait)}
	state.pending = append(state.pending,item)
	e.outstanding++
	item.timer = time.AfterFunc(time.Until(item.deadline),func(){e.expire(id,state,item)})
	e.startLocked(id,state)
	e.slots.mu.Unlock()
	return true
}

// startLocked examines the head of the FIFO only. A blocked IMAP effect
// cannot be overtaken by a later effect even if the later one is local.
// Expiration and disconnect discard pending work without executing it.
func (e *sideEffectExecutor) startLocked(id session.ID,state *sideEffectSession) {
	if state.current!=nil {return}
	for len(state.pending)>0 {
		item:=state.pending[0]
		active:=e.ctx.Err()==nil && e.connections.acceptsOperation(item.work.attachment)
		expired:=!time.Now().Before(item.deadline)
		if active && !expired && item.work.usesIMAP && !e.slots.tryAcquireLocked(id) {
			return
		}
		state.pending=slices.Delete(state.pending,0,1)
		item.timer.Stop()
		item.timer=nil
		if !active {
			e.completedLocked()
			continue
		}
		if expired {
			// Deliver the small timeout response outside the admission lock.
			go e.finishExpired(item)
			continue
		}
		state.current=item
		go e.execute(id,state,item)
		return
	}
	delete(e.sessions,id)
}

func (e *sideEffectExecutor) execute(id session.ID,state *sideEffectSession,item *queuedEffect) {
	// Promotion reserves resources; recheck the attachment and absolute wait
	// deadline immediately before the handler, including goroutine scheduling.
	if e.ctx.Err()==nil && e.connections.acceptsOperation(item.work.attachment) {
		if !time.Now().Before(item.deadline) {
			e.reject(item.work,"operation-queue-timeout")
		} else {
			executionCtx,finishIMAP:=item.work.executionContext(e.ctx,e.connections.registry)
			result:=item.work.run(executionCtx)
			finishIMAP()
			e.connections.sendOperationResponse(item.work.attachment,protocol.NewResponse(item.work.name,result),e.logger)
		}
	}
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	state.current=nil
	if item.work.usesIMAP {
		e.slots.releaseLocked(id)
	} else {
		e.startLocked(id,state)
	}
	e.completedLocked()
}

// expire removes only an item that is still pending. If promotion or
// disconnection already removed it, the timer callback does nothing.
func (e *sideEffectExecutor) expire(id session.ID,state *sideEffectSession,item *queuedEffect) {
	e.slots.mu.Lock()
	if e.sessions[id]!=state {
		e.slots.mu.Unlock()
		return
	}
	index:=slices.Index(state.pending,item)
	if index<0 {
		e.slots.mu.Unlock()
		return
	}
	state.pending=slices.Delete(state.pending,index,index+1)
	e.startLocked(id,state)
	e.slots.mu.Unlock()
	e.finishExpired(item)
}

func (e *sideEffectExecutor) finishExpired(item *queuedEffect) {
	if e.connections.acceptsOperation(item.work.attachment) {
		e.reject(item.work,"operation-queue-timeout")
	}
	e.slots.mu.Lock()
	e.completedLocked()
	e.slots.mu.Unlock()
}

// discardAttachment removes pending work immediately without touching
// the current handler. Admission is bound to the exact transport generation.
func (e *sideEffectExecutor) discardAttachment(attachment session.Connection) {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	state:=e.sessions[attachment.SessionID]
	if state==nil {return}
	state.pending=slices.DeleteFunc(state.pending,func(item *queuedEffect)bool{
		if item.work.attachment!=attachment {return false}
		item.timer.Stop()
		e.completedLocked()
		return true
	})
	e.startLocked(attachment.SessionID,state)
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
	if e.stopped && e.outstanding==0 {
		select {
		case <-e.drained:
		default:close(e.drained)
		}
	}
}

func (e *sideEffectExecutor) stopAdmission() {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	e.stopped=true
	e.checkDrainedLocked()
}

func (e *sideEffectExecutor) drain(ctx context.Context) error {
	if ctx==nil {return fmt.Errorf("operation drain requires a context")}
	select {
	case <-e.drained:return nil
	default:
	}
	select {
	case <-e.drained:return nil
	case <-ctx.Done():return ctx.Err()
	}
}

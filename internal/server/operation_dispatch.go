package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// operationClass is the explicit RTCA030 execution classification of an
// operation. The execution layer uses it for supersession and FIFO handling.
type operationClass uint8

const (
	replaceableQuery operationClass = iota + 1
	sideEffectingOperation
	mixedReadWriteOperation
)

// operationHandler runs with the execution layer's chosen lifetime
// context, not the WebSocket reader's context.
type operationHandler func(context.Context) protocol.Result

// runSideEffect executes one logical side effect synchronously, if it is
// still authorized to start. Its service-lifetime context is unaffected by
// display supersession or transport loss. The bool reports whether the
// effect was admitted, not whether it succeeded.
type runSideEffect func(func(context.Context)) bool

// mixedOperationHandler uses the cancelable display context for reads and
// calls runSideEffect for every state-changing phase, including its required
// synchronization and failure handling. Do not retain the callback or
// execute an effect asynchronously outside the handler.
type mixedOperationHandler func(context.Context,runSideEffect) protocol.Result

// operationDefinition binds a static operation name to its classification
// and parameter preparation. prepare validates locally and binds the
// validated input to a handler; it must not perform I/O or side effects.
// Rejections return a documented error result and no handler.
type operationDefinition struct {
	class operationClass
	// An IMAP operation reserves one on-demand connection slot before
	// execution. Local operations and shared monitoring do not consume it.
	usesIMAP bool
	prepare func(session.Session,session.Connection,json.RawMessage) (operationHandler,*protocol.Result)
	prepareMixed func(session.Session,session.Connection,json.RawMessage) (mixedOperationHandler,*protocol.Result)
}

// operationWork is the validated handoff to the per-session execution layer.
// Neither this work nor its response may migrate to a later attachment.
type operationWork struct {
	name string
	class operationClass
	usesIMAP bool
	identity session.Session
	attachment session.Connection
	run operationHandler
	runMixed mixedOperationHandler
}

// operationDispatcher owns request recognition and parameter validation. Its
// definitions are fixed at assembly time; there is no runtime registration.
// submit promptly hands valid work to the execution layer, which owns limits,
// supersession, execution lifetime and delivery of its completed result.
type operationDispatcher struct {
	connections *websocketConnections
	logger *slog.Logger
	definitions map[string]operationDefinition
	submit func(operationWork)
	logout func(session.Connection)
}

func newOperationDispatcher(connections *websocketConnections,logger *slog.Logger,
	definitions map[string]operationDefinition,submit func(operationWork),logout func(session.Connection)) (*operationDispatcher,error) {
	if connections==nil || connections.registry==nil || logger==nil || submit==nil {
		return nil,fmt.Errorf("invalid operation dispatcher dependencies")
	}
	for name,definition := range definitions {
		if name=="" || name=="unknown" || name=="logout" ||
			definition.class<replaceableQuery || definition.class>mixedReadWriteOperation ||
			(definition.class==mixedReadWriteOperation && (definition.prepareMixed==nil || definition.prepare!=nil)) ||
			(definition.class!=mixedReadWriteOperation && (definition.prepare==nil || definition.prepareMixed!=nil)) {
			return nil,fmt.Errorf("invalid operation definition %q",name)
		}
	}
	return &operationDispatcher{
		connections:connections,logger:logger,definitions:maps.Clone(definitions),submit:submit,logout:logout,
	},nil
}

// receive is the typed callback supplied to the authenticated WebSocket
// reader. Check recognition before envelope parameters: an unknown name
// must always use the fixed "unknown" response operation, not client input.
func (d *operationDispatcher) receive(ctx context.Context,identity session.Session,
	attachment session.Connection,request protocol.ClientRequest) {
	if ctx.Err()!=nil || identity.ID!=attachment.SessionID || !d.connections.registry.IsAttached(attachment) {
		return
	}
	// Logout is an immediate session-lifecycle transition, not a queued
	// mail modification. Its dedicated path is fixed at service assembly.
	if request.Operation=="logout" && d.logout!=nil {
		d.receiveLogout(attachment,request)
		return
	}
	definition,known := d.definitions[request.Operation]
	if !known {
		d.reject(attachment,protocol.ErrorResponse("unknown","unknown-operation"))
		return
	}
	if request.InvalidParams {
		d.reject(attachment,protocol.ErrorResponse(request.Operation,"invalid-params"))
		return
	}
	work:=operationWork{name:request.Operation,class:definition.class,usesIMAP:definition.usesIMAP,identity:identity,attachment:attachment}
	var failure *protocol.Result
	if definition.class==mixedReadWriteOperation {
		work.runMixed,failure=definition.prepareMixed(identity,attachment,request.Params)
	} else {
		work.run,failure=definition.prepare(identity,attachment,request.Params)
	}
	if ctx.Err()!=nil || !d.connections.registry.IsAttached(attachment) {
		return
	}
	if failure!=nil {
		// Treat inconsistent internal definitions as internal failures, not
		// invented application validation codes.
		if work.run!=nil || work.runMixed!=nil || failure.Type!="error" || len(failure.Code)==0 {
			d.invalidPreparation(attachment,request.Operation)
			return
		}
		for _,code := range failure.Code {
			if code=="" {
				d.invalidPreparation(attachment,request.Operation)
				return
			}
		}
		d.reject(attachment,protocol.NewResponse(request.Operation,*failure))
		return
	}
	if work.run==nil && work.runMixed==nil {
		d.invalidPreparation(attachment,request.Operation)
		return
	}
	d.submit(work)
}

func (d *operationDispatcher) reject(attachment session.Connection,response protocol.Response) {
	d.logger.Warn("WebSocket request rejected","subsystem","websocket","operation",response.Operation,"code",response.Result.Code)
	d.connections.sendOperationResponse(attachment,response,d.logger)
}

func (d *operationDispatcher) invalidPreparation(attachment session.Connection,operation string) {
	d.logger.Error("invalid operation preparation result","subsystem","websocket","operation",operation)
	d.connections.failAttachment(attachment)
}

// sendOperationResponse is the common response handoff for dispatch errors
// and future execution results. No response is written directly to a socket.
func (m *websocketConnections) sendOperationResponse(attachment session.Connection,response protocol.Response,logger *slog.Logger) outboundEnqueueResult {
	if !m.acceptsOperation(attachment) {
		return outboundUnavailable
	}
	body,err:=json.Marshal(response)
	return m.sendEncodedOperationResponse(attachment,response.Operation,body,err,logger)
}

// Query executors can encode outside their admission lock, then check whether
// the result is still relevant before handing off the bytes or reporting an
// encoding failure. Superseded results must not affect the transport.
func (m *websocketConnections) sendEncodedOperationResponse(attachment session.Connection,operation string,
	body []byte,err error,logger *slog.Logger) outboundEnqueueResult {
	if err!=nil {
		logger.Error("WebSocket operation response encoding failed","subsystem","websocket","operation",operation)
		m.failAttachment(attachment)
		return outboundUnavailable
	}
	return m.send(attachment,body)
}

// failAttachment closes only the exact affected transport on an unexpected
// internal error. The authenticated session retains its reconnection eligibility.
func (m *websocketConnections) failAttachment(attachment session.Connection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current,ok:=m.active[attachment.SessionID]
	// Do not let a late failure of obsolete work interrupt the terminal
	// logout acknowledgement reserved for this exact attachment.
	if ok && current.attachment==attachment && current.queue.accepting() {
		current.queue.requestClose(websocket.StatusInternalError)
	}
}

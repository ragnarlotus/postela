package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// websocketConnections indexes only established attachments. The session
// registry remains authoritative for authentication and retention. Keep
// transport references out of the session package.
type websocketConnections struct {
	mu sync.Mutex
	registry *session.Registry
	limit config.ResourceLimit
	active map[session.ID]activeWebSocket
	shuttingDown bool
	forcingClose bool
	transports map[*websocketTransport]net.Conn
	drained chan struct{}
	receive func(context.Context, session.Session, session.Connection, websocket.MessageType, []byte)
	// Configured during HTTP service assembly before starting admission.
	initialCapabilities func(session.Session) (protocol.SessionCapabilities, error)
}

type activeWebSocket struct {
	attachment session.Connection
	queue *outboundQueue
}

func newWebSocketConnections(registry *session.Registry, limit config.ResourceLimit,
	receive func(context.Context, session.Session, session.Connection, websocket.MessageType, []byte)) (*websocketConnections,error) {
	if registry == nil || receive == nil {
		return nil, fmt.Errorf("WebSocket connections require registry and receiver")
	}
	if _, err := outboundQueueCapacity(limit); err != nil { return nil,err }
	return &websocketConnections{
		registry:registry, limit:limit, active:make(map[session.ID]activeWebSocket), receive:receive,
		drained:make(chan struct{}), transports:make(map[*websocketTransport]net.Conn),
	},nil
}

// register publishes only a still-current attachment. Invalidation callbacks
// must run after releasing the session registry lock. Checking validity while
// holding the transport index lock prevents missing a concurrent revocation
// callback between validation and publication.
func (m *websocketConnections) register(attachment session.Connection, queue *outboundQueue) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.active[attachment.SessionID]; m.shuttingDown || exists || !m.registry.IsAttached(attachment) {
		return false
	}
	m.active[attachment.SessionID] = activeWebSocket{attachment:attachment,queue:queue}
	return true
}

func (m *websocketConnections) unregister(attachment session.Connection) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, ok := m.active[attachment.SessionID]; ok && current.attachment == attachment {
		delete(m.active,attachment.SessionID)
		m.checkDrainedLocked()
	}
}

// shutdown closes admission to the transport index, signals all established
// sockets, and waits for their runners to exit. The caller must stop HTTP
// admission and drain accepted operations before this finalization step.
// At the deadline, close tracked underlying transports rather than relying
// on CloseNow to interrupt an ongoing library close handshake. A deadline
// error still does not imply that every handler has finished.
func (m *websocketConnections) shutdown(ctx context.Context) error {
	if ctx == nil { return fmt.Errorf("shutdown requires a context") }
	m.mu.Lock()
	if !m.shuttingDown {
		m.shuttingDown = true
		for _, current := range m.active {
			current.queue.requestClose(websocket.StatusCode(4003))
		}
		m.checkDrainedLocked()
	}
	m.mu.Unlock()
	select {
	case <-m.drained:
		return nil
	default:
	}
	select {
	case <-m.drained:
		return nil
	case <-ctx.Done():
		m.forceTransportClose()
		return ctx.Err()
	}
}

func (m *websocketConnections) rejectedAttachmentCode() websocket.StatusCode {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shuttingDown { return websocket.StatusCode(4003) }
	return websocket.StatusCode(4001)
}

// send addresses the exact attachment, not whichever connection happens to
// be current when an older operation finishes. No socket I/O takes place here.
func (m *websocketConnections) send(attachment session.Connection, message []byte) outboundEnqueueResult {
	m.mu.Lock()
	current, ok := m.active[attachment.SessionID]
	m.mu.Unlock()
	if !ok || current.attachment != attachment {
		return outboundUnavailable
	}
	return current.queue.enqueue(message)
}

// closeSession signals the current transport only. The caller owns session
// invalidation and any operation cancellation. The first terminal queue
// signal wins; delivery of a close frame is always best effort.
func (m *websocketConnections) closeSession(id session.ID, code websocket.StatusCode) bool {
	if code != 4001 && code != 4002 && code != 4003 {
		return false
	}
	m.mu.Lock()
	current, ok := m.active[id]
	m.mu.Unlock()
	if !ok { return false }
	return current.queue.requestClose(code)
}

// closeMonitoringFailures is the monitor supervisor's revocation callback.
// Recovery has already invalidated these session IDs and reconciled the
// failed monitor. Disconnected sessions need no transport action.
func (m *websocketConnections) closeMonitoringFailures(revoked []session.Session) {
	for _, s := range revoked {
		m.closeSession(s.ID, websocket.StatusCode(4002))
	}
}

// run is the established-connection callback used by websocketHandler.
// Neither the HTTP request context nor a previous attachment's queue survives.
func (m *websocketConnections) run(conn *websocket.Conn, identity session.Session, attachment session.Connection) {
	queue, err := newOutboundQueue(m.limit)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError,"")
		return
	}
	if !m.register(attachment,queue) {
		_ = conn.Close(m.rejectedAttachmentCode(),"")
		return
	}
	defer m.unregister(attachment)
	// The production service resolves and enqueues the current capability
	// state for every attachment, before dispatch can produce any results.
	initialized := true
	if m.initialCapabilities != nil {
		capabilities, err := m.initialCapabilities(identity)
		if err != nil {
			queue.requestClose(websocket.StatusInternalError)
			initialized = false
		} else if body, err := json.Marshal(capabilities.Event(false)); err != nil {
			queue.requestClose(websocket.StatusInternalError)
			initialized = false
		} else {
			initialized = queue.enqueue(body) == outboundAccepted
		}
	}
	if initialized {
		diagnostics,err:=m.registry.TakeInitialPreferenceDiagnostics(attachment)
		if err!=nil {
			queue.requestClose(websocket.StatusCode(4001))
		} else if err:=enqueueInitialPreferenceWarnings(queue,diagnostics);err!=nil {
			queue.requestClose(websocket.StatusInternalError)
		}
	}
	runWebSocketIO(conn,queue,func(ctx context.Context,kind websocket.MessageType,data []byte){
		m.receive(ctx,identity,attachment,kind,data)
	})
}

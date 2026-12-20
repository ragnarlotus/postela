package server

import (
	"encoding/json"
	"fmt"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// Logout takes no parameters. The standard envelope permits omission or
// an empty object, not null, extra fields or a client-supplied identity.
func (d *operationDispatcher) receiveLogout(attachment session.Connection, request protocol.ClientRequest) {
	var params map[string]json.RawMessage
	if request.InvalidParams || (request.Params != nil &&
		(json.Unmarshal(request.Params, &params) != nil || params == nil || len(params) != 0)) {
		d.reject(attachment, protocol.ErrorResponse("logout", "invalid-params"))
		return
	}
	d.logout(attachment)
}

// beginLogout immediately invalidates the exact confirmed session, rather
// than waiting for its account lease or any earlier mail operation. No
// password or token is retained. The transport index remains available to
// deliver the terminal response on this attachment only.
//
// Account membership and credentials may expire independently of lifecycle
// leases; monitoring transitions themselves remain serialized by that
// lease. Reconcile from a fresh registry snapshot before confirming logout.
func (m *websocketConnections) beginLogout(attachment session.Connection) (session.Session, *outboundQueue, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, ok := m.active[attachment.SessionID]
	if !ok || current.attachment != attachment || !current.queue.accepting() {
		return session.Session{}, nil, false
	}
	removed, ok := m.registry.InvalidateAttachment(attachment)
	if !ok {
		return session.Session{}, nil, false
	}
	// A terminal transport failure racing revocation cannot restore the
	// session. Reconcile even if the final response is no longer deliverable.
	current.queue.beginFinalResponse()
	return removed, current.queue, true
}

// submitLogout shares the service admission lock and outstanding drain
// accounting, but is deliberately not admitted into the bounded mail
// side-effect FIFO. RTCA021 requires immediate session revocation even
// when that FIFO or the IMAP reservations are exhausted.
func (e *sideEffectExecutor) submitLogout(attachment session.Connection, lifecycle *session.AccountLifecycle,
	monitors *monitoring.Accounts) {
	e.slots.mu.Lock()
	defer e.slots.mu.Unlock()
	if e.stopped || e.ctx.Err() != nil {
		return
	}
	removed, queue, ok := e.connections.beginLogout(attachment)
	if !ok {
		return
	}
	e.outstanding++
	go e.finishLogout(removed, attachment, queue, lifecycle, monitors)
}

func (e *sideEffectExecutor) finishLogout(removed session.Session, attachment session.Connection,
	queue *outboundQueue, lifecycle *session.AccountLifecycle, monitors *monitoring.Accounts) {
	defer func() {
		e.slots.mu.Lock()
		e.completedLocked()
		e.slots.mu.Unlock()
	}()
	// Admission has already been sealed and the registry revoked. Discard
	// work that cannot start and cancel obsolete display work, but never
	// cancel an admitted side effect on the service lifetime context.
	if e.slots.queries != nil {
		e.slots.queries.discardAttachment(attachment)
	}
	e.discardAttachment(attachment)

	release, err := lifecycle.Acquire(e.ctx, removed.Email)
	if err != nil {
		e.logger.Error("logout resource reconciliation interrupted", "subsystem", "session", "operation", "logout",
			"account_id", removed.AccountID, "error_type", fmt.Sprintf("%T", err))
		// Revocation already happened, but cleanup did not complete.
		// Do not fabricate a positive response or an undocumented error code.
		queue.requestClose(websocket.StatusCode(4001))
		return
	}
	monitors.Reconcile(removed.Email, e.connections.registry.AccountSessions(removed.AccountID))
	release()

	// The token is gone and monitoring ownership is reconciled. This
	// response is exempt from the ordinary revoked-session send gate; the
	// queue guarantees it is the last application message before 4001.
	body, err := json.Marshal(protocol.NewResponse("logout", protocol.Result{Type: "success"}))
	if err != nil {
		e.logger.Error("logout response encoding failed", "subsystem", "session", "operation", "logout",
			"account_id", removed.AccountID)
		queue.requestClose(websocket.StatusCode(4001))
		return
	}
	if queue.enqueueFinalResponse(body, websocket.StatusCode(4001)) != outboundAccepted {
		e.logger.Warn("logout response unavailable", "subsystem", "session", "operation", "logout",
			"account_id", removed.AccountID)
	}
}

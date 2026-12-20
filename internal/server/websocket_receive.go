package server

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// receiveClientMessage runs in the established attachment's reader. It
// performs only envelope validation, local context replacement and a prompt
// handoff of identifiable requests. It must not execute a mail operation or
// write directly to the WebSocket. The dispatcher owns operation recognition
// (including its precedence over InvalidParams), execution and response data.
func (m *websocketConnections) receiveClientMessage(ctx context.Context, identity session.Session,
	attachment session.Connection, body []byte, logger *slog.Logger,
	dispatch func(context.Context,session.Session,session.Connection,protocol.ClientRequest)) {
	if ctx.Err()!=nil || !m.registry.IsAttached(attachment) {
		return
	}
	message,failure := protocol.ParseClientMessage(body)
	if ctx.Err()!=nil || !m.registry.IsAttached(attachment) {
		return
	}
	if failure!=nil {
		// Record only the stable classification, not arbitrary client
		// input, credentials, message contents or parameter values.
		logger.Warn("invalid WebSocket message","subsystem","websocket","code",failure.Code)
		response,err := json.Marshal(failure)
		if err!=nil {
			logger.Error("WebSocket validation notification encoding failed","subsystem","websocket","code",failure.Code)
			return
		}
		m.send(attachment,response)
		return
	}
	if message.Context!=nil {
		// A stale attachment cannot update the retained session. A valid
		// replacement deliberately has no acknowledgement or IMAP query.
		_ = m.registry.ReplacePresentationContext(attachment,*message.Context)
		return
	}
	if ctx.Err()==nil && m.registry.IsAttached(attachment) {
		dispatch(ctx,identity,attachment,*message.Request)
	}
}

package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"
)

// shutdownHTTP coordinates transport draining under one configured RTCA040
// budget. The operation layer must synchronously stop its admission and
// provide a context-aware wait that returns only when operations (including
// their response handoff) are finished, or the deadline/error is reached.
// Session/monitor finalization is deliberately separate: callers must join
// the remaining workers before releasing their shared state.
func (s *httpService) shutdownHTTP(server *http.Server, stopOperations func(),
	drainOperations func(context.Context) error) error {
	if server == nil || stopOperations == nil || drainOperations == nil {
		return fmt.Errorf("invalid HTTP shutdown dependencies")
	}
	seconds := s.login.cfg.Server.ShutdownTimeoutSeconds
	if seconds <= 0 || seconds > math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("invalid server.shutdown_timeout_seconds")
	}
	ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(seconds)*time.Second)
	defer cancel()

	s.admission.stop()
	stopOperations()

	// net/http.Shutdown stops the listener and drains ordinary HTTP
	// connections, but explicitly does not close hijacked WebSockets.
	httpDone:=make(chan error,1)
	go func(){
		err:=server.Shutdown(ctx)
		if err!=nil {
			err=errors.Join(err,server.Close())
		}
		httpDone<-err
	}()

	loginDone:=make(chan error,1)
	go func(){loginDone<-s.admission.stopAndWaitLogins(ctx)}()
	operationErr:=drainOperations(ctx)
	loginErr:=<-loginDone

	// Do not give each phase its own full timeout. In particular, if the
	// operation budget is exhausted the WebSocket index forces transports
	// closed instead of waiting for another library handshake timeout.
	websocketErr:=s.connections.shutdown(ctx)
	httpErr:=<-httpDone
	return errors.Join(operationErr,loginErr,websocketErr,httpErr)
}

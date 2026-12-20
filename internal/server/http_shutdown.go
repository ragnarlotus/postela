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
// The caller supplies the single service-wide deadline.
func (s *httpService) shutdownHTTP(ctx context.Context, server *http.Server, stopOperations func(),
	drainOperations func(context.Context) error) error {
	if ctx == nil || server == nil || stopOperations == nil || drainOperations == nil {
		return fmt.Errorf("invalid HTTP shutdown dependencies")
	}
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

	// Seal queue admission after operation response handoff and allow each
	// writer to finish its accepted messages before attempting closure. All
	// phases share the same deadline; an exhausted budget forces transports
	// closed rather than waiting for another library handshake timeout.
	websocketErr:=s.connections.shutdown(ctx)
	httpErr:=<-httpDone
	return errors.Join(operationErr,loginErr,websocketErr,httpErr)
}

// shutdown is called once by the service owner. A successful return proves
// that all owned workers and transports have stopped and the session/monitor
// resources were finalized. An error is not permission to dispose of shared
// resources that may still be in use. The executable must handle a failed
// drain as unsuccessful graceful shutdown and terminate at its deadline.
func (s *httpService) shutdown(server *http.Server, stopOperations func(),
	drainOperations func(context.Context) error) error {
	if server==nil || stopOperations==nil || drainOperations==nil {
		return fmt.Errorf("invalid service shutdown dependencies")
	}
	seconds:=s.login.cfg.Server.ShutdownTimeoutSeconds
	if seconds<=0 || seconds>math.MaxInt64/int64(time.Second) {
		return fmt.Errorf("invalid server.shutdown_timeout_seconds")
	}
	ctx,cancel:=context.WithTimeout(context.Background(),time.Duration(seconds)*time.Second)
	defer cancel()

	err:=s.shutdownHTTP(ctx,server,stopOperations,drainOperations)
	// Cancel maintenance/recovery even if transport or operation drain failed.
	s.cancelWorkers()
	s.registry.StopExpiration()
	if err!=nil {return err}

	// HTTP admission is now closed and every admitted login has completed,
	// so no further supervisor WaitGroup.Add can race with Wait.
	s.maintenanceMu.Lock()
	maintenanceDone:=s.maintenanceDone
	s.maintenanceMu.Unlock()
	workersDone:=make(chan struct{})
	go func(){
		if maintenanceDone!=nil {<-maintenanceDone}
		s.registry.WaitExpiration()
		s.supervisor.workers.Wait()
		close(workersDone)
	}()
	select {
	case <-workersDone:
	case <-ctx.Done(): return ctx.Err()
	}
	if err:=ctx.Err();err!=nil {return err}

	// No producer still owns these resources. Independent IMAP closes can
	// nevertheless take time; do not extend the configured shutdown budget
	// or report success before the finalization finishes.
	finalized:=make(chan error,1)
	go func(){
		_,err:=s.finalizeSessions()
		finalized<-err
	}()
	select {
	case err:=<-finalized: return err
	case <-ctx.Done(): return ctx.Err()
	}
}

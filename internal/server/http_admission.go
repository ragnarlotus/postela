package server

import (
	"context"
	"fmt"
	"net/http"
	"sync"
)

// httpAdmission controls admission to the initial HTTP endpoints independently
// of the listener. Only login handlers are counted here: WebSocket handlers
// have their own transport drain, which occurs after operation draining.
type httpAdmission struct {
	mu sync.Mutex
	stopped bool
	drained chan struct{}
	logins map[*context.CancelFunc]struct{}
}

func newHTTPAdmission() *httpAdmission {
	return &httpAdmission{
		drained: make(chan struct{}),
		logins: make(map[*context.CancelFunc]struct{}),
	}
}

func (a *httpAdmission) accepting() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.stopped
}

func (a *httpAdmission) stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopped { return }
	a.stopped = true
	if len(a.logins)==0 { close(a.drained) }
}

func rejectHTTPAdmission(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
}

func (a *httpAdmission) login(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
		a.mu.Lock()
		if a.stopped {
			a.mu.Unlock()
			rejectHTTPAdmission(w)
			return
		}
		ctx,cancel:=context.WithCancel(r.Context())
		a.logins[&cancel]=struct{}{}
		a.mu.Unlock()
		defer func(){
			cancel()
			a.mu.Lock()
			delete(a.logins,&cancel)
			if a.stopped && len(a.logins)==0 { close(a.drained) }
			a.mu.Unlock()
		}()
		next.ServeHTTP(w,r.WithContext(ctx))
	})
}

// A WebSocket request admitted immediately before stop may still proceed.
// The independent transport index tracks and drains such late upgrades.
func (a *httpAdmission) websocket(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		if !a.accepting() {
			rejectHTTPAdmission(w)
			return
		}
		next.ServeHTTP(w,r)
	})
}

// stopAndWaitLogins is terminal. It closes admission before waiting for
// accepted login handlers, including their deferred cleanup. On deadline,
// cancel their request contexts; the caller must still join the handlers
// (and close the HTTP listener/transports as necessary) before finalization.
func (a *httpAdmission) stopAndWaitLogins(ctx context.Context) error {
	if ctx==nil { return fmt.Errorf("HTTP admission drain requires a context") }
	a.stop()
	select {
	case <-a.drained: return nil
	default:
	}
	select {
	case <-a.drained: return nil
	case <-ctx.Done():
		a.mu.Lock()
		cancels:=make([]context.CancelFunc,0,len(a.logins))
		for cancel:=range a.logins { cancels=append(cancels,*cancel) }
		a.mu.Unlock()
		for _,cancel:=range cancels {cancel()}
		return ctx.Err()
	}
}

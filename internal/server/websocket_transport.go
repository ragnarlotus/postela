package server

import (
	"bufio"
	"crypto/tls"
	"net"
	"net/http"

	"github.com/coder/websocket"
)

// websocketTransport retains the actual HTTP/1.x hijacked transport only
// for shutdown. No application reads or writes bypass coder/websocket.
type websocketTransport struct {
	http.ResponseWriter
	manager *websocketConnections
}

func (w *websocketTransport) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *websocketTransport) Hijack() (net.Conn,*bufio.ReadWriter,error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil { return nil,nil,err }
	m := w.manager
	m.mu.Lock()
	m.transports[w] = conn
	force := m.forcingClose
	m.mu.Unlock()
	if force { abortWebSocketTransport(conn) }
	return conn,rw,nil
}

// Preserve the library's unsupported-upgrade behavior for response writers
// that do not offer Hijacker, including HTTP/2.
func supportsWebSocketHijack(w http.ResponseWriter) bool {
	for {
		if _,ok:=w.(http.Hijacker);ok {return true}
		if unwrapper,ok:=w.(interface{Unwrap() http.ResponseWriter});ok {
			w=unwrapper.Unwrap()
		} else {return false}
	}
}

// trackHTTP includes upgrades in progress and retains their transports until
// the handler returns, including its registry detach. Once shutdown starts,
// no additional WebSocket request may enter this handler.
func (m *websocketConnections) trackHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		tracked:=&websocketTransport{ResponseWriter:w,manager:m}
		m.mu.Lock()
		if m.shuttingDown {
			m.mu.Unlock()
			w.Header().Set("Cache-Control","no-store")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		m.transports[tracked]=nil
		m.mu.Unlock()
		defer func(){
			m.mu.Lock()
			delete(m.transports,tracked)
			m.checkDrainedLocked()
			m.mu.Unlock()
		}()
		if supportsWebSocketHijack(w) { next.ServeHTTP(tracked,r) } else { next.ServeHTTP(w,r) }
	})
}

func (m *websocketConnections) checkDrainedLocked() {
	if !m.shuttingDown || len(m.active)!=0 || len(m.transports)!=0 {return}
	select {
	case <-m.drained:
	default: close(m.drained)
	}
}

// forceTransportClose marks the deadline permanently so even an in-progress
// hijack which completes after the snapshot is immediately aborted.
func (m *websocketConnections) forceTransportClose() {
	m.mu.Lock()
	m.forcingClose=true
	// A stalled graceful writer must not keep accepting or draining work
	// after the shared deadline. Preserve any earlier terminal reason.
	for _, current := range m.active {
		current.queue.requestClose(websocket.StatusCode(4003))
	}
	conns:=make([]net.Conn,0,len(m.transports))
	for _,conn:=range m.transports {
		if conn!=nil {conns=append(conns,conn)}
	}
	m.mu.Unlock()
	for _,conn:=range conns { abortWebSocketTransport(conn) }
}

func abortWebSocketTransport(conn net.Conn) {
	// tls.Conn.Close can perform its own close-notify handshake. At the
	// forced deadline close its underlying network connection instead.
	if secured,ok:=conn.(*tls.Conn);ok { conn=secured.NetConn() }
	_ = conn.Close()
}

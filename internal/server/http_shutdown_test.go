package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestHTTPShutdownCoordinatesOperationAndTransportDrain(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	cfg.Server.ShutdownTimeoutSeconds=3
	db:=openLoginTestDB(t)
	incoming:=make(chan struct{},1)
	release:=make(chan struct{})
	defer func(){select{case <-release:default:close(release)}}()
	s,err:=newHTTPService(ctx,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected monitor")},
		func(session.Session,*imapclient.Client){},
		testLocalQueryLimit, map[string]operationDefinition{
			"probe": {class:sideEffectingOperation,prepare:func(session.Session,session.Connection,json.RawMessage)(operationHandler,*protocol.Result){
				return func(operationCtx context.Context)protocol.Result{
					incoming<-struct{}{}
					// Complete only after HTTP shutdown has closed operation
					// admission. The response must still reach the client.
					select {case <-release:case <-operationCtx.Done():return protocol.Result{Type:"error"}}
					return protocol.Result{Type:"success"}
				},nil
			}},
		},
		func()bool{return true})
	if err!=nil {t.Fatal(err)}
	// This fixture deliberately registers a session without IMAP admission
	// to isolate transport shutdown. Capability bootstrap is covered by the
	// complete login-and-WebSocket service assembly test.
	s.connections.resolveCapabilities = nil
	_,token,err:=s.registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	server:=httptest.NewTLSServer(s.router)
	defer server.Close()
	conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https")+"/ws",&websocket.DialOptions{
		HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
	})
	if err!=nil {t.Fatal(err)}
	defer conn.CloseNow()
	if err:=conn.Write(ctx,websocket.MessageText,[]byte(testProbeRequest));err!=nil {t.Fatal(err)}
	select{case <-incoming:case <-ctx.Done():t.Fatal(ctx.Err())}
	stopped:=make(chan struct{})
	draining:=make(chan struct{})
	done:=make(chan error,1)
	go func(){
		done<-s.shutdownHTTP(ctx,server.Config,func(){
			s.stopOperationAdmission()
			close(stopped)
		},func(shutdownCtx context.Context)error{
			close(draining)
			return s.drainOperations(shutdownCtx)
		})
	}()
	select{case <-stopped:case <-ctx.Done():t.Fatal(ctx.Err())}
	select{case <-draining:case <-ctx.Done():t.Fatal(ctx.Err())}
	if s.admission.accepting(){t.Fatal("HTTP admission still open")}
	s.connections.mu.Lock()
	closing:=s.connections.shuttingDown
	s.connections.mu.Unlock()
	if closing {t.Fatal("WebSocket closed before operation drain")}
	close(release)
	if _, data, err:=conn.Read(ctx);err!=nil || string(data)!=`{"type":"response","operation":"probe","result":{"type":"success"}}` {
		t.Fatalf("operation response lost during shutdown: %s (%v)",data,err)
	}
	_,_,err=conn.Read(ctx)
	if websocket.CloseStatus(err)!=4003 {t.Fatalf("expected 4003: %v",err)}
	select{case err:=<-done:if err!=nil {t.Fatal(err)};case <-ctx.Done():t.Fatal(ctx.Err())}
	if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil {t.Fatal("transport drain performed premature session finalization")}
}

func TestHTTPShutdownSharesDeadline(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	cfg.Server.ShutdownTimeoutSeconds=1
	db:=openLoginTestDB(t)
	incoming:=make(chan struct{},1)
	s,err:=newHTTPService(ctx,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected monitor")},
		func(session.Session,*imapclient.Client){},
		testLocalQueryLimit, map[string]operationDefinition{
			"probe": {class:replaceableQuery,prepare:func(session.Session,session.Connection,json.RawMessage)(operationHandler,*protocol.Result){
				return func(context.Context)protocol.Result{
					incoming<-struct{}{}
					return protocol.Result{Type:"success"}
				},nil
			}},
		},
		func()bool{return true})
	if err!=nil {t.Fatal(err)}
	// This fixture deliberately registers a session without IMAP admission
	// to isolate transport shutdown. Capability bootstrap is covered by the
	// complete login-and-WebSocket service assembly test.
	s.connections.resolveCapabilities = nil
	_,token,err:=s.registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	server:=httptest.NewTLSServer(s.router)
	defer server.Close()
	conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https")+"/ws",&websocket.DialOptions{
		HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
	})
	if err!=nil {t.Fatal(err)}
	defer conn.CloseNow()
	if err:=conn.Write(ctx,websocket.MessageText,[]byte(testProbeRequest));err!=nil {t.Fatal(err)}
	select{case <-incoming:case <-ctx.Done():t.Fatal(ctx.Err())}
	if _, data, err:=conn.Read(ctx);err!=nil || string(data)!=`{"type":"response","operation":"probe","result":{"type":"success"}}` {
		t.Fatalf("operation response: %s (%v)",data,err)
	}
	// The operation uses the entire budget. The client never reads or
	// acknowledges a close frame, so another close timeout would be wrong.
	deadline,end:=context.WithTimeout(ctx,time.Duration(cfg.Server.ShutdownTimeoutSeconds)*time.Second)
	defer end()
	err=s.shutdownHTTP(deadline,server.Config,func(){},func(c context.Context)error{
		<-c.Done()
		return c.Err()
	})
	if !errors.Is(err,context.DeadlineExceeded){t.Fatalf("missing deadline: %v",err)}
	s.connections.mu.Lock()
	forced:=s.connections.forcingClose
	s.connections.mu.Unlock()
	if !forced {t.Fatal("expired budget did not force transport closure")}
	join,stop:=context.WithTimeout(ctx,2*time.Second)
	defer stop()
	if err:=s.connections.shutdown(join);err!=nil {t.Fatal("forced transport did not drain:",err)}
}

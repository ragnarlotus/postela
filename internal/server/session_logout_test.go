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
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestWebSocketLogoutRevokesOnlySessionAndConfirmsBeforeClose(t *testing.T) {
	ctx,cancel:=context.WithTimeout(t.Context(),15*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	db:=openLoginTestDB(t)
	s,err:=newHTTPService(ctx,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected monitor recovery")},
		func(session.Session,*imapclient.Client){},testLocalQueryLimit,nil,func()bool{return true})
	if err!=nil {t.Fatal(err)}
	defer func(){cancel();s.supervisor.workers.Wait();_ = s.monitors.CloseAll()}()
	req:=protocol.LoginRequest{Password:"password",SessionTransport:"bearer",ProtocolVersion:protocol.Version}
	login:=func()(session.Session,string){
		t.Helper()
		who,token,err:=registerTestMonitoredLogin(ctx,db,cfg,s.registry,s.lifecycle,s.monitors,"user@example.com",req,time.Now(),
			func(ctx context.Context)(*imapclient.Client,error){return loginTestMonitor(t,ctx)},s.supervisor)
		if err!=nil {t.Fatal(err)}
		return who,token
	}
	first,token1:=login()
	second,token2:=login()
	monitor,ok:=s.monitors.Snapshot(first.Email)
	if !ok || monitor.Owner!=first.ID {t.Fatal("monitor setup failed")}
	// Login bootstrap is covered by the service assembly tests; isolate
	// the operation response and close frames in this test.
	s.connections.resolveCapabilities=nil
	server:=httptest.NewTLSServer(s.router)
	defer server.Close()
	dial:=func(token string)(*websocket.Conn,*http.Response,error){
		return websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https")+"/ws",&websocket.DialOptions{
			HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
		})
	}
	a,_,err:=dial(token1)
	if err!=nil {t.Fatal(err)}
	defer a.CloseNow()
	b,_,err:=dial(token2)
	if err!=nil {t.Fatal(err)}
	defer b.CloseNow()
	const success = `{"type":"response","operation":"logout","result":{"type":"success"}}`
	const invalid = `{"type":"response","operation":"logout","result":{"type":"error","code":"invalid-params"}}`
	for _,body:=range []string{
		`{"type":"request","operation":"logout","params":{"all":true}}`,
		`{"type":"request","operation":"logout","params":null}`,
	} {
		if err:=a.Write(ctx,websocket.MessageText,[]byte(body));err!=nil {t.Fatal(err)}
		_,data,err:=a.Read(ctx)
		if err!=nil || string(data)!=invalid {t.Fatalf("invalid logout response: %s (%v)",data,err)}
		if _,err:=s.registry.Lookup(token1,session.TransportBearer,protocol.Version);err!=nil {t.Fatal("invalid logout revoked session")}
	}
	logout:=func(conn *websocket.Conn,token string, body string){
		t.Helper()
		if err:=conn.Write(ctx,websocket.MessageText,[]byte(body));err!=nil {t.Fatal(err)}
		kind,data,err:=conn.Read(ctx)
		if err!=nil || kind!=websocket.MessageText || string(data)!=success {
			t.Fatalf("logout confirmation: %s (%v)",data,err)
		}
		if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession) {
			t.Fatal("positive confirmation preceded revocation")
		}
		_,_,err=conn.Read(ctx)
		if websocket.CloseStatus(err)!=4001 {t.Fatalf("wrong logout close code: %v",err)}
	}
	logout(a,token1,`{"type":"request","operation":"logout"}`)
	if _,err:=s.registry.Password(first.ID);!errors.Is(err,session.ErrInvalidSession) {t.Fatal("revoked credentials retained")}
	if got,err:=s.registry.Lookup(token2,session.TransportBearer,protocol.Version);err!=nil || got!=second {t.Fatal("logout revoked other session")}
	if got,ok:=s.monitors.Snapshot(first.Email);!ok || got.Owner!=second.ID || got.Client!=monitor.Client {
		t.Fatal("monitor was not transferred to the remaining session before confirmation")
	}
	if conn,resp,err:=dial(token1);err==nil || resp==nil || resp.StatusCode!=http.StatusForbidden {
		if conn!=nil {_=conn.CloseNow()}
		t.Fatalf("revoked token could reconnect: %v, %v",resp,err)
	}
	logout(b,token2,`{"type":"request","operation":"logout","params":{}}`)
	if _,ok:=s.monitors.Snapshot(first.Email);ok {t.Fatal("final logout retained account monitor")}
	select {case <-monitor.Client.Done():case <-ctx.Done():t.Fatal("final logout did not retire monitor")}
	s.stopOperationAdmission()
	if err:=s.drainOperations(ctx);err!=nil {t.Fatal(err)}
}

func TestLogoutBypassesOperationQueueAndRevokesWhileAccountLeaseBusy(t *testing.T) {
	ctx,cancel:=context.WithTimeout(t.Context(),10*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	cfg.Queues.MaxPendingOperations=config.ResourceLimit{Value:1}
	effectStarted,effectRelease,queryStarted,queryCanceled:=make(chan struct{}),make(chan struct{}),make(chan struct{}),make(chan struct{})
	queuedRan:=make(chan struct{},1)
	defer func(){select{case <-effectRelease:default:close(effectRelease)}}()
	definition:=func(class operationClass,run operationHandler)operationDefinition{
		return operationDefinition{class:class,prepare:func(session.Session,session.Connection,json.RawMessage)(operationHandler,*protocol.Result){
			return run,nil
		}}
	}
	definitions:=map[string]operationDefinition{
		"effect":definition(sideEffectingOperation,func(operationCtx context.Context)protocol.Result{
			close(effectStarted)
			select{case <-effectRelease:case <-operationCtx.Done():t.Error("logout cancelled an admitted effect")}
			return protocol.Result{Type:"success"}
		}),
		"pending":definition(sideEffectingOperation,func(context.Context)protocol.Result{
			queuedRan<-struct{}{}
			return protocol.Result{Type:"success"}
		}),
		"query":definition(replaceableQuery,func(operationCtx context.Context)protocol.Result{
			close(queryStarted)
			<-operationCtx.Done()
			close(queryCanceled)
			return protocol.Result{Type:"success"}
		}),
	}
	s,err:=newHTTPService(ctx,cfg,openLoginTestDB(t),slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected monitor")},
		func(session.Session,*imapclient.Client){},testLocalQueryLimit,definitions,func()bool{return true})
	if err!=nil {t.Fatal(err)}
	defer s.cancelWorkers()
	identity,token:=registerOperationTestSession(t,s.connections)
	current:=attachOperationTestSession(t,s.connections,token)
	receive:=func(operation string){
		s.connections.receive(ctx,current.identity,current.attachment,websocket.MessageText,
			[]byte(`{"type":"request","operation":"`+operation+`"}`))
	}
	receive("effect")
	expectOperationTestSignal(t,effectStarted)
	receive("pending")
	receive("query")
	expectOperationTestSignal(t,queryStarted)
	release,err:=s.lifecycle.Acquire(ctx,identity.Email)
	if err!=nil {t.Fatal(err)}
	defer release()
	receive("logout")
	// The ordinary effect queue is full and the account lease is still
	// held. Neither can delay immediate exact-session token revocation.
	if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession) {
		t.Fatal("logout waited for queued work or the account lease before revocation")
	}
	if current.queue.accepting() || current.queue.enqueue([]byte("late"))!=outboundUnavailable {
		t.Fatal("revoked attachment still admitted ordinary output")
	}
	expectOperationTestSignal(t,queryCanceled)
	select {
	case body:=<-current.queue.messages:t.Fatalf("confirmation before resource reconciliation: %s",body)
	default:
	}
	s.stopOperationAdmission()
	short,stop:=context.WithCancel(ctx)
	stop()
	if err:=s.drainOperations(short);!errors.Is(err,context.Canceled) {
		t.Fatalf("logout cleanup or admitted effect was not tracked in shutdown: %v",err)
	}
	release()
	expectOperationTestResponse(t,current,`{"type":"response","operation":"logout","result":{"type":"success"}}`)
	if _,ok:=<-current.queue.messages;ok {t.Fatal("final logout response did not seal queue")}
	current.queue.finishDrain()
	if current.queue.closeStatus()!=4001 {t.Fatal("logout did not select definitive closure")}
	close(effectRelease)
	if err:=s.drainOperations(ctx);err!=nil {t.Fatal(err)}
	select {case <-queuedRan:t.Fatal("queued work executed after logout");default:}
	s.connections.unregister(current.attachment)
}

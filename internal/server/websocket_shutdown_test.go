package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestWebSocketShutdownSignalsAllConnections(t *testing.T) {
	registry,err:=session.NewRegistry(3)
	if err!=nil {t.Fatal(err)}
	register:=func(email string) string {
		t.Helper()
		_,token,err:=registry.Register(session.Identity{Email:email,Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
		if err!=nil {t.Fatal(err)}
		return token
	}
	tokens:=[]string{register("a@example.com"),register("b@example.com"),register("c@example.com")}
	incoming:=make(chan struct{},2)
	m,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:2},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){incoming<-struct{}{}})
	if err!=nil {t.Fatal(err)}
	origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err!=nil {t.Fatal(err)}
	h,err:=newWebSocketHandler(testLoginConfig(),registry,TrustedProxies{},origins,m.run)
	if err!=nil {t.Fatal(err)}
	finished:=make(chan struct{},3)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){h.ServeHTTP(w,r);finished<-struct{}{}}))
	defer server.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
	defer cancel()
	dial:=func(token string)*websocket.Conn {
		t.Helper()
		c,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https"),&websocket.DialOptions{HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}}})
		if err!=nil {t.Fatal(err)}
		return c
	}
	a,b:=dial(tokens[0]),dial(tokens[1])
	defer a.CloseNow()
	defer b.CloseNow()
	for _,conn:=range []*websocket.Conn{a,b}{
		if err:=conn.Write(ctx,websocket.MessageText,[]byte("probe"));err!=nil {t.Fatal(err)}
		select{case <-incoming:case <-ctx.Done():t.Fatal(ctx.Err())}
	}
	done:=make(chan error,1)
	go func(){done<-m.shutdown(ctx)}()
	for _,conn:=range []*websocket.Conn{a,b}{
		_,_,err:=conn.Read(ctx)
		if websocket.CloseStatus(err)!=4003 {t.Fatalf("expected shutdown code 4003: %v",err)}
	}
	select{case err:=<-done:if err!=nil {t.Fatal(err)};case <-ctx.Done():t.Fatal(ctx.Err())}
	// The index cannot be reopened by a handshake racing with shutdown.
	late:=dial(tokens[2])
	defer late.CloseNow()
	_,_,err=late.Read(ctx)
	if websocket.CloseStatus(err)!=4003 {t.Fatalf("late attachment: %v",err)}
	for i:=0;i<3;i++ {
		select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}
	}
	if err:=m.shutdown(ctx);err!=nil {t.Fatal("repeated shutdown:",err)}
}

func TestWebSocketShutdownDeadlineDoesNotClaimCompletion(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	s,token,err:=registry.Register(session.Identity{Email:"a@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	_,attachment,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=registry.ConfirmAttachment(attachment);err!=nil {t.Fatal(err)}
	m,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:1},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err!=nil {t.Fatal(err)}
	q,err:=newOutboundQueue(config.ResourceLimit{Value:1})
	if err!=nil {t.Fatal(err)}
	if !m.register(&activeWebSocket{identity:s,attachment:attachment,queue:q}){t.Fatal("attachment not registered")}
	parent,stop:=context.WithTimeout(t.Context(),5*time.Second)
	defer stop()
	ctx,cancel:=context.WithCancel(parent)
	defer cancel()
	done:=make(chan error,1)
	go func(){done<-m.shutdown(ctx)}()
	// No writer is installed in this fixture. Wait until shutdown seals
	// the queue, then expire the budget while terminal closure is pending.
	select {
	case _,ok:=<-q.messages:
		if ok {t.Fatal("unexpected message in empty queue")}
	case <-parent.Done():t.Fatal("shutdown never sealed queue")
	}
	select {
	case <-q.stopped:t.Fatal("graceful drain stopped before writer completion")
	default:
	}
	cancel()
	select {
	case err:=<-done:if !errors.Is(err,context.Canceled){t.Fatal("unfinished shutdown reported as complete")}
	case <-parent.Done():t.Fatal("shutdown ignored cancelled deadline")
	}
	if q.closeStatus()!=4003 {t.Fatal("shutdown signal missing")}
	if m.send(attachment,[]byte("late"))!=outboundUnavailable {t.Fatal("closing queue accepted data")}
	if m.closeSession(s.ID,4002) || q.closeStatus()!=4003 {t.Fatal("terminal reason changed")}
	m.unregister(attachment)
	if err:=m.shutdown(context.Background());err!=nil{t.Fatal(err)}
}

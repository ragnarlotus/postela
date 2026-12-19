package server

import (
	"context"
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

func TestWebSocketConnectionsTargetedCloseAndGeneration(t *testing.T) {
	registry,err:=session.NewRegistry(2)
	if err!=nil {t.Fatal(err)}
	register:=func(email string)(session.Session,string){
		t.Helper()
		s,token,err:=registry.Register(session.Identity{Email:email,Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",2,time.Minute,func()(int64,error){return 1,nil})
		if err!=nil {t.Fatal(err)}
		return s,token
	}
	a,tokenA:=register("a@example.com")
	b,tokenB:=register("b@example.com")
	incoming:=make(chan session.Connection,4)
	manager,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:4},func(_ context.Context,_ session.Session,attachment session.Connection,_ websocket.MessageType,_ []byte){
		incoming<-attachment
	})
	if err!=nil {t.Fatal(err)}
	origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err!=nil {t.Fatal(err)}
	h,err:=newWebSocketHandler(testLoginConfig(),registry,TrustedProxies{},origins,manager.run)
	if err!=nil {t.Fatal(err)}
	finished:=make(chan struct{},4)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){h.ServeHTTP(w,r);finished<-struct{}{}}))
	defer server.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
	defer cancel()
	connect:=func(token string,want session.ID)(*websocket.Conn,session.Connection){
		t.Helper()
		c,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https"),&websocket.DialOptions{HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}}})
		if err!=nil {t.Fatal(err)}
		t.Cleanup(func(){_=c.CloseNow()})
		if err:=c.Write(ctx,websocket.MessageText,[]byte("request"));err!=nil {t.Fatal(err)}
		select{
		case got:=<-incoming:if got.SessionID!=want {t.Fatal("incorrect session")};return c,got
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
		return nil,session.Connection{}
	}
	wait:=func(){t.Helper();select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}}
	ca,first:=connect(tokenA,a.ID)
	cb,other:=connect(tokenB,b.ID)
	_=ca.CloseNow()
	wait()
	ca,next:=connect(tokenA,a.ID)
	if first==next {t.Fatal("generation reused")}
	manager.unregister(first)
	if manager.send(first,[]byte("stale"))!=outboundUnavailable {t.Fatal("stale message reached replacement")}
	if manager.send(next,[]byte("fresh"))!=outboundAccepted {t.Fatal("replacement missing")}
	_,data,err:=ca.Read(ctx)
	if err!=nil||string(data)!="fresh"{t.Fatalf("replacement delivery: %q, %v",data,err)}
	registry.Invalidate(a.ID)
	if !manager.closeSession(a.ID,4002) {t.Fatal("targeted closure not signalled")}
	_,_,err=ca.Read(ctx)
	if websocket.CloseStatus(err)!=4002 {t.Fatalf("expected 4002: %v",err)}
	wait()
	if manager.send(next,[]byte("late"))!=outboundUnavailable {t.Fatal("closed connection retained")}
	if manager.send(other,[]byte("independent"))!=outboundAccepted {t.Fatal("other session affected")}
	_,data,err=cb.Read(ctx)
	if err!=nil||string(data)!="independent" {t.Fatalf("unrelated connection: %q, %v",data,err)}
	_=cb.CloseNow()
	wait()
}

func TestWebSocketConnectionsRejectRevokedAttachment(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	s,token,err:=registry.Register(session.Identity{Email:"a@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	_,attachment,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err=registry.ConfirmAttachment(attachment);err!=nil {t.Fatal(err)}
	registry.Invalidate(s.ID)
	manager,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:1},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err!=nil {t.Fatal(err)}
	q,err:=newOutboundQueue(config.ResourceLimit{Value:1})
	if err!=nil {t.Fatal(err)}
	if manager.register(&activeWebSocket{identity:s,attachment:attachment,queue:q}) {t.Fatal("revoked attachment published")}
}

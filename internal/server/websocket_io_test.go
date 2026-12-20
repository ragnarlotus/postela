package server

import (
	"context"
	"fmt"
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

func TestWebSocketIOBidirectionalAndReconnect(t *testing.T) {
	cfg := testLoginConfig()
	registry, err := session.NewRegistry(1)
	if err != nil { t.Fatal(err) }
	identity, token, err := registry.Register(session.Identity{
		Email: "user@example.com", Transport: session.TransportBearer, ProtocolVersion: protocol.Version,
	}, "password", 1, time.Minute, func() (int64, error) { return 1, nil })
	if err != nil { t.Fatal(err) }
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", nil)
	if err != nil { t.Fatal(err) }
	queues := make(chan *outboundQueue, 2)
	finished := make(chan struct{}, 2)
	received := make(chan string, 2)
	h, err := newWebSocketHandler(cfg, registry, TrustedProxies{}, origins,
		func(conn *websocket.Conn, who session.Session, _ session.Connection) {
			if who != identity { t.Error("incorrect session binding") }
			q, err := newOutboundQueue(config.ResourceLimit{Value: 4})
			if err != nil { t.Error(err); return }
			queues <- q
			runWebSocketIO(conn, q, func(_ context.Context, kind websocket.MessageType, data []byte) {
				if kind != websocket.MessageText { t.Error("incorrect incoming message type") }
				received <- string(data)
				if q.enqueue([]byte(`{"type":"response"}`)) != outboundAccepted {
					t.Error("response enqueue failed")
				}
			})
		})
	if err != nil { t.Fatal(err) }
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w,r)
		finished <- struct{}{}
	}))
	defer server.Close()
	ctx,cancel := context.WithTimeout(context.Background(),15*time.Second)
	defer cancel()
	url := "wss"+strings.TrimPrefix(server.URL,"https")
	var previous *outboundQueue
	for i:=0;i<2;i++ {
		conn,_,err := websocket.Dial(ctx,url,&websocket.DialOptions{
			HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization":{"Bearer "+token}},
		})
		if err != nil { t.Fatal(err) }
		defer conn.CloseNow()
		var q *outboundQueue
		select { case q = <-queues: case <-ctx.Done(): t.Fatal(ctx.Err()) }
		if q == previous { t.Fatal("outbound queue reused across attachments") }
		previous = q
		// A notification can be delivered before the client sends a request.
		if q.enqueue([]byte(`{"type":"info"}`)) != outboundAccepted { t.Fatal("notification enqueue failed") }
		kind,data,err := conn.Read(ctx)
		if err != nil || kind != websocket.MessageText || string(data) != `{"type":"info"}` {
			t.Fatalf("notification: %v, %q, %v",kind,data,err)
		}
		if err := conn.Write(ctx,websocket.MessageText,[]byte(`{"type":"request"}`)); err != nil { t.Fatal(err) }
		kind,data,err = conn.Read(ctx)
		if err != nil || kind != websocket.MessageText || string(data) != `{"type":"response"}` {
			t.Fatalf("response: %v, %q, %v",kind,data,err)
		}
		select {
		case message:=<-received: if message!=`{"type":"request"}` {t.Fatal("incorrect received message")}
		case <-ctx.Done(): t.Fatal(ctx.Err())
		}
		_ = conn.CloseNow()
		select { case <-finished: case <-ctx.Done(): t.Fatal(ctx.Err()) }
		if q.enqueue([]byte("late")) != outboundUnavailable { t.Fatal("disconnected queue still accepts messages") }
		if got,err:=registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil||got!=identity{
			t.Fatal("connection loss invalidated the authenticated session")
		}
	}
}

func TestWebSocketIOSaturationSends1011(t *testing.T) {
	cfg:=testLoginConfig()
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	identity,token,err:=registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err!=nil {t.Fatal(err)}
	// Fill the queue before the writer starts to exercise deterministic
	// saturation rather than depending on operating system socket buffers.
	finished:=make(chan error,1)
	h,err:=newWebSocketHandler(cfg,registry,TrustedProxies{},origins,
		func(conn *websocket.Conn,_ session.Session,_ session.Connection){
			q,err:=newOutboundQueue(config.ResourceLimit{Value:1})
			if err!=nil {finished<-err;return}
			if q.enqueue([]byte("queued"))!=outboundAccepted || q.enqueue([]byte("overflow"))!=outboundSaturated {
				finished<-fmt.Errorf("saturation fixture failed");return
			}
			runWebSocketIO(conn,q,func(context.Context,websocket.MessageType,[]byte){t.Error("dispatch after saturation")})
		})
	if err!=nil {t.Fatal(err)}
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		h.ServeHTTP(w,r)
		finished<-nil
	}))
	defer server.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
	defer cancel()
	conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https"),&websocket.DialOptions{
		HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
	})
	if err!=nil {t.Fatal(err)}
	defer conn.CloseNow()
	_,_,err=conn.Read(ctx)
	if websocket.CloseStatus(err)!=websocket.StatusInternalError {t.Fatalf("expected 1011 without queued data, got %v",err)}
	select {
	case err:=<-finished:if err!=nil {t.Fatal(err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
	if got,err:=registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil||got!=identity{
		t.Fatal("saturation invalidated session")
	}
	_,attachment,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal("saturation prevented reconnection",err)}
	registry.CancelAttachment(attachment)
}

func TestWebSocketIOGracefulDrainSendsAcceptedMessagesBeforeClose(t *testing.T) {
	finished := make(chan error,1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		conn,err:=websocket.Accept(w,r,nil)
		if err!=nil {finished<-err;return}
		defer conn.CloseNow()
		q,err:=newOutboundQueue(config.ResourceLimit{Value:2})
		if err!=nil {finished<-err;return}
		// Seal two queued messages before the writer starts. This ensures
		// the test cannot pass just because the writer happened to be fast.
		if q.enqueue([]byte("response one"))!=outboundAccepted ||
			q.enqueue([]byte("response two"))!=outboundAccepted || !q.requestDrain(4003) {
			finished<-fmt.Errorf("graceful drain fixture failed")
			return
		}
		runWebSocketIO(conn,q,func(context.Context,websocket.MessageType,[]byte){
			t.Error("dispatched application data after queue was sealed")
		})
		finished<-nil
	}))
	defer server.Close()
	ctx,cancel:=context.WithTimeout(t.Context(),10*time.Second)
	defer cancel()
	conn,_,err:=websocket.Dial(ctx,"ws"+strings.TrimPrefix(server.URL,"http"),nil)
	if err!=nil {t.Fatal(err)}
	defer conn.CloseNow()
	for _, want:=range []string{"response one","response two"} {
		kind,data,err:=conn.Read(ctx)
		if err!=nil || kind!=websocket.MessageText || string(data)!=want {
			t.Fatalf("before close: %v %q %v; want %q",kind,data,err,want)
		}
	}
	_,_,err=conn.Read(ctx)
	if websocket.CloseStatus(err)!=4003 {t.Fatalf("expected shutdown close after messages: %v",err)}
	select {
	case err:=<-finished:if err!=nil {t.Fatal(err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
}

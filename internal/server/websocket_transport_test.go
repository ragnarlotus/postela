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

func TestWebSocketShutdownForcesUnresponsiveTransport(t *testing.T) {
	for _, secure := range []bool{false,true} {
		t.Run(map[bool]string{false:"proxy",true:"TLS"}[secure],func(t *testing.T){
			registry,err:=session.NewRegistry(1)
			if err!=nil {t.Fatal(err)}
			_,token,err:=registry.Register(session.Identity{Email:"a@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
			if err!=nil {t.Fatal(err)}
			received:=make(chan struct{},1)
			m,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:2},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){received<-struct{}{}})
			if err!=nil {t.Fatal(err)}
			origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
			if err!=nil {t.Fatal(err)}
			proxies,err:=NewTrustedProxies([]string{"127.0.0.1"})
			if err!=nil {t.Fatal(err)}
			h,err:=newWebSocketHandler(testLoginConfig(),registry,proxies,origins,m.run)
			if err!=nil {t.Fatal(err)}
			server:=httptest.NewUnstartedServer(m.trackHTTP(h))
			if secure {server.StartTLS()}else{server.Start()}
			defer server.Close()
			ctx,cancel:=context.WithTimeout(context.Background(),12*time.Second)
			defer cancel()
			url:="ws"+strings.TrimPrefix(server.URL,"http")
			options:=&websocket.DialOptions{HTTPClient:server.Client(),HTTPHeader:http.Header{
				"Authorization":{"Bearer "+token},"X-Forwarded-Proto":{"https"},
			}}
			conn,_,err:=websocket.Dial(ctx,url,options)
			if err!=nil {t.Fatal(err)}
			defer conn.CloseNow()
			if err:=conn.Write(ctx,websocket.MessageText,[]byte("probe"));err!=nil {t.Fatal(err)}
			select{case <-received:case <-ctx.Done():t.Fatal(ctx.Err())}
			// Deliberately never read the close frame or acknowledge it.
			// The library's own close wait is five seconds. The service
			// must be able to interrupt it well before that.
			deadline,stop:=context.WithTimeout(ctx,100*time.Millisecond)
			defer stop()
			if err:=m.shutdown(deadline);!errors.Is(err,context.DeadlineExceeded){
				t.Fatalf("unresponsive client did not exhaust shutdown deadline: %v",err)
			}
			wait,end:=context.WithTimeout(ctx,2*time.Second)
			defer end()
			if err:=m.shutdown(wait);err!=nil {t.Fatalf("forced transport did not release handler: %v",err)}
			_,resp,err:=websocket.Dial(ctx,url,options)
			if err==nil||resp==nil||resp.StatusCode!=http.StatusServiceUnavailable {
				t.Fatal("late request entered stopped WebSocket handler")
			}
		})
	}
}

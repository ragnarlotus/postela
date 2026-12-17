package server

import (
	"bytes"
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

func TestSessionWebSocketHandshake(t *testing.T) {
	registry, err := session.NewRegistry(10)
	if err != nil { t.Fatal(err) }
	proxies, err := NewTrustedProxies(nil)
	if err != nil { t.Fatal(err) }
	origins, err := NewAllowedOrigins("https://mail.example.test:8443", []string{"https://mail.example.test:9443"})
	if err != nil { t.Fatal(err) }
	register := func(transport session.Transport, revision int64, window time.Duration)(session.Session,string){
		t.Helper()
		s, token, err := registry.Register(session.Identity{Email:"user@example.com",Transport:transport,ProtocolVersion:revision},
			"password",10,window,func()(int64,error){return 1,nil})
		if err != nil {t.Fatal(err)}
		return s,token
	}
	identity, cookie := register(session.TransportCookie,protocol.Version,time.Minute)
	native, bearer := register(session.TransportBearer,protocol.Version,time.Minute)
	_, incompatible := register(session.TransportCookie,protocol.Version+1,time.Minute)
	_, expired := register(session.TransportCookie,protocol.Version,time.Nanosecond)
	revoked, revokedToken := register(session.TransportCookie,protocol.Version,time.Minute)
	registry.Invalidate(revoked.ID)
	attached := make(chan session.Session, 8)
	detached := make(chan session.Connection, 8)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		conn, who, attachment, err := acceptSessionWebSocket(w,r,registry,proxies,origins,testLoginConfig())
		if err != nil {return}
		defer func(){
			_ = conn.CloseNow()
			registry.Detach(attachment,time.Minute)
			detached <- attachment
		}()
		attached <- who
		ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
		defer cancel()
		_,_,_ = conn.Read(ctx)
	}))
	defer s.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),20*time.Second)
	defer cancel()
	wsURL:="wss"+strings.TrimPrefix(s.URL,"https")+"/ws"
	cookieHeader:=func(token string) http.Header {
		return http.Header{"Cookie":{sessionCookieName+"="+token},"Origin":{"https://mail.example.test:9443"}}
	}
	dial:=func(url string,headers http.Header,subprotocols []string)(*websocket.Conn,*http.Response,error){
		return websocket.Dial(ctx,url,&websocket.DialOptions{HTTPClient:s.Client(),HTTPHeader:headers,Subprotocols:subprotocols})
	}
	reject:=func(url string,headers http.Header,subprotocols []string){
		t.Helper()
		conn,resp,err:=dial(url,headers,subprotocols)
		if conn!=nil {_=conn.CloseNow()}
		if err==nil||resp==nil||resp.StatusCode!=http.StatusForbidden {
			t.Fatalf("invalid handshake not rejected: %v, %v",resp,err)
		}
	}
	reject(wsURL,nil,nil)
	reject(wsURL+"?token="+cookie,nil,nil)
	reject(wsURL,nil,[]string{cookie})
	reject(wsURL,cookieHeader(incompatible),nil)
	reject(wsURL,cookieHeader(expired),nil)
	reject(wsURL,cookieHeader(revokedToken),nil)
	reject(wsURL,cookieHeader(bearer),nil)
	reject(wsURL,http.Header{"Authorization":{"Bearer "+cookie}},nil)
	conflict:=cookieHeader(cookie)
	conflict.Set("Authorization","Bearer "+cookie)
	reject(wsURL,conflict,nil)
	wrongOrigin:=cookieHeader(cookie)
	wrongOrigin.Set("Origin","https://mail.example.test:9555")
	reject(wsURL,wrongOrigin,nil)

	// A malformed upgrade must cancel its reservation, not occupy the
	// session or change its eligibility for an immediately valid upgrade.
	req,err:=http.NewRequestWithContext(ctx,http.MethodGet,s.URL+"/ws",nil)
	if err!=nil {t.Fatal(err)}
	req.Header=cookieHeader(cookie)
	resp,err:=s.Client().Do(req)
	if err!=nil {t.Fatal(err)}
	resp.Body.Close()
	if resp.StatusCode==http.StatusSwitchingProtocols || resp.StatusCode==http.StatusOK {
		t.Fatal("malformed upgrade accepted")
	}

	connect:=func(headers http.Header,want session.Session)*websocket.Conn{
		t.Helper()
		conn,_,err:=dial(wsURL,headers,nil)
		if err!=nil {t.Fatal(err)}
		select{
		case got:=<-attached:if got!=want {t.Fatal("wrong session bound")}
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
		return conn
	}
	disconnect:=func(conn *websocket.Conn) session.Connection {
		t.Helper()
		_ = conn.CloseNow()
		select{
		case got:=<-detached:return got
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
		return session.Connection{}
	}
	conn:=connect(cookieHeader(cookie),identity)
	reject(wsURL,cookieHeader(cookie),nil)
	first:=disconnect(conn)
	conn=connect(cookieHeader(cookie),identity)
	if registry.Detach(first,time.Minute) {t.Fatal("stale connection detached replacement")}
	second:=disconnect(conn)
	if second.Generation==first.Generation {t.Fatal("reconnection reused attachment generation")}
	conn=connect(http.Header{"Authorization":{"Bearer "+bearer}},native)
	disconnect(conn)
	if len(registry.AccountSessions(1))!=3 {
		t.Fatal("handshakes changed valid session count")
	}
}

func TestSessionWebSocketTrustedProxy(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	identity,token,err:=registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	proxies,err:=NewTrustedProxies([]string{"127.0.0.1"})
	if err!=nil {t.Fatal(err)}
	origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err!=nil {t.Fatal(err)}
	attached:=make(chan error,1)
	done:=make(chan struct{})
	s:=httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		conn,who,attachment,err:=acceptSessionWebSocket(w,r,registry,proxies,origins,testLoginConfig())
		if err!=nil {return}
		defer func(){_=conn.CloseNow();registry.Detach(attachment,time.Minute);close(done)}()
		if who!=identity {attached<-fmt.Errorf("wrong session");return}
		attached<-nil
		ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
		defer cancel()
		_,_,_=conn.Read(ctx)
	}))
	defer s.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	url:="ws"+strings.TrimPrefix(s.URL,"http")
	headers:=http.Header{"Authorization":{"Bearer "+token},"X-Forwarded-Proto":{"http"}}
	c,resp,err:=websocket.Dial(ctx,url,&websocket.DialOptions{HTTPHeader:headers})
	if c!=nil {_=c.CloseNow()}
	if err==nil||resp==nil||resp.StatusCode!=403 {t.Fatal("non-HTTPS proxy connection accepted")}
	headers.Set("X-Forwarded-Proto","https")
	c,_,err=websocket.Dial(ctx,url,&websocket.DialOptions{HTTPHeader:headers})
	if err!=nil {t.Fatal(err)}
	defer c.CloseNow()
	select{
	case err:=<-attached:if err!=nil {t.Fatal(err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
	_=c.CloseNow()
	select{case <-done:case <-ctx.Done():t.Fatal(ctx.Err())}
}

func TestSessionWebSocketDerivedReadLimit(t *testing.T) {
	registry, err := session.NewRegistry(1)
	if err != nil { t.Fatal(err) }
	identity, token, err := registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err != nil { t.Fatal(err) }
	proxies, err := NewTrustedProxies(nil)
	if err != nil { t.Fatal(err) }
	origins, err := NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err != nil { t.Fatal(err) }
	cfg := testLoginConfig()
	cfg.Composition.MaxMessageSize = config.ResourceLimit{Value:51} // ceil(63.75) = 64
	finished := make(chan error, 2)
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		conn, who, attachment, err := acceptSessionWebSocket(w,r,registry,proxies,origins,cfg)
		if err != nil { finished <- err; return }
		defer func(){ _=conn.CloseNow(); registry.Detach(attachment,time.Minute) }()
		ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
		defer cancel()
		typ, data, err := conn.Read(ctx)
		if err != nil || who != identity || typ != websocket.MessageText || len(data) != 64 {
			finished <- fmt.Errorf("message at exact limit rejected: %d bytes, %v",len(data),err)
			return
		}
		_,_,err = conn.Read(ctx)
		if err == nil { finished <- fmt.Errorf("oversized message accepted"); return }
		// The library sends 1009 before returning the read failure.
		// Detach without revoking the authenticated session.
		registry.Detach(attachment,time.Minute)
		finished <- nil
	}))
	defer s.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(s.URL,"https"),&websocket.DialOptions{
		HTTPClient:s.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+token}},
	})
	if err != nil { t.Fatal(err) }
	defer conn.CloseNow()
	if err:=conn.Write(ctx,websocket.MessageText,bytes.Repeat([]byte("x"),64));err!=nil {t.Fatal(err)}
	if err:=conn.Write(ctx,websocket.MessageText,bytes.Repeat([]byte("x"),65));err!=nil {t.Fatal(err)}
	_,_,err=conn.Read(ctx)
	if websocket.CloseStatus(err)!=websocket.StatusMessageTooBig { t.Fatalf("expected 1009: %v",err) }
	select{
	case err:=<-finished:if err!=nil {t.Fatal(err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
	if got,err:=registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil||got!=identity{
		t.Fatal("oversized message invalidated the session")
	}
	_, attachment, err := registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal("oversized message prevented reconnection",err)}
	registry.CancelAttachment(attachment)
}

func TestSessionWebSocketRejectsUnresolvedReadLimit(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	_,token,err:=registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	proxies,err:=NewTrustedProxies(nil)
	if err!=nil {t.Fatal(err)}
	origins,err:=NewAllowedOrigins("https://mail.example.test:8443",nil)
	if err!=nil {t.Fatal(err)}
	cfg:=testLoginConfig()
	cfg.Composition.MaxMessageSize=config.ResourceLimit{Automatic:true}
	req:=httptest.NewRequest(http.MethodGet,"https://mail.example.test:8443/ws",nil)
	req.Header.Set("Authorization","Bearer "+token)
	rec:=httptest.NewRecorder()
	conn,_,_,err:=acceptSessionWebSocket(rec,req,registry,proxies,origins,cfg)
	if err==nil||conn!=nil||rec.Code!=http.StatusInternalServerError {
		t.Fatal("unresolved read limit accepted")
	}
	_,attachment,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal("failed limit validation occupied the session",err)}
	registry.CancelAttachment(attachment)
}

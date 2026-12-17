package websocketprobe

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// Probe the transport APIs without introducing the candidate dependency into
// the checked-in module graph. The real server retains its own auth, exact
// Origin policy, session registry, queues, and lifecycle.
const origin = "https://frontend.example.test:9443"

func endpoint(t *testing.T, run func(*websocket.Conn)) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Deliberately validate before upgrading, including a different origin.
		// This fixture is not the Postela authentication implementation.
		if r.Header.Get("Authorization") != "Bearer probe-token" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("Origin") != origin {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{origin}})
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.CloseNow()
		run(conn)
	}))
}

func dial(t *testing.T, ctx context.Context, s *httptest.Server, token, from string) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	return websocket.Dial(ctx, "wss"+strings.TrimPrefix(s.URL, "https"), &websocket.DialOptions{
		HTTPClient: s.Client(),
		HTTPHeader: http.Header{"Authorization": {"Bearer "+token}, "Origin": {from}},
	})
}

func TestHandshakeAndBidirectionalText(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	s := endpoint(t, func(c *websocket.Conn) {
		// Read and write independently, as required by the approved design.
		written := make(chan error, 1)
		go func(){ written <- c.Write(ctx, websocket.MessageText, []byte(`{"type":"info"}`)) }()
		typ, data, err := c.Read(ctx)
		if err != nil || typ != websocket.MessageText || string(data) != `{"type":"request"}` {
			done <- fmt.Errorf("server read: type %v, %q, %v", typ, data, err)
			return
		}
		done <- <-written
		_ = c.Close(websocket.StatusNormalClosure, "")
	})
	defer s.Close()
	for _, tc := range []struct{token, from string}{
		{"wrong",origin}, {"probe-token","https://frontend.example.test:8443"},
	} {
		c, resp, err := dial(t,ctx,s,tc.token,tc.from)
		if c != nil { _ = c.CloseNow() }
		if err == nil || resp == nil || resp.StatusCode != 403 {
			t.Fatalf("rejected handshake: %v, %v",resp,err)
		}
	}
	c, _, err := dial(t,ctx,s,"probe-token",origin)
	if err != nil {t.Fatal(err)}
	defer c.CloseNow()
	if err := c.Write(ctx,websocket.MessageText,[]byte(`{"type":"request"}`));err!=nil {t.Fatal(err)}
	typ,data,err := c.Read(ctx)
	if err != nil || typ != websocket.MessageText || string(data)!=`{"type":"info"}` {
		t.Fatalf("client read: %v %q %v",typ,data,err)
	}
	select {
	case err:=<-done: if err!=nil {t.Fatal(err)}
	case <-ctx.Done(): t.Fatal(ctx.Err())
	}
	_,_,err=c.Read(ctx)
	if websocket.CloseStatus(err)!=websocket.StatusNormalClosure {t.Fatalf("close: %v",err)}
}

func TestCloseCodes(t *testing.T) {
	for _, code := range []websocket.StatusCode{4001,4002,4003,websocket.StatusInternalError} {
		t.Run(fmt.Sprint(code),func(t *testing.T){
			ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
			defer cancel()
			done:=make(chan error,1)
			s:=endpoint(t,func(c *websocket.Conn){done<-c.Close(code,"probe")})
			defer s.Close()
			c,_,err:=dial(t,ctx,s,"probe-token",origin)
			if err!=nil {t.Fatal(err)}
			defer c.CloseNow()
			_,_,err=c.Read(ctx)
			if websocket.CloseStatus(err)!=code {t.Fatalf("close code: %v",err)}
			select {
			case err:=<-done: if err!=nil {t.Fatal(err)}
			case <-ctx.Done():t.Fatal(ctx.Err())
			}
		})
	}
}

func TestIncomingMessageLimit(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	done:=make(chan error,1)
	s:=endpoint(t,func(c *websocket.Conn){
		c.SetReadLimit(64)
		typ,data,err:=c.Read(ctx)
		if err!=nil || typ!=websocket.MessageText || len(data)!=64 {
			done<-fmt.Errorf("exact limit rejected: %d bytes, %v",len(data),err)
			return
		}
		_,_,err=c.Read(ctx)
		if err==nil {done<-errors.New("oversized message accepted");return}
		done<-nil
	})
	defer s.Close()
	c,_,err:=dial(t,ctx,s,"probe-token",origin)
	if err!=nil {t.Fatal(err)}
	defer c.CloseNow()
	if err=c.Write(ctx,websocket.MessageText,bytes.Repeat([]byte("x"),64));err!=nil {t.Fatal(err)}
	if err=c.Write(ctx,websocket.MessageText,bytes.Repeat([]byte("x"),65));err!=nil {t.Fatal(err)}
	_,_,err=c.Read(ctx)
	if websocket.CloseStatus(err)!=websocket.StatusMessageTooBig {t.Fatalf("oversized close: %v",err)}
	select {
	case err:=<-done:if err!=nil {t.Fatal(err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
}

func TestReadCancellation(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	done:=make(chan error,1)
	s:=endpoint(t,func(c *websocket.Conn){
		readCtx,stop:=context.WithCancel(ctx)
		stop()
		_,_,err:=c.Read(readCtx)
		done<-err
	})
	defer s.Close()
	c,_,err:=dial(t,ctx,s,"probe-token",origin)
	if err!=nil {t.Fatal(err)}
	defer c.CloseNow()
	select {
	case err:=<-done:if !errors.Is(err,context.Canceled){t.Fatalf("read cancellation: %v",err)}
	case <-ctx.Done():t.Fatal(ctx.Err())
	}
}

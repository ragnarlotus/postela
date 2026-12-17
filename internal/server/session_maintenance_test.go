package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestSessionMaintenanceReleasesExpiredSessions(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	db := openLoginTestDB(t)
	s, err := newHTTPService(ctx, cfg, db, slog.New(slog.NewJSONHandler(io.Discard,nil)), time.Second,
		func(ctx context.Context, _, _ string) (*imapclient.Client,error) { return loginTestMonitor(t,ctx) },
		func(session.Session,*imapclient.Client){},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){},
		func()bool{return false})
	if err != nil {t.Fatal(err)}
	defer func(){cancel();s.supervisor.workers.Wait()}()
	req:=protocol.LoginRequest{Password:"password",SessionTransport:"bearer",ProtocolVersion:protocol.Version}
	login:=func(email string)(session.Session,string){
		t.Helper()
		who,token,err:=registerTestMonitoredLogin(ctx,db,cfg,s.registry,s.lifecycle,s.monitors,email,req,time.Now(),
			func(ctx context.Context)(*imapclient.Client,error){return loginTestMonitor(t,ctx)},s.supervisor)
		if err!=nil {t.Fatal(err)}
		return who,token
	}
	first,firstToken:=login("user@example.com")
	second,secondToken:=login("user@example.com")
	other,otherToken:=login("other@example.com")
	initial,ok:=s.monitors.Snapshot(first.Email)
	if !ok {t.Fatal("missing account monitor")}
	_,otherAttachment,err:=s.registry.ReserveAttachment(otherToken,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=s.registry.ConfirmAttachment(otherAttachment);err!=nil {t.Fatal(err)}
	expire:=func(token string){
		t.Helper()
		_,a,err:=s.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
		if err!=nil {t.Fatal(err)}
		if err:=s.registry.ConfirmAttachment(a);err!=nil {t.Fatal(err)}
		if !s.registry.Detach(a,time.Nanosecond){t.Fatal("detach failed")}
	}
	expire(firstToken)
	expired:=make(chan []session.Session,4)
	done:=make(chan error,1)
	go func(){done<-s.runSessionMaintenance(ctx,time.Millisecond,func(items []session.Session){expired<-items})}()
	defer func(){cancel(); select{case <-done:case <-time.After(time.Second):t.Error("maintenance failed to stop")}}()
	waitExpired:=func(want session.Session){
		t.Helper()
		select {
		case got:=<-expired:if len(got)!=1 || got[0]!=want {t.Fatalf("incorrect expiration: %v",got)}
		case <-ctx.Done():t.Fatal(ctx.Err())
		}
	}
	waitExpired(first)
	current,ok:=s.monitors.Snapshot(first.Email)
	if !ok||current.Owner!=second.ID||current.Client!=initial.Client {t.Fatal("maintenance did not transfer monitor ownership")}
	expire(secondToken)
	waitExpired(second)
	if _,ok:=s.monitors.Snapshot(first.Email);ok {t.Fatal("final expired session retained monitor")}
	select {case <-initial.Client.Done():case <-ctx.Done():t.Fatal("monitor not closed")}
	if got,err:=s.registry.Lookup(otherToken,session.TransportBearer,protocol.Version);err!=nil||got!=other {t.Fatal("maintenance affected connected session")}
	if !s.registry.IsAttached(otherAttachment) {t.Fatal("maintenance detached active connection")}
	// Invalidated account sessions cannot be revived by reconnecting.
	for _,token:=range []string{firstToken,secondToken}{
		if _,_,err:=s.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession){t.Fatal("expired session accepted")}
	}
}

func TestSessionMaintenanceRejectsInvalidPolicy(t *testing.T) {
	s:=&httpService{}
	callback:=func([]session.Session){}
	if err:=s.runSessionMaintenance(context.Background(),0,callback);err==nil{t.Fatal("zero interval accepted")}
	if err:=s.runSessionMaintenance(context.Background(),time.Second,nil);err==nil{t.Fatal("missing cleanup callback accepted")}
	ctx,cancel:=context.WithCancel(context.Background())
	cancel()
	if err:=s.runSessionMaintenance(ctx,time.Second,callback);!errors.Is(err,context.Canceled){t.Fatal("cancelled worker did not stop")}
}

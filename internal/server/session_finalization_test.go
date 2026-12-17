package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestFinalizeSessionsAndMonitors(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	db:=openLoginTestDB(t)
	var retries atomic.Int32
	s,err:=newHTTPService(ctx,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),time.Second,
		func(context.Context,string,string)(*imapclient.Client,error){
			retries.Add(1)
			return nil,errors.New("unexpected recovery")
		},
		func(session.Session,*imapclient.Client){},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){},
		func()bool{return false})
	if err!=nil {t.Fatal(err)}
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
	_,attachment,err:=s.registry.ReserveAttachment(firstToken,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=s.registry.ConfirmAttachment(attachment);err!=nil {t.Fatal(err)}
	if !s.registry.Detach(attachment,time.Nanosecond){t.Fatal("detach failed")}
	// Retain the remaining session awaiting its first attachment.
	if err:=s.registry.SetInitialPreferenceDiagnostics(second.ID,session.InitialPreferenceDiagnostics{PageSizeUnavailable:true});err!=nil {t.Fatal(err)}
	initial,ok:=s.monitors.Snapshot(first.Email)
	if !ok {t.Fatal("missing shared monitor")}
	independent,ok:=s.monitors.Snapshot(other.Email)
	if !ok {t.Fatal("missing independent monitor")}
	// Stop all producers before finalizing shared state.
	cancel()
	s.supervisor.workers.Wait()
	removed,err:=s.finalizeSessions()
	if err!=nil {t.Fatal(err)}
	want:=map[session.ID]bool{first.ID:true,second.ID:true,other.ID:true}
	if len(removed)!=len(want){t.Fatalf("removed %d sessions",len(removed))}
	for _,who:=range removed{
		if !want[who.ID] {t.Fatal("unexpected session")}
		delete(want,who.ID)
		if _,err:=s.registry.Password(who.ID);!errors.Is(err,session.ErrInvalidSession){t.Fatal("credential retained")}
	}
	for _,token:=range []string{firstToken,secondToken,otherToken}{
		if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession){t.Fatal("valid token after finalization")}
	}
	for _,email:=range []string{first.Email,other.Email}{
		if _,ok:=s.monitors.Snapshot(email);ok {t.Fatal("monitor retained")}
	}
	for _,monitor:=range []*imapclient.Client{initial.Client,independent.Client}{
		select{case <-monitor.Done():case <-time.After(time.Second):t.Fatal("monitor not closed")}
	}
	if err:=initial.WaitRecovery(context.Background());err==nil {t.Fatal("retired generation reported successful recovery")}
	if err:=independent.WaitRecovery(context.Background());err==nil {t.Fatal("retired independent generation reported successful recovery")}
	if retries.Load()!=0 {t.Fatal("shutdown started recovery")}
	if removed,err:=s.finalizeSessions();err!=nil||len(removed)!=0 {t.Fatal("repeated finalization failed",err)}
}

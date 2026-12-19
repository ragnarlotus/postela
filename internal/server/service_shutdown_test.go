package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestServiceShutdownFinalizesOnlyAfterDrain(t *testing.T) {
	for _,fail:=range []bool{false,true} {
		name:="success"
		if fail {name="deadline"}
		t.Run(name,func(t *testing.T){
			parent,cancel:=context.WithTimeout(context.Background(),10*time.Second)
			defer cancel()
			cfg:=testHTTPServiceConfig()
			cfg.Server.ShutdownTimeoutSeconds=1
			db:=openLoginTestDB(t)
			s,err:=newHTTPService(parent,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),
				func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected recovery")},
				func(session.Session,*imapclient.Client){},
				func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){},
				func()bool{return true})
			if err!=nil {t.Fatal(err)}
			defer func(){s.cancelWorkers();s.supervisor.workers.Wait()}()
			backups := testRuntimeBackups(t, db)
			if err:=s.startRuntimeMaintenance(backups, 24*time.Hour, func([]session.Session){});err!=nil {t.Fatal(err)}
			if err:=s.startRuntimeMaintenance(backups, 24*time.Hour, func([]session.Session){});err==nil {t.Fatal("duplicate maintenance accepted")}
			req:=protocol.LoginRequest{Password:"password",SessionTransport:"bearer",ProtocolVersion:protocol.Version}
			who,token,err:=registerTestMonitoredLogin(parent,db,cfg,s.registry,s.lifecycle,s.monitors,"user@example.com",req,time.Now(),
				func(ctx context.Context)(*imapclient.Client,error){return loginTestMonitor(t,ctx)},s.supervisor)
			if err!=nil {t.Fatal(err)}
			monitor,ok:=s.monitors.Snapshot(who.Email)
			if !ok {t.Fatal("missing monitor")}
			stopped:=false
			err=s.shutdown(&http.Server{Handler:s.router},func(){stopped=true},func(ctx context.Context)error{
				if !stopped {t.Error("operation admission not stopped")}
				if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil {t.Error("session revoked before drain")}
				if fail {<-ctx.Done();return ctx.Err()}
				return nil
			})
			if !errors.Is(s.workerCtx.Err(),context.Canceled){t.Fatal("workers not cancelled")}
			select {case <-s.maintenanceDone:case <-parent.Done():t.Fatal("maintenance did not stop")}
			if err:=s.startRuntimeMaintenance(backups, 24*time.Hour, func([]session.Session){});err==nil {t.Fatal("maintenance restarted after shutdown")}
			if fail {
				if !errors.Is(err,context.DeadlineExceeded){t.Fatalf("expected deadline, got %v",err)}
				if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);err!=nil {t.Fatal("failed drain finalized sessions")}
				if _,ok:=s.monitors.Snapshot(who.Email);!ok {t.Fatal("failed drain closed monitor")}
				// The simulated operation has returned. Explicit test cleanup
				// can now safely release the remaining resources.
				s.registry.WaitExpiration()
				s.supervisor.workers.Wait()
				if _,err:=s.finalizeSessions();err!=nil {t.Fatal(err)}
			} else {
				if err!=nil {t.Fatal(err)}
				if _,err:=s.registry.Lookup(token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession){t.Fatal("session retained")}
				if _,ok:=s.monitors.Snapshot(who.Email);ok {t.Fatal("monitor retained")}
			}
			select {case <-monitor.Client.Done():case <-parent.Done():t.Fatal("monitor transport remained open")}
		})
	}
}

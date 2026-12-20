package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestHTTPAdmissionDrainsAcceptedLogin(t *testing.T) {
	a:=newHTTPAdmission()
	entered:=make(chan struct{})
	release:=make(chan struct{})
	defer func(){ select{case <-release:default:close(release)} }()
	finished:=make(chan struct{})
	login:=a.login(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		close(entered)
		select{
		case <-release:w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():t.Error("graceful drain cancelled accepted login")
		}
	}))
	rec:=httptest.NewRecorder()
	go func(){defer close(finished);login.ServeHTTP(rec,httptest.NewRequest(http.MethodPost,"/login",nil))}()
	ctx,cancel:=context.WithTimeout(context.Background(),5*time.Second)
	defer cancel()
	select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
	a.stop()
	if a.accepting(){t.Fatal("admission not stopped")}
	late:=httptest.NewRecorder()
	login.ServeHTTP(late,httptest.NewRequest(http.MethodPost,"/login",nil))
	if late.Code!=503||late.Header().Get("Cache-Control")!="no-store" {t.Fatal("late login accepted")}
	select{case <-a.drained:t.Fatal("reported drain before handler completed");default:}
	close(release)
	if err:=a.stopAndWaitLogins(ctx);err!=nil {t.Fatal(err)}
	select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}
	if rec.Code!=200 {t.Fatal("accepted login did not finish")}
	if err:=a.stopAndWaitLogins(ctx);err!=nil {t.Fatal(err)}
}

func TestHTTPServiceStopsAdmissionAndCancelsLoginAtDeadline(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	db:=openLoginTestDB(t)
	var calls atomic.Int32
	s,err:=newHTTPService(ctx,cfg,db,slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){t.Error("unexpected monitoring admission");return nil,errors.New("unexpected monitor")},
		func(session.Session,*imapclient.Client){},
		func(context.Context,session.Session,session.Connection,protocol.ClientRequest){},
		func()bool{return true})
	if err!=nil {t.Fatal(err)}
	defer func(){cancel();s.supervisor.workers.Wait()}()
	entered:=make(chan struct{})
	cancelled:=make(chan struct{})
	s.login.authenticate=func(ctx context.Context,_ config.ResolvedMailServer,_ string,_ *imapclient.UnilateralDataHandler)(*imapclient.Client,error){
		calls.Add(1)
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return nil,ctx.Err()
	}
	finished:=make(chan struct{})
	go func(){
		defer close(finished)
		s.router.ServeHTTP(httptest.NewRecorder(),httpsLoginRequest(validLoginJSON))
	}()
	select{case <-entered:case <-ctx.Done():t.Fatal(ctx.Err())}
	s.admission.stop()
	for _,path:=range []string{"/ws","/health/ready","/health/live"} {
		rec:=httptest.NewRecorder()
		s.router.ServeHTTP(rec,httptest.NewRequest(http.MethodGet,"https://mail.example.test:8443"+path,nil))
		want:=http.StatusServiceUnavailable
		if path=="/health/live"{want=http.StatusOK}
		if rec.Code!=want{t.Fatalf("%s: got %d want %d",path,rec.Code,want)}
	}
	rec:=httptest.NewRecorder()
	s.router.ServeHTTP(rec,httpsLoginRequest(validLoginJSON))
	if rec.Code!=http.StatusServiceUnavailable || calls.Load()!=1 {t.Fatal("new login reached authentication")}
	deadline,stop:=context.WithCancel(ctx)
	stop()
	if err:=s.admission.stopAndWaitLogins(deadline);!errors.Is(err,context.Canceled){t.Fatal("unfinished drain reported as complete")}
	select{case <-cancelled:case <-ctx.Done():t.Fatal("login was not cancelled")}
	if err:=s.admission.stopAndWaitLogins(ctx);err!=nil {t.Fatal(err)}
	select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}
	assertLoginRows(t,db,0,"SELECT COUNT(*) FROM accounts")
}

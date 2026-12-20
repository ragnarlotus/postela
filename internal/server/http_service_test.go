package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"crypto/tls"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	wireimap "github.com/kiliant/go-imap"
	"github.com/kiliant/go-imap/imapclient"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

const testProbeRequest = `{"type":"request","operation":"probe"}`

func testHTTPServiceConfig() config.Config {
	cfg:=testLoginConfig()
	cfg.Sessions.MaxSessions=config.ResourceLimit{Value:4}
	cfg.Sessions.MaxSessionsPerAccount=2
	cfg.Queues.MaxPendingResponses=config.ResourceLimit{Value:4}
	cfg.Authentication.MaxFailedAttemptsPerIP=3
	cfg.Authentication.AttemptWindowSeconds=600
	cfg.Authentication.BlockDurationSeconds=60
	interval,timeout:=int64(10),int64(1000)
	loginTimeout:=int64(1000)
	cfg.IMAP.LoginTimeoutMS=&loginTimeout
	cfg.IMAP.ReconnectIntervalMS=&interval
	cfg.IMAP.ReconnectTimeoutMS=&timeout
	cfg.Database.Backup.IntervalHours=24
	cfg.ClientPreferences.InactivityRetentionDays=30
	cfg.AccountPreferences.PageSize=50
	cfg.AccountPreferences.MessageFormat="html"
	cfg.AccountPreferences.Sort.By="date"
	cfg.AccountPreferences.Sort.Direction="desc"
	cfg.Mail.Domains["example.com"]=config.MailDomain{Default:true}
	return cfg
}

func TestHTTPServiceAssembly(t *testing.T) {
	ctx,cancel:=context.WithTimeout(context.Background(),15*time.Second)
	defer cancel()
	cfg:=testHTTPServiceConfig()
	db:=openLoginTestDB(t)
	logger:=slog.New(slog.NewJSONHandler(io.Discard,nil))
	var opened atomic.Int32
	var ready atomic.Bool
	workReady := make(chan operationWork,8)
	var dispatcher *operationDispatcher
	var service *httpService
	var err error
	service,err=newHTTPService(ctx,cfg,db,logger,
		func(ctx context.Context,_ string,_ string)(*imapclient.Client,error){
			opened.Add(1)
			return loginTestMonitorWithCapabilities(t,ctx,"IMAP4rev1","NOTIFY","CONDSTORE","ENABLE","SORT","SORT=DISPLAY","THREAD=REFS","MOVE")
		},
		func(session.Session,*imapclient.Client){},
		func(ctx context.Context,identity session.Session,a session.Connection,request protocol.ClientRequest){
			dispatcher.receive(ctx,identity,a,request)
		},ready.Load)
	if err!=nil {t.Fatal(err)}
	// Assemble a static probe definition; only the test goroutine executes
	// accepted work, simulating the future per-session executor.
	dispatcher,err=newOperationDispatcher(service.connections,logger,map[string]operationDefinition{
		"probe":{
			class:replaceableQuery,
			prepare:func(_ session.Session,_ session.Connection,params json.RawMessage)(operationHandler,*protocol.Result){
				if params!=nil {
					var object map[string]json.RawMessage
					if json.Unmarshal(params,&object)!=nil || len(object)!=0 {
						return nil,&protocol.Result{Type:"error",Code:protocol.ResultCodes{"invalid-params"}}
					}
				}
				return func(context.Context) protocol.Result {return protocol.Result{Type:"success",Data:"probe"}},nil
			},
		},
	},func(work operationWork){workReady<-work})
	if err!=nil {t.Fatal(err)}
	if service.login.imapTimeout!=time.Second {t.Fatal("login handler did not receive configured IMAP timeout")}
	defer func(){cancel();service.supervisor.workers.Wait()}()
	if opened.Load()!=0 {t.Fatal("construction contacted IMAP")}
	service.login.authenticate=func(ctx context.Context,_ config.ResolvedMailServer,_ string,_ *imapclient.UnilateralDataHandler)(*imapclient.Client,error){
		return loginTestMonitor(t,ctx)
	}
	service.login.validateCapabilities=func(*imapclient.Client)error{return nil}
	service.login.listInventory=func(context.Context,*imapclient.Client)([]*wireimap.ListData,error){
		return []*wireimap.ListData{{Mailbox:"Sent",Attrs:[]wireimap.MailboxAttr{`\Sent`}}},nil
	}
	checkReady:=func(want int){
		t.Helper()
		rec:=httptest.NewRecorder()
		service.router.ServeHTTP(rec,httptest.NewRequest(http.MethodGet,"https://mail.example.test:8443/health/ready",nil))
		if rec.Code!=want {t.Fatalf("readiness = %d, want %d",rec.Code,want)}
	}
	checkReady(http.StatusServiceUnavailable)
	ready.Store(true)
	checkReady(http.StatusOK)
	rec:=httptest.NewRecorder()
	service.router.ServeHTTP(rec,httpsLoginRequest(`{"email":"user","password":"password","protocol_version":1,"session_transport":"bearer"}`))
	if rec.Code!=http.StatusOK {t.Fatalf("login: %d %s",rec.Code,rec.Body.String())}
	var login protocol.LoginResponse
	if err:=json.Unmarshal(rec.Body.Bytes(),&login);err!=nil||login.Token=="" {t.Fatal("missing credential",err)}
	if opened.Load()!=1 {t.Fatal("login did not use shared supervisor")}
	ended := make(chan struct{}, 2)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service.router.ServeHTTP(w,r)
		ended <- struct{}{}
	}))
	defer server.Close()
	connect := func() *websocket.Conn {
		t.Helper()
		conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https")+"/ws",&websocket.DialOptions{
			HTTPClient:server.Client(),HTTPHeader:http.Header{"Authorization":{"Bearer "+login.Token}},
		})
		if err!=nil {t.Fatal(err)}
		t.Cleanup(func(){_ = conn.CloseNow()})
		return conn
	}
	readCapabilities := func(conn *websocket.Conn) protocol.SessionCapabilities {
		t.Helper()
		_,data,err := conn.Read(ctx)
		if err != nil {t.Fatal(err)}
		var event protocol.SessionCapabilitiesEvent
		if err := json.Unmarshal(data,&event); err != nil || event.Type != "session_capabilities" {
			t.Fatalf("missing initial capabilities: %s (%v)",data,err)
		}
		return event.Data
	}
	conn := connect()
	defer conn.CloseNow()
	capabilities := readCapabilities(conn)
	if !capabilities.MessagesList.Threading || !capabilities.Messages.Move || capabilities.Messages.PermanentDelete ||
		capabilities.MessagesList.Sort.Default == nil || *capabilities.MessagesList.Sort.Default != (protocol.SortPreference{By:"date",Direction:"desc"}) {
		t.Fatal("initial capability projection does not reflect the authenticated monitor and default preferences")
	}
	_,data,err:=conn.Read(ctx)
	if err!=nil||!strings.Contains(string(data),`"code":"special-folder-unavailable"`) {t.Fatalf("missing initial warning: %s %v",data,err)}
	s,err:=service.registry.Lookup(login.Token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	write := func(body string) {
		t.Helper()
		if err:=conn.Write(ctx,websocket.MessageText,[]byte(body));err!=nil {t.Fatal(err)}
	}
	expectFailure := func(body,code string) {
		t.Helper()
		write(body)
		_,data,err := conn.Read(ctx)
		if err!=nil || string(data)!=`{"type":"error","code":"`+code+`"}` {
			t.Fatalf("validation response: %s (%v); want %s",data,err,code)
		}
	}
	probe := func(body string) {
		t.Helper()
		write(body)
		select {
		case work := <-workReady:
			if work.name!="probe" || work.class!=replaceableQuery || work.identity!=s {
				t.Fatalf("unexpected classified work: %+v",work)
			}
			result:=work.run(ctx)
			if service.connections.sendOperationResponse(work.attachment,protocol.NewResponse(work.name,result),logger)!=outboundAccepted {
				t.Fatal("probe result rejected")
			}
		case <-ctx.Done():
			t.Fatal("request did not reach execution boundary")
		}
		_,data,err := conn.Read(ctx)
		if err!=nil || string(data)!=`{"type":"response","operation":"probe","result":{"type":"success","data":"probe"}}` {
			t.Fatalf("unexpected acknowledgement or dispatch response: %s %v",data,err)
		}
	}
	expectRequestFailure := func(body,operation,code string) {
		t.Helper()
		write(body)
		_,data,err:=conn.Read(ctx)
		if err!=nil || string(data)!=`{"type":"response","operation":"`+operation+`","result":{"type":"error","code":"`+code+`"}}` {
			t.Fatalf("request rejection: %s (%v); want %s",data,err,code)
		}
		select {
		case work:=<-workReady:t.Fatalf("rejected request reached execution: %s",work.name)
		default:
		}
	}
	expectFailure(`{"type":"request"`,"invalid-json")
	expectFailure(`{"type":"response","operation":"probe"}`,"invalid-message-type")
	expectFailure(`{"type":"request"}`,"missing-operation")
	expectFailure(`{"type":"context","data":{"folder_tree":true}}`,"invalid-context")
	if state,err:=service.registry.PresentationContext(s.ID);err!=nil || state!=(session.PresentationContext{}) {
		t.Fatal("invalid context changed a new session",err)
	}
	write(`{"type":"context","data":{"folder_tree":true,"folder_list":false,"quota":true}}`)
	// The next request's response must be first: context updates neither
	// acknowledge success nor initiate an automatic data query.
	probe(testProbeRequest)
	flags := protocol.ContextFlags{FolderTree:true,Quota:true}
	pending,err:=service.registry.MarkPendingContexts(s.ID,flags)
	if err!=nil || pending.Flags!=flags || pending.Pending.FolderTree==0 || pending.Pending.Quota==0 {
		t.Fatal("valid context was not applied",err)
	}
	expectFailure(`{"type":"context","data":{"folder_tree":false,"folder_list":false,"quota":"true"}}`,"invalid-context")
	if state,err:=service.registry.PresentationContext(s.ID);err!=nil || state!=pending {
		t.Fatal("invalid replacement partially changed context",err)
	}
	// Identifiable requests receive request-bound failures. Unknown
	// operation recognition precedes even malformed parameter envelopes.
	expectRequestFailure(`{"type":"request","operation":"not-an-operation","params":null}`,"unknown","unknown-operation")
	expectRequestFailure(`{"type":"request","operation":"probe","params":null}`,"probe","invalid-params")
	expectRequestFailure(`{"type":"request","operation":"probe","params":{"unexpected":true}}`,"probe","invalid-params")
	probe(`{"type":"request","operation":"probe","params":{}}`)
	_ = conn.CloseNow()
	select {
	case <-ended:
	case <-ctx.Done(): t.Fatal("previous attachment did not finish")
	}
	// A later authenticated observation and stored preference update must be
	// reflected on reconnection, without replaying the old payload or warning.
	if !service.monitors.ObserveCapabilities(s.Email,time.Now(),map[string]bool{"NOTIFY":true,"CONDSTORE":true,"ENABLE":true,"SORT":true,"UIDPLUS":true}) {
		t.Fatal("capability change was not recorded")
	}
	_, err = storage.UpdateUserPreferenceOverrides(ctx,db,s.AccountID,func(overrides map[string]json.RawMessage) error {
		overrides["sort"] = json.RawMessage(`{"by":"sender_name","direction":"asc"}`)
		return nil
	})
	if err != nil {t.Fatal(err)}
	conn = connect()
	defer conn.CloseNow()
	capabilities = readCapabilities(conn)
	if capabilities.MessagesList.Threading || !capabilities.Messages.Move || !capabilities.Messages.PermanentDelete ||
		capabilities.MessagesList.Sort.Default == nil || *capabilities.MessagesList.Sort.Default != (protocol.SortPreference{By:"sender_email",Direction:"asc"}) {
		t.Fatal("reconnection did not project the current cache and saved sort fallback")
	}
	probe(testProbeRequest)
	if state,err:=service.registry.PresentationContext(s.ID);err!=nil || state!=pending {
		t.Fatal("reconnection reset retained presentation context",err)
	}
	write(`{"type":"context","data":null}`)
	probe(testProbeRequest)
	if state,err:=service.registry.PresentationContext(s.ID);err!=nil || state!=(session.PresentationContext{}) {
		t.Fatal("null context did not discard all pending updates",err)
	}
	overrides,err:=storage.GetUserPreferenceOverrides(ctx,db,s.AccountID)
	if err!=nil || string(overrides["sort"])!=`{"by":"sender_name","direction":"asc"}` {
		t.Fatalf("effective fallback changed saved preference: %v %v",overrides,err)
	}
	if opened.Load()!=1 {t.Fatal("WebSocket attachment reopened the monitor")}
	removed,err:=invalidateMonitoredSession(ctx,service.registry,service.lifecycle,service.monitors,s)
	if err!=nil||!removed {t.Fatal("session invalidation failed",err)}
	if !service.connections.closeSession(s.ID,4001) {t.Fatal("connection not registered")}
	_,_,err=conn.Read(ctx)
	if websocket.CloseStatus(err)!=4001 {t.Fatalf("expected 4001: %v",err)}
	if _,err:=service.registry.Lookup(login.Token,session.TransportBearer,protocol.Version);!errors.Is(err,session.ErrInvalidSession) {t.Fatal("session remained valid")}
}

func TestHTTPServiceRejectsUnresolvedPolicy(t *testing.T) {
	ctx:=context.Background()
	db:=openLoginTestDB(t)
	logger:=slog.New(slog.NewJSONHandler(io.Discard,nil))
	for _,change:=range []func(*config.Config){
		func(c *config.Config){c.Sessions.MaxSessions=config.ResourceLimit{Automatic:true}},
		func(c *config.Config){c.Queues.MaxPendingResponses=config.ResourceLimit{Automatic:true}},
		func(c *config.Config){c.IMAP.ReconnectIntervalMS=nil},
		func(c *config.Config){c.IMAP.ReconnectTimeoutMS=nil},
		func(c *config.Config){c.WebSocket.ConnectTimeoutMS=nil},
		func(c *config.Config){c.IMAP.LoginTimeoutMS=nil},
		func(c *config.Config){v:=int64(0);c.IMAP.LoginTimeoutMS=&v},
		func(c *config.Config){v:=int64(9223372036855);c.IMAP.LoginTimeoutMS=&v},
		func(c *config.Config){c.Composition.MaxMessageSize=config.ResourceLimit{Automatic:true}},
	} {
		cfg:=testHTTPServiceConfig()
		change(&cfg)
		service,err:=newHTTPService(ctx,cfg,db,logger,
			func(context.Context,string,string)(*imapclient.Client,error){t.Error("startup called IMAP");return nil,nil},
			func(session.Session,*imapclient.Client){},
			func(context.Context,session.Session,session.Connection,protocol.ClientRequest){},
			func()bool{return false})
		if err==nil||service!=nil {t.Fatal("unresolved configuration accepted")}
	}
}

func TestHTTPServiceBindTransport(t *testing.T) {
	for _, directTLS := range []bool{false,true} {
		name := "proxy"
		if directTLS { name = "direct TLS" }
		t.Run(name,func(t *testing.T){
			ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
			defer cancel()
			cfg:=testHTTPServiceConfig()
			// Ephemeral port is for testing only; deployment validation
			// continues to require a nonzero configured port.
			cfg.Server.ListenAddress="127.0.0.1:0"
			cfg.Server.TLS.Enabled=directTLS
			cfg.Server.ReadHeaderTimeoutSeconds=5
			cfg.Server.ReadTimeoutSeconds=10
			cfg.Server.IdleTimeoutSeconds=60
			cfg.Server.ShutdownTimeoutSeconds=3
			client:=&http.Client{Timeout:3*time.Second}
			if directTLS {
				cert,key,roots:=testTransportCertificate(t)
				cfg.Server.TLS.CertFile, cfg.Server.TLS.KeyFile=cert,key
				client.Transport=&http.Transport{TLSClientConfig: &tls.Config{RootCAs:roots}}
			}
			defer client.CloseIdleConnections()
			var ready atomic.Bool
			s,err:=newHTTPService(ctx,cfg,openLoginTestDB(t),slog.New(slog.NewJSONHandler(io.Discard,nil)),
				func(context.Context,string,string)(*imapclient.Client,error){t.Error("unexpected IMAP access");return nil,errors.New("unexpected IMAP access")},
				func(session.Session,*imapclient.Client){},
				func(context.Context,session.Session,session.Connection,protocol.ClientRequest){},
				ready.Load)
			if err!=nil {t.Fatal(err)}
			defer s.cancelWorkers()
			server,listener,err:=s.bindHTTPTransport()
			if err!=nil {t.Fatal(err)}
			t.Cleanup(func(){_ = listener.Close()})
			// The actual bound address cannot be bound again.
			s.login.cfg.Server.ListenAddress=listener.Addr().String()
			if other,duplicate,err:=s.bindHTTPTransport();err==nil {
				if duplicate!=nil {_=duplicate.Close()}
				t.Fatalf("duplicate listener accepted: %v",other)
			}
			backups := testRuntimeBackups(t, s.login.db)
			stop, requestStop := context.WithCancel(context.Background())
			done := make(chan struct{})
			var runErr error
			stopped := false
			drained := false
			go func() {
				defer close(done)
				runErr = s.runHTTPTransport(stop, server, listener, backups,
					func([]session.Session) {},
					func() { stopped = true },
					func(context.Context) error {
						if !stopped { return errors.New("operation admission not stopped") }
						if s.workerCtx.Err() != nil { return errors.New("workers cancelled before operation drain") }
						drained = true
						return nil
					})
			}()
			t.Cleanup(func() {
				requestStop()
				select {
				case <-done:
				case <-ctx.Done():
					_ = server.Close()
				}
			})
			scheme:="http"
			if directTLS {scheme="https"}
			check:=func(path string,want int){
				t.Helper()
				response,err:=client.Get(scheme+"://"+listener.Addr().String()+path)
				if err!=nil {t.Fatal(err)}
				defer response.Body.Close()
				if response.StatusCode!=want {t.Fatalf("%s status=%d, want %d",path,response.StatusCode,want)}
			}
			check("/health/live",http.StatusOK)
			check("/health/ready",http.StatusServiceUnavailable)
			ready.Store(true)
			check("/health/ready",http.StatusOK)
			requestStop()
			select {
			case <-done:
				if runErr != nil { t.Fatal(runErr) }
				if !stopped || !drained { t.Fatal("operation shutdown callbacks not completed") }
				if s.workerCtx.Err() == nil { t.Fatal("workers still running") }
				if s.maintenanceDone == nil { t.Fatal("maintenance did not start") }
				select {
				case <-s.maintenanceDone:
				default: t.Fatal("maintenance still running")
				}
			case <-ctx.Done():t.Fatal("HTTP transport failed to stop")
			}
		})
	}
}

func TestHTTPServiceBindFailure(t *testing.T) {
	cfg:=testHTTPServiceConfig()
	cfg.Server.ListenAddress="127.0.0.1:0"
	cfg.Server.TLS.Enabled=true
	cfg.Server.TLS.CertFile="missing-test-certificate.pem"
	cfg.Server.TLS.KeyFile="missing-test-key.pem"
	s,err:=newHTTPService(context.Background(),cfg,openLoginTestDB(t),slog.New(slog.NewJSONHandler(io.Discard,nil)),
		func(context.Context,string,string)(*imapclient.Client,error){return nil,errors.New("unexpected IMAP access")},
		func(session.Session,*imapclient.Client){},
		func(context.Context,session.Session,session.Connection,protocol.ClientRequest){},
		func()bool{return false})
	if err!=nil {t.Fatal(err)}
	defer s.cancelWorkers()
	server,listener,err:=s.bindHTTPTransport()
	if err==nil || server!=nil || listener!=nil {t.Fatal("invalid TLS setup did not prevent binding")}
}

func TestHTTPServiceRunTransportFailure(t *testing.T) {
	for _, failure := range []string{"maintenance", "backup-manager", "backup-interval", "listener"} {
		t.Run(failure, func(t *testing.T) {
			cfg := testHTTPServiceConfig()
			cfg.Server.ListenAddress = "127.0.0.1:0"
			cfg.Server.TLS.Enabled = false
			cfg.Server.ShutdownTimeoutSeconds = 3
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			s, err := newHTTPService(ctx, cfg, openLoginTestDB(t), slog.New(slog.NewJSONHandler(io.Discard, nil)),
				func(context.Context, string, string) (*imapclient.Client, error) {
					return nil, errors.New("unexpected IMAP access")
				},
				func(session.Session, *imapclient.Client) {},
				func(context.Context, session.Session, session.Connection, protocol.ClientRequest) {},
				func() bool { return true })
			if err != nil { t.Fatal(err) }
			defer s.cancelWorkers()
			server, listener, err := s.bindHTTPTransport()
			if err != nil { t.Fatal(err) }
			defer listener.Close()
			addr := listener.Addr().String()
			onExpired := func([]session.Session) {}
			backups := testRuntimeBackups(t, s.login.db)
			switch failure {
			case "maintenance":
				onExpired = nil
			case "backup-manager":
				backups = nil
			case "backup-interval":
				s.login.cfg.Database.Backup.IntervalHours = 2562048
			case "listener":
				if err := listener.Close(); err != nil { t.Fatal(err) }
			}
			stopped, drained := false, false
			err = s.runHTTPTransport(ctx, server, listener, backups, onExpired,
				func() { stopped = true },
				func(context.Context) error { drained = true; return nil })
			if err == nil { t.Fatal("transport failure reported as success") }
			if failure != "listener" {
				if stopped || drained || s.maintenanceDone != nil {
					t.Fatal("started runtime after failed maintenance initialization")
				}
			} else {
				if !errors.Is(err, net.ErrClosed) { t.Fatalf("listener failure not preserved: %v", err) }
				if !stopped || !drained || s.workerCtx.Err() == nil {
					t.Fatal("listener failure did not shut down the service")
				}
				select {
				case <-s.maintenanceDone:
				default: t.Fatal("maintenance still running")
				}
			}
			if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				conn.Close()
				t.Fatal("listener remained open after failure")
			}
		})
	}
}

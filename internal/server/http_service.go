package server

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/kiliant/go-imap/imapclient"
	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/mail/monitoring"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// httpService owns the shared runtime state for the login and WebSocket
// endpoints. Construction is intentionally independent of listener startup,
// and performs no network I/O. The caller supplies a parent lifetime context
// (not an already-triggered shutdown signal), readiness and operation/monitoring
// callbacks. The service owns cancellation of its background workers.
type httpService struct {
	workerCtx context.Context
	cancelWorkers context.CancelFunc
	maintenanceMu sync.Mutex
	maintenanceDone chan struct{}
	registry *session.Registry
	lifecycle *session.AccountLifecycle
	monitors *monitoring.Accounts
	protection *loginProtection
	supervisor *monitorSupervisor
	connections *websocketConnections
	login *loginHandler
	admission *httpAdmission
	router *http.ServeMux
}

func newHTTPService(ctx context.Context, cfg config.Config, db *sql.DB, logger *slog.Logger,
	openMonitor func(context.Context,string,string)(*imapclient.Client,error),
	onRestored func(session.Session,*imapclient.Client),
	receive func(context.Context,session.Session,session.Connection,protocol.ClientRequest),
	ready func()bool) (*httpService,error) {
	if ctx==nil || db==nil || logger==nil || ready==nil || onRestored==nil || receive==nil {
		return nil,fmt.Errorf("invalid HTTP service dependencies")
	}
	if err:=ctx.Err();err!=nil {return nil,err}
	if cfg.Sessions.MaxSessions.Automatic || cfg.Sessions.MaxSessions.Value<=0 {
		return nil,fmt.Errorf("unresolved sessions.max_sessions")
	}
	imapTimeout,err:=resolvedIMAPDuration("imap.login_timeout_ms",cfg.IMAP.LoginTimeoutMS)
	if err!=nil {return nil,err}
	interval,err:=resolvedIMAPDuration("imap.reconnect_interval_ms",cfg.IMAP.ReconnectIntervalMS)
	if err!=nil {return nil,err}
	timeout,err:=resolvedIMAPDuration("imap.reconnect_timeout_ms",cfg.IMAP.ReconnectTimeoutMS)
	if err!=nil {return nil,err}
	proxies,err:=NewTrustedProxies(cfg.Server.TrustedProxies)
	if err!=nil {return nil,err}
	origins,err:=NewAllowedOrigins(cfg.Server.PublicURL,cfg.Server.AllowedOrigins)
	if err!=nil {return nil,err}
	registry,err:=session.NewRegistry(cfg.Sessions.MaxSessions.Value)
	if err!=nil {return nil,err}
	protection,err:=newLoginProtection(cfg,proxies,logger)
	if err!=nil {return nil,err}
	// Keep wire-message handling at the transport boundary; the service's
	// operation receiver sees only identifiable, parsed requests.
	var connections *websocketConnections
	connections,err=newWebSocketConnections(registry,cfg.Queues.MaxPendingResponses,
		func(ctx context.Context, identity session.Session, attachment session.Connection, _ websocket.MessageType, body []byte) {
			connections.receiveClientMessage(ctx,identity,attachment,body,logger,receive)
		})
	if err!=nil {return nil,err}
	lifecycle:=new(session.AccountLifecycle)
	monitors:=new(monitoring.Accounts)
	workerCtx,cancelWorkers:=context.WithCancel(ctx)
	connections.resolveCapabilities = func(identity session.Session) (protocol.SessionCapabilities, error) {
		capabilities, err := readSessionCapabilities(workerCtx, db, cfg, monitors, identity)
		if err != nil {
			logger.Error("session capability resolution failed", "subsystem", "websocket", "operation", "session_capabilities",
				"error_type", fmt.Sprintf("%T", err))
		}
		return capabilities, err
	}
	initialized:=false
	defer func(){if !initialized {cancelWorkers()}}()
	supervisor,err:=newMonitorSupervisor(workerCtx,registry,lifecycle,monitors,interval,timeout,
		openMonitor,func(identity session.Session, restored *imapclient.Client) {
			// A successful restore has already updated the account cache.
			// Ignore a completion that no longer belongs to its monitor.
			if current, ok := monitors.Snapshot(identity.Email); ok && current.Client == restored {
				connections.refreshCapabilities(identity.Email)
			}
			onRestored(identity, restored)
		},connections.closeMonitoringFailures)
	if err!=nil {return nil,err}
	login,err:=newLoginHandler(cfg,db,protection,origins,supervisor,imapTimeout)
	if err!=nil {return nil,err}
	login.onCapabilitiesChanged = connections.refreshCapabilities
	ws,err:=newWebSocketHandler(cfg,registry,proxies,origins,connections.run)
	if err!=nil {return nil,err}
	admission:=newHTTPAdmission()
	router,err:=newHTTPRouter(admission.login(login),admission.websocket(connections.trackHTTP(ws)),func()bool{return admission.accepting() && ready()})
	if err!=nil {return nil,err}
	initialized=true
	return &httpService{
		workerCtx:workerCtx,cancelWorkers:cancelWorkers,
		registry:registry,lifecycle:lifecycle,monitors:monitors,protection:protection,
		supervisor:supervisor,connections:connections,login:login,router:router,admission:admission,
	},nil
}

func resolvedIMAPDuration(key string, value *int64) (time.Duration,error) {
	if value==nil || *value<=0 || *value>math.MaxInt64/int64(time.Millisecond) {
		return 0,fmt.Errorf("%s: unresolved or invalid duration",key)
	}
	return time.Duration(*value)*time.Millisecond,nil
}

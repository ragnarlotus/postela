package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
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
)

// Exercise the actual service wiring: a concurrent login and a replacement
// monitor both publish the new effective state to established account sockets.
func TestSessionCapabilityChangeDelivery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cfg := testHTTPServiceConfig()
	db := openLoginTestDB(t)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	var userMonitors, userAuthentications atomic.Int32
	restored := make(chan string, 1)
	var service *httpService
	var err error
	service, err = newHTTPService(ctx, cfg, db, logger,
		func(ctx context.Context, email, _ string) (*imapclient.Client, error) {
			if email == "user@example.com" && userMonitors.Add(1) > 1 {
				return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT", "SORT=DISPLAY", "THREAD=REFS", "MOVE")
			}
			return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT", "MOVE")
		},
		func(identity session.Session, _ *imapclient.Client) {
			select {
			case restored <- identity.Email:
			case <-ctx.Done():
			}
		},
		testLocalQueryLimit, map[string]operationDefinition{
			"probe": {class: replaceableQuery, prepare: func(session.Session, session.Connection, json.RawMessage) (operationHandler, *protocol.Result) {
				return func(context.Context) protocol.Result { return protocol.Result{Type: "success", Data: "probe"} }, nil
			}},
		}, func() bool { return true })
	if err != nil { t.Fatal(err) }
	defer func() { cancel(); service.supervisor.workers.Wait() }()
	service.login.authenticate = func(ctx context.Context, server config.ResolvedMailServer, _ string, _ *imapclient.UnilateralDataHandler) (*imapclient.Client, error) {
		if server.Username == "user@example.com" {
			switch userAuthentications.Add(1) {
			case 2:
				return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT", "UIDPLUS")
			case 3:
				// Raw capability change only, with the same effective features.
				return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT", "UIDPLUS", "ID")
			}
		}
		return loginTestMonitorWithCapabilities(t, ctx, "IMAP4rev1", "NOTIFY", "CONDSTORE", "ENABLE", "SORT", "MOVE")
	}
	service.login.listInventory = func(context.Context, *imapclient.Client) ([]*wireimap.ListData, error) {
		return []*wireimap.ListData{{Mailbox: "Sent", Attrs: []wireimap.MailboxAttr{"\\Sent"}}}, nil
	}
	server := httptest.NewTLSServer(service.router)
	defer server.Close()
	login := func(email string, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		body := fmt.Sprintf(`{"email":%q,"password":"password","protocol_version":1,"session_transport":"bearer"}`, email)
		service.router.ServeHTTP(rec, httpsLoginRequest(body))
		if rec.Code != want { t.Fatalf("login %s: %d %s", email, rec.Code, rec.Body.String()) }
		if want != http.StatusOK { return "" }
		var result protocol.LoginResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Token == "" {
			t.Fatalf("invalid login response: %v", err)
		}
		return result.Token
	}
	readCaps := func(conn *websocket.Conn, eventType string) protocol.SessionCapabilities {
		t.Helper()
		_, data, err := conn.Read(ctx)
		if err != nil { t.Fatal(err) }
		var event protocol.SessionCapabilitiesEvent
		if err := json.Unmarshal(data, &event); err != nil || event.Type != eventType {
			t.Fatalf("expected %s, got %s (%v)", eventType, data, err)
		}
		return event.Data
	}
	connect := func(token string, permanent bool) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, "wss"+strings.TrimPrefix(server.URL, "https")+"/ws", &websocket.DialOptions{
			HTTPClient: server.Client(), HTTPHeader: http.Header{"Authorization": {"Bearer "+token}},
		})
		if err != nil { t.Fatal(err) }
		t.Cleanup(func() { _ = conn.CloseNow() })
		initial := readCaps(conn, "session_capabilities")
		if initial.MessagesList.Threading || !initial.Messages.Move || initial.Messages.PermanentDelete != permanent {
			t.Fatal("incorrect initial effective capability projection")
		}
		_, data, err := conn.Read(ctx)
		if err != nil || !strings.Contains(string(data), `"code":"special-folder-unavailable"`) {
			t.Fatalf("missing initial diagnostic: %s %v", data, err)
		}
		return conn
	}
	probe := func(conn *websocket.Conn) {
		t.Helper()
		if err := conn.Write(ctx, websocket.MessageText, []byte(testProbeRequest)); err != nil { t.Fatal(err) }
		_, data, err := conn.Read(ctx)
		if err != nil || string(data) != `{"type":"response","operation":"probe","result":{"type":"success","data":"probe"}}` {
			t.Fatalf("unexpected event or missing response: %s %v", data, err)
		}
	}

	first := connect(login("user@example.com", http.StatusOK), false)
	defer first.CloseNow()
	other := connect(login("other@example.com", http.StatusOK), false)
	defer other.CloseNow()
	secondToken := login("user@example.com", http.StatusOK)
	changed := readCaps(first, "session_capabilities_changed")
	if !changed.Messages.Move || !changed.Messages.PermanentDelete || changed.MessagesList.Threading {
		t.Fatal("independent authentication did not publish the new effective capabilities")
	}
	probe(other)
	second := connect(secondToken, true)
	defer second.CloseNow()

	// A rejected additional session still authenticated, but its added raw
	// IMAP extension does not alter any exposed Postela feature.
	login("user@example.com", http.StatusConflict)
	probe(first)
	probe(second)
	probe(other)

	monitor, ok := service.monitors.Snapshot("user@example.com")
	if !ok { t.Fatal("missing account monitor") }
	if err := monitor.Client.Close(); err != nil { t.Fatal(err) }
	select {
	case email := <-restored:
		if email != "user@example.com" { t.Fatal("unexpected recovery") }
	case <-ctx.Done():
		t.Fatal("monitor recovery did not complete")
	}
	for _, conn := range []*websocket.Conn{first, second} {
		capabilities := readCaps(conn, "session_capabilities_changed")
		if !capabilities.MessagesList.Threading || !capabilities.Messages.Move || capabilities.Messages.PermanentDelete ||
			len(capabilities.MessagesList.Sort.Options) != 4 {
			t.Fatal("successful recovery did not publish its effective capability changes")
		}
		probe(conn)
	}
	probe(other)
	if userMonitors.Load() != 2 { t.Fatal("unexpected monitor generations") }
}

func TestCapabilityPublicationOrdersInitialAndRefresh(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	registry, err := session.NewRegistry(1)
	if err != nil { t.Fatal(err) }
	identity, token, err := registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err != nil { t.Fatal(err) }
	_, attachment, err := registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err != nil { t.Fatal(err) }
	if err := registry.ConfirmAttachment(attachment); err != nil { t.Fatal(err) }
	manager, err := newWebSocketConnections(registry,config.ResourceLimit{Value:4},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err != nil { t.Fatal(err) }
	queue, err := newOutboundQueue(config.ResourceLimit{Value:4})
	if err != nil { t.Fatal(err) }
	current := &activeWebSocket{identity:identity,attachment:attachment,queue:queue}
	if !manager.register(current) { t.Fatal("attachment not registered") }

	var reads atomic.Int32
	firstRead := make(chan struct{})
	allowInitial := make(chan struct{})
	manager.resolveCapabilities = func(session.Session) (protocol.SessionCapabilities,error) {
		if reads.Add(1) == 1 {
			close(firstRead)
			select {
			case <-allowInitial:
			case <-ctx.Done(): return protocol.SessionCapabilities{},ctx.Err()
			}
			return protocol.SessionCapabilities{Messages:protocol.MessageCapabilities{Move:true}},nil
		}
		return protocol.SessionCapabilities{Messages:protocol.MessageCapabilities{Move:true,PermanentDelete:true}},nil
	}
	// A notification before initial publication is handled by the initial
	// resolver itself; it must not emit a changed event first.
	manager.refreshCapabilities(identity.Email)
	if reads.Load()!=0 { t.Fatal("uninitialized attachment resolved a change") }
	initialDone := make(chan bool,1)
	go func(){initialDone<-manager.publishCapabilities(current,true)}()
	select {
	case <-firstRead:
	case <-ctx.Done(): t.Fatal("initial resolution did not start")
	}
	refreshed := make(chan struct{})
	go func(){manager.refreshCapabilities(identity.Email);close(refreshed)}()
	close(allowInitial)
	select {
	case ok := <-initialDone:
		if !ok {t.Fatal("initial publication failed")}
	case <-ctx.Done(): t.Fatal("initial publication did not finish")
	}
	select {
	case <-refreshed:
	case <-ctx.Done(): t.Fatal("refresh did not finish")
	}
	for i, eventType := range []string{"session_capabilities","session_capabilities_changed"} {
		select {
		case data := <-queue.messages:
			var event protocol.SessionCapabilitiesEvent
			if err := json.Unmarshal(data,&event);err!=nil || event.Type!=eventType || event.Data.Messages.PermanentDelete!=(i==1) {
				t.Fatalf("misordered capability publication: %s (%v)",data,err)
			}
		case <-ctx.Done(): t.Fatal("capability event missing")
		}
	}
	manager.refreshCapabilities(identity.Email)
	select {
	case data := <-queue.messages: t.Fatalf("duplicate effective projection: %s",data)
	default:
	}
	manager.unregister(attachment)
}

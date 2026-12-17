package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
	"github.com/ragnarlotus/postela/internal/storage"
)

func TestInitialPreferenceWarningQueue(t *testing.T) {
	q,err:=newOutboundQueue(config.ResourceLimit{Value:2})
	if err!=nil {t.Fatal(err)}
	if err:=enqueueInitialPreferenceWarnings(q,session.InitialPreferenceDiagnostics{});err!=nil || len(q.messages)!=0 {
		t.Fatal("empty diagnostics emitted warnings")
	}
	if err:=enqueueInitialPreferenceWarnings(q,session.InitialPreferenceDiagnostics{
		PageSizeUnavailable:true,UnavailableSpecialFolders:[]string{"trash","archive"},
	});err!=nil {t.Fatal(err)}
	if got:=string(<-q.messages);got!=`{"type":"warning","code":"page-size-unavailable"}` {
		t.Fatalf("incorrect page size warning: %s",got)
	}
	if got:=string(<-q.messages);got!=`{"type":"warning","code":"special-folder-unavailable","data":{"roles":["trash","archive"]}}`{
		t.Fatalf("incorrect special folder warning: %s",got)
	}
	q,err=newOutboundQueue(config.ResourceLimit{Value:1})
	if err!=nil {t.Fatal(err)}
	if err:=enqueueInitialPreferenceWarnings(q,session.InitialPreferenceDiagnostics{
		PageSizeUnavailable:true,UnavailableSpecialFolders:[]string{"trash"},
	});err!=nil {t.Fatal(err)}
	if q.closeStatus()!=websocket.StatusInternalError || len(q.messages)!=1 {
		t.Fatal("initial warnings bypassed bounded queue policy")
	}
}

func TestInitialPreferenceWarningsAfterLogin(t *testing.T) {
	h,_,_,stop:=testHTTPSLoginHandler(t)
	defer stop()
	id,err:=storage.RecordSuccessfulLogin(context.Background(),h.db,"user@example.com","",time.Now())
	if err!=nil {t.Fatal(err)}
	if _,err:=h.db.Exec("INSERT INTO user_preferences(account_id, preferences) VALUES (?, ?)",id,`{"page_size":201}`);err!=nil {t.Fatal(err)}
	rec:=httptest.NewRecorder()
	h.ServeHTTP(rec,httpsLoginRequest(validLoginJSON))
	if rec.Code!=200 {t.Fatalf("login failed: %d",rec.Code)}
	cookies:=rec.Result().Cookies()
	if len(cookies)!=1 {t.Fatal("missing session cookie")}
	var manager *websocketConnections
	manager,err=newWebSocketConnections(h.supervisor.registry,config.ResourceLimit{Value:4},
		func(_ context.Context,_ session.Session,attachment session.Connection,_ websocket.MessageType,_ []byte){
			if manager.send(attachment,[]byte("probe"))!=outboundAccepted {t.Error("probe rejected")}
		})
	if err!=nil {t.Fatal(err)}
	handler,err:=newWebSocketHandler(h.cfg,h.supervisor.registry,h.protection.proxies,h.origins,manager.run)
	if err!=nil {t.Fatal(err)}
	finished:=make(chan struct{},2)
	server:=httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		handler.ServeHTTP(w,r)
		finished<-struct{}{}
	}))
	defer server.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second)
	defer cancel()
	dial:=func()*websocket.Conn{
		t.Helper()
		conn,_,err:=websocket.Dial(ctx,"wss"+strings.TrimPrefix(server.URL,"https"),&websocket.DialOptions{
			HTTPClient:server.Client(),HTTPHeader:http.Header{
				"Cookie":{cookies[0].Name+"="+cookies[0].Value},
			},
		})
		if err!=nil {t.Fatal(err)}
		return conn
	}
	read:=func(conn *websocket.Conn)[]byte{
		t.Helper()
		kind,data,err:=conn.Read(ctx)
		if err!=nil||kind!=websocket.MessageText {t.Fatalf("read: %v",err)}
		return data
	}
	conn:=dial()
	defer conn.CloseNow()
	if got:=string(read(conn));got!=`{"type":"warning","code":"page-size-unavailable"}`{
		t.Fatalf("incorrect initial page-size warning: %s",got)
	}
	var warning struct {
		Type string `json:"type"`
		Code string `json:"code"`
		Data struct {Roles []string `json:"roles"`} `json:"data"`
	}
	if err:=json.Unmarshal(read(conn),&warning);err!=nil {t.Fatal(err)}
	slices.Sort(warning.Data.Roles)
	if warning.Type!="warning"||warning.Code!="special-folder-unavailable"||
		!slices.Equal(warning.Data.Roles,[]string{"archive","drafts","junk","trash"}){
		t.Fatalf("unexpected roles: %+v",warning)
	}
	_=conn.CloseNow()
	select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}
	conn=dial()
	defer conn.CloseNow()
	if err:=conn.Write(ctx,websocket.MessageText,[]byte("probe"));err!=nil {t.Fatal(err)}
	if got:=string(read(conn));got!="probe" {t.Fatalf("old warning replayed: %s",got)}
	_=conn.CloseNow()
	select{case <-finished:case <-ctx.Done():t.Fatal(ctx.Err())}
}

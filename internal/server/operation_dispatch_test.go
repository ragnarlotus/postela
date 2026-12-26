package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func TestOperationDispatcherValidationAndClassification(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	identity,token,err:=registry.Register(session.Identity{Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version},"password",1,time.Minute,func()(int64,error){return 1,nil})
	if err!=nil {t.Fatal(err)}
	_,attachment,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=registry.ConfirmAttachment(attachment);err!=nil {t.Fatal(err)}
	connections,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:4},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err!=nil {t.Fatal(err)}
	queue,err:=newOutboundQueue(config.ResourceLimit{Value:4})
	if err!=nil {t.Fatal(err)}
	if !connections.register(&activeWebSocket{identity:identity,attachment:attachment,queue:queue}) {t.Fatal("attachment not registered")}
	logger:=slog.New(slog.NewJSONHandler(io.Discard,nil))
	var prepared,executed int
	prepare:=func(s session.Session,a session.Connection,params json.RawMessage)(operationHandler,*protocol.Result){
		prepared++
		if s!=identity || a!=attachment {t.Fatal("validation received wrong identity or attachment")}
		if string(params)==`{"invalid":true}` {
			return nil,&protocol.Result{Type:"error",Code:protocol.ResultCodes{"invalid-search-criteria"}}
		}
		return func(context.Context) protocol.Result {
			executed++
			return protocol.Result{Type:"success"}
		},nil
	}
	prepareMixed:=func(s session.Session,a session.Connection,params json.RawMessage)(mixedOperationHandler,*protocol.Result){
		handler,failure:=prepare(s,a,params)
		if failure!=nil {return nil,failure}
		return func(ctx context.Context,_ runSideEffect)protocol.Result{return handler(ctx)},nil
	}
	definitions:=map[string]operationDefinition{
		"query":{class:replaceableQuery,usesIMAP:true,prepare:prepare},
		"mutation":{class:sideEffectingOperation,prepare:prepare},
		"mixed":{class:mixedReadWriteOperation,prepareMixed:prepareMixed},
	}
	var submitted []operationWork
	dispatcher,err:=newOperationDispatcher(connections,logger,definitions,func(work operationWork){submitted=append(submitted,work)},nil)
	if err!=nil {t.Fatal(err)}
	// Assembly-time definitions are copied; later changes to the caller's
	// map cannot introduce or replace accepted operations.
	definitions["new"]=operationDefinition{class:replaceableQuery,prepare:prepare}
	delete(definitions,"query")
	ctx:=context.Background()
	reject:=func(request protocol.ClientRequest,want string){
		t.Helper()
		dispatcher.receive(ctx,identity,attachment,request)
		select{
		case body:=<-queue.messages:
			if string(body)!=want {t.Fatalf("response: %s; want %s",body,want)}
		default:t.Fatal("validation error not enqueued")
		}
		if len(submitted)!=0 || executed!=0 {t.Fatal("invalid request reached execution")}
	}
	reject(protocol.ClientRequest{Operation:"new",InvalidParams:true},`{"type":"response","operation":"unknown","result":{"type":"error","code":"unknown-operation"}}`)
	reject(protocol.ClientRequest{Operation:"query",InvalidParams:true},`{"type":"response","operation":"query","result":{"type":"error","code":"invalid-params"}}`)
	if prepared!=0 {t.Fatal("envelope rejection invoked operation validation")}
	reject(protocol.ClientRequest{Operation:"query",Params:json.RawMessage(`{"invalid":true}`)},`{"type":"response","operation":"query","result":{"type":"error","code":"invalid-search-criteria"}}`)
	if prepared!=1 {t.Fatal("specific validation not invoked")}
	for _,tc:=range []struct{name string;class operationClass}{
		{"query",replaceableQuery},{"mutation",sideEffectingOperation},{"mixed",mixedReadWriteOperation},
	}{
		before:=len(submitted)
		dispatcher.receive(ctx,identity,attachment,protocol.ClientRequest{Operation:tc.name})
		if len(submitted)!=before+1 {t.Fatal("valid request not submitted exactly once")}
		got:=submitted[len(submitted)-1]
		if got.name!=tc.name || got.class!=tc.class || got.identity!=identity || got.attachment!=attachment || got.usesIMAP!=(tc.name=="query") {
			t.Fatal("incorrect execution handoff")
		}
		if tc.class==mixedReadWriteOperation {
			if got.runMixed==nil || got.run!=nil {t.Fatal("mixed operation lacked explicit phase handler")}
		} else if got.run==nil || got.runMixed!=nil {t.Fatal("simple operation received mixed handler")}
	}
	if prepared!=4 || len(submitted)!=3 || executed!=0 {t.Fatal("dispatch performed execution or lost valid work")}
	select {
	case body:=<-queue.messages:t.Fatalf("dispatcher acknowledged accepted operations prematurely: %s",body)
	default:
	}
	for _,work:=range submitted {
		var result protocol.Result
		if work.class==mixedReadWriteOperation {
			result=work.runMixed(ctx,func(func(context.Context))bool{return false})
		} else {result=work.run(ctx)}
		if result.Type!="success" {t.Fatal("prepared handler did not run")}
	}
	if executed!=3 {t.Fatal("handler execution was not deferred to the caller")}
	if !registry.Detach(attachment,time.Minute) {t.Fatal("detach failed")}
	_,next,err:=registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err!=nil {t.Fatal(err)}
	if err:=registry.ConfirmAttachment(next);err!=nil {t.Fatal(err)}
	dispatcher.receive(ctx,identity,attachment,protocol.ClientRequest{Operation:"query"})
	if len(submitted)!=3 || prepared!=4 {t.Fatal("stale attachment submitted work")}
	connections.unregister(attachment)
	nextQueue,err:=newOutboundQueue(config.ResourceLimit{Value:2})
	if err!=nil {t.Fatal(err)}
	if !connections.register(&activeWebSocket{identity:identity,attachment:next,queue:nextQueue}) {t.Fatal("replacement transport not registered")}
	broken:=protocol.NewResponse("query",protocol.Result{Type:"success",Data:make(chan int)})
	if connections.sendOperationResponse(attachment,broken,logger)!=outboundUnavailable || nextQueue.closeStatus()!=0 {
		t.Fatal("stale encoding failure affected replacement attachment")
	}
	if connections.sendOperationResponse(next,broken,logger)!=outboundUnavailable || nextQueue.closeStatus()!=websocket.StatusInternalError {
		t.Fatal("current encoding failure did not signal 1011")
	}
	if !registry.IsAttached(next) {t.Fatal("transport failure revoked authenticated session")}
	connections.unregister(next)
}

func TestOperationDispatcherRejectsInvalidDefinitions(t *testing.T) {
	registry,err:=session.NewRegistry(1)
	if err!=nil {t.Fatal(err)}
	connections,err:=newWebSocketConnections(registry,config.ResourceLimit{Value:1},func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err!=nil {t.Fatal(err)}
	logger:=slog.New(slog.NewJSONHandler(io.Discard,nil))
	prepare:=func(session.Session,session.Connection,json.RawMessage)(operationHandler,*protocol.Result){return nil,nil}
	prepareMixed:=func(session.Session,session.Connection,json.RawMessage)(mixedOperationHandler,*protocol.Result){return nil,nil}
	for _,definitions:=range []map[string]operationDefinition{
		{"":{class:replaceableQuery,prepare:prepare}},
		{"unknown":{class:replaceableQuery,prepare:prepare}},
		{"logout":{class:sideEffectingOperation,prepare:prepare}},
		{"query":{prepare:prepare}},
		{"query":{class:replaceableQuery}},
		{"mixed":{class:mixedReadWriteOperation,prepare:prepare}},
		{"mixed":{class:mixedReadWriteOperation,prepare:prepare,prepareMixed:prepareMixed}},
		{"query":{class:replaceableQuery,prepareMixed:prepareMixed}},
		{"mutation":{class:sideEffectingOperation,prepare:prepare,prepareMixed:prepareMixed}},
	}{
		if d,err:=newOperationDispatcher(connections,logger,definitions,func(operationWork){},nil);err==nil || d!=nil {
			t.Fatal("invalid operation registry accepted")
		}
	}
}

package server

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

func newOperationTestConnections(t *testing.T) *websocketConnections {
	t.Helper()
	registry,err := session.NewRegistry(4)
	if err != nil { t.Fatal(err) }
	connections,err := newWebSocketConnections(registry,config.ResourceLimit{Value:16},
		func(context.Context,session.Session,session.Connection,websocket.MessageType,[]byte){})
	if err != nil { t.Fatal(err) }
	return connections
}

func registerOperationTestSession(t *testing.T,connections *websocketConnections) (session.Session,string) {
	t.Helper()
	identity,token,err := connections.registry.Register(session.Identity{
		Email:"user@example.com",Transport:session.TransportBearer,ProtocolVersion:protocol.Version,
	},"password",4,time.Minute,func()(int64,error){return 1,nil})
	if err != nil { t.Fatal(err) }
	return identity,token
}

func attachOperationTestSession(t *testing.T,connections *websocketConnections,token string) *activeWebSocket {
	t.Helper()
	identity,attachment,err := connections.registry.ReserveAttachment(token,session.TransportBearer,protocol.Version)
	if err != nil { t.Fatal(err) }
	if err := connections.registry.ConfirmAttachment(attachment);err != nil { t.Fatal(err) }
	queue,err := newOutboundQueue(config.ResourceLimit{Value:16})
	if err != nil { t.Fatal(err) }
	current := &activeWebSocket{identity:identity,attachment:attachment,queue:queue}
	if !connections.register(current) { t.Fatal("attach failed") }
	return current
}

func expectOperationTestResponse(t *testing.T,current *activeWebSocket,want string) {
	t.Helper()
	select {
	case body := <-current.queue.messages:
		if string(body) != want { t.Fatalf("response: %s; want %s",body,want) }
	case <-time.After(5*time.Second):
		t.Fatalf("response not delivered: %s",want)
	}
}

func expectOperationTestSignal(t *testing.T,signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5*time.Second): t.Fatal("handler did not start")
	}
}


func newOperationTestSlots(t *testing.T,capacity int64) *imapOperationSlots {
	t.Helper()
	slots,err:=newIMAPOperationSlots(config.ResourceLimit{Value:capacity})
	if err!=nil {t.Fatal(err)}
	return slots
}

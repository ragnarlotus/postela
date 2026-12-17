package server

import (
	"sync"
	"testing"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
)

func TestOutboundQueueCapacityAndIsolation(t *testing.T) {
	a, err := newOutboundQueue(config.ResourceLimit{Value: 2})
	if err != nil { t.Fatal(err) }
	b, err := newOutboundQueue(config.ResourceLimit{Value: 1})
	if err != nil { t.Fatal(err) }
	if a.enqueue([]byte("first")) != outboundAccepted ||
		a.enqueue([]byte("second")) != outboundAccepted {
		t.Fatal("queue rejected available capacity")
	}
	select {
	case <-a.stopped:
		t.Fatal("queue closed before exceeding capacity")
	default:
	}
	if a.enqueue([]byte("overflow")) != outboundSaturated {
		t.Fatal("overflow was not detected")
	}
	select {
	case <-a.stopped:
	default:
		t.Fatal("runner was not signalled")
	}
	if a.closeStatus() != websocket.StatusInternalError || a.enqueue([]byte("later")) != outboundUnavailable {
		t.Fatal("saturated queue continued accepting messages")
	}
	if b.enqueue([]byte("unrelated")) != outboundAccepted ||
		string(<-b.messages) != "unrelated" || b.closeStatus() != 0 {
		t.Fatal("one queue affected another")
	}
	a.stop()
	if a.closeStatus() != websocket.StatusInternalError { t.Fatal("stop lost saturation reason") }
}

func TestOutboundQueueFIFOAndStop(t *testing.T) {
	q, err := newOutboundQueue(config.ResourceLimit{Value: 2})
	if err != nil { t.Fatal(err) }
	for _, message := range []string{"a","b"} {
		if q.enqueue([]byte(message)) != outboundAccepted { t.Fatal("enqueue failed") }
	}
	if string(<-q.messages) != "a" { t.Fatal("wrong message order") }
	if q.enqueue([]byte("c")) != outboundAccepted { t.Fatal("freed capacity not reused") }
	if string(<-q.messages) != "b" || string(<-q.messages) != "c" {
		t.Fatal("wrong message order")
	}
	q.stop()
	q.stop()
	if q.enqueue([]byte("d")) != outboundUnavailable || q.closeStatus() != 0 {
		t.Fatal("ordinary close became saturation")
	}
}

func TestOutboundQueueConcurrentProducers(t *testing.T) {
	q, err := newOutboundQueue(config.ResourceLimit{Value: 4})
	if err != nil { t.Fatal(err) }
	var wg sync.WaitGroup
	results := make(chan outboundEnqueueResult, 32)
	for i:=0;i<32;i++ {
		wg.Add(1)
		go func(){ defer wg.Done(); results <- q.enqueue([]byte("message")) }()
	}
	wg.Wait()
	close(results)
	counts := map[outboundEnqueueResult]int{}
	for result := range results { counts[result]++ }
	if counts[outboundAccepted]!=4 || counts[outboundSaturated]!=1 ||
		counts[outboundUnavailable]!=27 || q.closeStatus() != websocket.StatusInternalError{
		t.Fatalf("unexpected concurrent results: %v",counts)
	}
}

func TestOutboundQueueRejectsUnresolvedCapacity(t *testing.T) {
	for _, value:=range []config.ResourceLimit{{},{Automatic:true},{Value:-1}} {
		if q,err:=newOutboundQueue(value);err==nil||q!=nil{
			t.Fatal("invalid capacity accepted")
		}
	}
}

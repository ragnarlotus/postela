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

func TestOutboundQueueGracefulDrain(t *testing.T) {
	q, err := newOutboundQueue(config.ResourceLimit{Value: 2})
	if err != nil { t.Fatal(err) }
	if q.enqueue([]byte("first")) != outboundAccepted || q.enqueue([]byte("second")) != outboundAccepted {
		t.Fatal("queue setup failed")
	}
	if !q.requestDrain(4003) || q.accepting() || q.requestDrain(4003) {
		t.Fatal("graceful drain did not permanently seal admission")
	}
	if q.enqueue([]byte("late")) != outboundUnavailable {
		t.Fatal("sealed queue accepted new data or reported saturation")
	}
	select {
	case <-q.stopped: t.Fatal("writer stopped before draining accepted messages")
	default:
	}
	for _, want := range []string{"first", "second"} {
		message, ok := <-q.messages
		if !ok || string(message) != want {
			t.Fatalf("drained message: %q, want %q", message, want)
		}
	}
	if _, ok := <-q.messages; ok {
		t.Fatal("more data after sealed queue was exhausted")
	}
	q.finishDrain()
	select {
	case <-q.stopped:
	default: t.Fatal("completed drain did not signal terminal closure")
	}
	if q.closeStatus() != 4003 || q.requestClose(4002) {
		t.Fatal("completed drain lost its terminal reason")
	}
}

func TestOutboundQueueImmediateClosePreemptsGracefulDrain(t *testing.T) {
	for _, before := range []bool{false,true} {
		q, err := newOutboundQueue(config.ResourceLimit{Value: 1})
		if err != nil { t.Fatal(err) }
		if before {
			if !q.requestClose(4002) || q.requestDrain(4003) {
				t.Fatal("graceful closure replaced an earlier terminal reason")
			}
		} else {
			if !q.requestDrain(4003) || !q.requestClose(4002) {
				t.Fatal("revocation did not interrupt graceful drain")
			}
		}
		q.finishDrain()
		if q.closeStatus() != 4002 || q.accepting() {
			t.Fatal("revocation reason was not preserved")
		}
	}
}

func TestOutboundQueueConcurrentProducersAndDrain(t *testing.T) {
	const producers = 32
	q, err := newOutboundQueue(config.ResourceLimit{Value: producers})
	if err != nil { t.Fatal(err) }
	var workers sync.WaitGroup
	results := make(chan outboundEnqueueResult, producers)
	start := make(chan struct{})
	for i:=0;i<producers;i++ {
		workers.Add(1)
		go func(){
			defer workers.Done()
			<-start
			results<-q.enqueue([]byte("message"))
		}()
	}
	close(start)
	if !q.requestDrain(4003) { t.Fatal("could not seal the queue") }
	workers.Wait()
	close(results)
	accepted := 0
	for result := range results {
		switch result {
		case outboundAccepted: accepted++
		case outboundUnavailable:
		default: t.Fatal("sealing an adequately sized queue caused saturation")
		}
	}
	drained := 0
	for range q.messages { drained++ }
	if drained != accepted {
		t.Fatalf("sealed queue retained %d of %d accepted messages",drained,accepted)
	}
	q.finishDrain()
}

func TestFinalResponseUsesExistingCapacityAndSealsQueue(t *testing.T) {
	for _, full:=range []bool{false,true} {
		capacity:=int64(2)
		if full {capacity=1}
		q,err:=newOutboundQueue(config.ResourceLimit{Value:capacity})
		if err!=nil {t.Fatal(err)}
		if q.enqueue([]byte("previous"))!=outboundAccepted || !q.beginFinalResponse() ||
			q.accepting() || q.beginFinalResponse() {
			t.Fatal("terminal response reservation failed")
		}
		if q.enqueue([]byte("late"))!=outboundUnavailable {
			t.Fatal("ordinary producer accepted during terminal reconciliation")
		}
		result:=q.enqueueFinalResponse([]byte("logout"),4001)
		if full {
			if result!=outboundSaturated || q.closeStatus()!=websocket.StatusInternalError {
				t.Fatal("terminal response bypassed the existing saturation policy")
			}
			continue
		}
		if result!=outboundAccepted || q.enqueue([]byte("after"))!=outboundUnavailable {
			t.Fatal("terminal response did not seal the queue")
		}
		for _,want:=range []string{"previous","logout"} {
			body,ok:=<-q.messages
			if !ok || string(body)!=want {t.Fatalf("drained %q, want %q",body,want)}
		}
		if _,ok:=<-q.messages;ok {t.Fatal("data followed final response")}
		q.finishDrain()
		if q.closeStatus()!=4001 {t.Fatal("terminal response selected wrong close reason")}
	}
}

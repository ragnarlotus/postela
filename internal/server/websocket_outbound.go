package server

import (
	"fmt"
	"sync"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
)

// outboundQueue belongs to one WebSocket attachment, never to the retained
// session. Saturation permanently stops acceptance and wakes the connection
// runner. Producers do not perform socket I/O or wait for queue capacity.
type outboundQueue struct {
	mu sync.Mutex
	messages chan []byte
	stopped chan struct{}
	closed bool
	closeCode websocket.StatusCode
}

type outboundEnqueueResult uint8

const (
	outboundAccepted outboundEnqueueResult = iota
	outboundUnavailable
	outboundSaturated
)

func outboundQueueCapacity(limit config.ResourceLimit) (int,error) {
	if limit.Automatic || limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) {
		return 0, fmt.Errorf("unresolved or invalid queues.max_pending_responses")
	}
	return int(limit.Value),nil
}

func newOutboundQueue(limit config.ResourceLimit) (*outboundQueue, error) {
	capacity,err:=outboundQueueCapacity(limit)
	if err!=nil { return nil,err }
	return &outboundQueue{
		messages: make(chan []byte, capacity),
		stopped: make(chan struct{}),
	}, nil
}

// enqueue transfers ownership of an already encoded message on success.
// On failure the producer must retain responsibility for any affected
// pending context, not replay the message on another attachment.
func (q *outboundQueue) enqueue(message []byte) outboundEnqueueResult {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return outboundUnavailable
	}
	select {
	case q.messages <- message:
		return outboundAccepted
	default:
		q.stopLocked(websocket.StatusInternalError)
		return outboundSaturated
	}
}

func (q *outboundQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stopLocked(0)
}

func (q *outboundQueue) requestClose(code websocket.StatusCode) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed { return false }
	q.stopLocked(code)
	return true
}

func (q *outboundQueue) stopLocked(code websocket.StatusCode) {
	if q.closed {
		return
	}
	q.closed = true
	q.closeCode = code
	close(q.stopped)
}

// closeStatus retains the first terminal reason across repeated stop calls.
func (q *outboundQueue) closeStatus() websocket.StatusCode {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.closeCode
}

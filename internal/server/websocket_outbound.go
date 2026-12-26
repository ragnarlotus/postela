package server

import (
	"fmt"
	"sync"

	"github.com/coder/websocket"
	"github.com/ragnarlotus/postela/internal/config"
)

// outboundQueue belongs to one WebSocket attachment, never to the retained
// session. Saturation permanently stops acceptance and wakes the connection
// runner. Graceful closure instead seals the queue for its sole writer to
// finish delivering accepted messages. Producers never wait for capacity.
type outboundQueue struct {
	mu sync.Mutex
	messages chan []byte
	stopped chan struct{}
	closed bool
	finalizing bool
	drainCode websocket.StatusCode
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
	if q.closed || q.finalizing || q.drainCode != 0 {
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

// accepting is also used by the reader and operation admission. The
// terminal signal remains separate from a graceful, write-only drain.
func (q *outboundQueue) accepting() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return !q.closed && !q.finalizing && q.drainCode == 0
}

// beginFinalResponse stops ordinary producers and application dispatch while
// a terminal session operation reconciles its resources. The writer may
// still finish already accepted messages; the final response is not yet due.
func (q *outboundQueue) beginFinalResponse() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.finalizing || q.drainCode != 0 {
		return false
	}
	q.finalizing = true
	return true
}

// enqueueFinalResponse atomically appends the terminal operation response
// and seals the queue, so no later application message can follow it.
// The existing capacity and saturation policy still apply: no extra slot,
// blocking producer or false success on an unavailable transport.
func (q *outboundQueue) enqueueFinalResponse(message []byte, code websocket.StatusCode) outboundEnqueueResult {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || !q.finalizing || q.drainCode != 0 || code == 0 {
		return outboundUnavailable
	}
	select {
	case q.messages <- message:
		q.drainCode = code
		close(q.messages)
		return outboundAccepted
	default:
		q.stopLocked(websocket.StatusInternalError)
		return outboundSaturated
	}
}

// requestDrain seals admission without interrupting the writer. Closing
// messages under the same lock as enqueue fixes the finite FIFO of accepted
// messages; an in-progress write must finish before the writer observes the closed channel.
// An already selected terminal reason is never replaced by a drain request.
func (q *outboundQueue) requestDrain(code websocket.StatusCode) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.drainCode != 0 || code == 0 {
		return false
	}
	q.drainCode = code
	close(q.messages)
	return true
}

// finishDrain is called only by the sole writer after consuming the sealed
// channel and completing every write. An intervening terminal failure or
// session revocation may stop a drain immediately and keeps its reason.
func (q *outboundQueue) finishDrain() {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.drainCode != 0 {
		q.stopLocked(q.drainCode)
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

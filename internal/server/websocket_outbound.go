package server

import (
	"fmt"
	"sync"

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
	saturated bool
}

type outboundEnqueueResult uint8

const (
	outboundAccepted outboundEnqueueResult = iota
	outboundUnavailable
	outboundSaturated
)

func newOutboundQueue(limit config.ResourceLimit) (*outboundQueue, error) {
	if limit.Automatic || limit.Value <= 0 || uint64(limit.Value) > uint64(^uint(0)>>1) {
		return nil, fmt.Errorf("unresolved or invalid queues.max_pending_responses")
	}
	return &outboundQueue{
		messages: make(chan []byte, int(limit.Value)),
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
		q.stopLocked(true)
		return outboundSaturated
	}
}

func (q *outboundQueue) stop() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stopLocked(false)
}

func (q *outboundQueue) stopLocked(saturated bool) {
	if q.closed {
		return
	}
	q.closed = true
	q.saturated = saturated
	close(q.stopped)
}

// saturatedClose reports whether the runner must initiate the approved
// 1011 close. The queue retains this reason across repeated stop calls.
func (q *outboundQueue) saturatedClose() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.saturated
}

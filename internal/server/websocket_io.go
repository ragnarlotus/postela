package server

import (
	"context"
	"sync"

	"github.com/coder/websocket"
)

// runWebSocketIO owns the two communication goroutines for one established
// attachment. receive must hand off messages promptly; it must not execute
// mail operations synchronously or write directly to the socket. Operation
// lifetime is independent of this connection-scoped context.
//
// The caller owns registry attachment cleanup. The queue belongs exclusively
// to this connection and must never be reused after the runner returns.
func runWebSocketIO(conn *websocket.Conn, queue *outboundQueue,
	receive func(context.Context, websocket.MessageType, []byte)) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		defer queue.stop()
		for {
			select {
			case <-queue.stopped:
				return
			default:
			}
			kind, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			select {
			case <-queue.stopped:
				return
			default:
				// Keep reading until terminal closure so WebSocket control
				// frames still work, but dispatch no more application data
				// once the queue has been sealed for graceful shutdown.
				if queue.accepting() {
					receive(ctx, kind, data)
				}
			}
		}
	}()
	go func() {
		defer workers.Done()
		defer queue.stop()
		for {
			select {
			case <-queue.stopped:
				return
			default:
			}
			select {
			case <-queue.stopped:
				return
			case message, ok := <-queue.messages:
				if !ok {
					// The sealed channel is empty and every earlier Write
					// completed. Only now initiate the selected close.
					queue.finishDrain()
					return
				}
				// Stop rather than drain after an immediate terminal signal.
				select {
				case <-queue.stopped:
					return
				default:
				}
				if err := conn.Write(ctx, websocket.MessageText, message); err != nil {
					return
				}
			}
		}
	}()

	<-queue.stopped
	if code := queue.closeStatus(); code != 0 {
		// In coder/websocket, cancelling an active Read or Write context
		// closes the transport. Attempt the selected close handshake first, while
		// control-frame I/O is still possible. The library bounds its
		// close attempt; delivery to an unresponsive peer is best effort.
		_ = conn.Close(code, "")
	}
	_ = conn.CloseNow()
	cancel()
	workers.Wait()
}

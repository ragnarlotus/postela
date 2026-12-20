package server

import (
	"fmt"
	"sync"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/session"
)

// imapOperationSlots coordinates operation admission before dialing an
// on-demand IMAP connection. Each declared IMAP operation reserves one
// slot for its lifetime. withOperationIMAP binds the connection to that
// reservation and joins cleanup before it can be released. Persistent monitoring, login
// and local operations are independent of this limit.
//
// Both schedulers share this short-lived admission lock so availability
// changes and queue promotion cannot miss each other. No handler, network
// call or response encoding runs under it.
type imapOperationSlots struct {
	mu sync.Mutex
	capacity int
	sessions map[session.ID]*imapSlotUsage
	queries *queryExecutor
	effects *sideEffectExecutor
}

type imapSlotUsage struct {
	used int
	preferEffects bool
}

func newIMAPOperationSlots(limit config.ResourceLimit) (*imapOperationSlots,error) {
	if limit.Automatic || limit.Value<=0 || uint64(limit.Value)>uint64(^uint(0)>>1) {
		return nil,fmt.Errorf("unresolved or invalid imap.max_connections_per_session")
	}
	return &imapOperationSlots{capacity:int(limit.Value),sessions:make(map[session.ID]*imapSlotUsage)},nil
}

func (s *imapOperationSlots) tryAcquireLocked(id session.ID) bool {
	usage:=s.sessions[id]
	if usage==nil {
		usage=&imapSlotUsage{}
		s.sessions[id]=usage
	}
	if usage.used>=s.capacity {return false}
	usage.used++
	return true
}

// releaseLocked returns a reservation only after its owning handler has
// returned, then promotes waiting work of either class. When both classes
// compete for a single free slot, alternate which class gets first chance;
// each side-effect FIFO and query supersession policy remain independent.
func (s *imapOperationSlots) releaseLocked(id session.ID) {
	usage:=s.sessions[id]
	usage.used--
	if usage.preferEffects {
		s.wakeEffectsLocked(id)
		s.wakeQueriesLocked(id)
	} else {
		s.wakeQueriesLocked(id)
		s.wakeEffectsLocked(id)
	}
	usage.preferEffects=!usage.preferEffects
	if usage.used==0 {delete(s.sessions,id)}
}

func (s *imapOperationSlots) wakeQueriesLocked(id session.ID) {
	if s.queries!=nil {
		if state:=s.queries.sessions[id];state!=nil {s.queries.startLocked(id,state)}
	}
}

func (s *imapOperationSlots) wakeEffectsLocked(id session.ID) {
	if s.effects!=nil {
		if state:=s.effects.sessions[id];state!=nil {s.effects.startLocked(id,state)}
	}
}

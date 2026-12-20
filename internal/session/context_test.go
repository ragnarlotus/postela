package session

import (
	"errors"
	"testing"
	"time"

	"github.com/ragnarlotus/postela/internal/protocol"
)

func TestPresentationContextLifetime(t *testing.T) {
	r := testRegistry(t, 3)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	identity := testIdentity(1)
	first, token, err := registerTestSession(r, identity, "password", 2, time.Minute)
	if err != nil { t.Fatal(err) }
	second, secondToken, err := registerTestSession(r, identity, "password", 2, time.Minute)
	if err != nil { t.Fatal(err) }

	all := protocol.ContextFlags{FolderTree:true,FolderList:true,Quota:true}
	check := func(id ID, want PresentationContext) {
		t.Helper()
		got,err := r.PresentationContext(id)
		if err!=nil || got!=want {
			t.Fatalf("context = %+v (%v); want %+v",got,err,want)
		}
	}
	replace := func(connection Connection, flags protocol.ContextFlags) {
		t.Helper()
		if err := r.ReplacePresentationContext(connection, flags); err!=nil {t.Fatal(err)}
	}
	mark := func(id ID, flags protocol.ContextFlags) PresentationContext {
		t.Helper()
		state,err := r.MarkPendingContexts(id,flags)
		if err!=nil {t.Fatal(err)}
		return state
	}
	complete := func(connection Connection, pending PendingContextUpdates) {
		t.Helper()
		if err:=r.CompletePendingContexts(connection,pending);err!=nil {t.Fatal(err)}
	}

	// New sessions do not assume any view and cannot accumulate disabled
	// context updates before their first attachment.
	check(first.ID,PresentationContext{})
	if state := mark(first.ID,all); state!=(PresentationContext{}) {
		t.Fatal("disabled context was marked pending before attachment")
	}
	_, pendingAttachment, err := r.ReserveAttachment(token,TransportCookie,1)
	if err!=nil {t.Fatal(err)}
	if err:=r.ReplacePresentationContext(pendingAttachment,all);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("unconfirmed attachment changed context")
	}
	if !r.CancelAttachment(pendingAttachment) {t.Fatal("reservation cancellation failed")}
	_, connection, err := attachTestConnection(r,token,TransportCookie,1)
	if err!=nil {t.Fatal(err)}
	_, secondConnection, err := attachTestConnection(r,secondToken,TransportCookie,1)
	if err!=nil {t.Fatal(err)}
	replace(connection,all)
	check(first.ID,PresentationContext{Flags:all})
	check(second.ID,PresentationContext{})

	// A later relevant change retains its own revision even if an earlier
	// refresh covering multiple contexts completes afterwards.
	initial := mark(first.ID,protocol.ContextFlags{FolderTree:true,FolderList:true})
	if initial.Pending.FolderTree==0 || initial.Pending.FolderList==0 || initial.Pending.Quota!=0 {
		t.Fatal("incorrect pending contexts")
	}
	newer := mark(first.ID,protocol.ContextFlags{FolderTree:true,Quota:true})
	if newer.Pending.FolderTree==initial.Pending.FolderTree || newer.Pending.FolderList!=initial.Pending.FolderList || newer.Pending.Quota==0 {
		t.Fatal("new change did not retain independent revision")
	}
	complete(connection,initial.Pending)
	newer.Pending.FolderList=0
	check(first.ID,newer)

	// Disable clears only its own pending state. Reenable preserves the
	// enabled flags but does not restore the discarded indicator.
	withoutTree := protocol.ContextFlags{FolderList:true,Quota:true}
	replace(connection,withoutTree)
	check(first.ID,PresentationContext{Flags:withoutTree,Pending:PendingContextUpdates{Quota:newer.Pending.Quota}})
	if state := mark(first.ID,protocol.ContextFlags{FolderTree:true});state.Pending.FolderTree!=0 {
		t.Fatal("disabled tree accumulated pending changes")
	}
	replace(connection,all)
	check(first.ID,PresentationContext{Flags:all,Pending:PendingContextUpdates{Quota:newer.Pending.Quota}})
	afterEnable := mark(first.ID,protocol.ContextFlags{FolderTree:true})
	if afterEnable.Pending.FolderTree==0 || afterEnable.Pending.FolderTree==newer.Pending.FolderTree {
		t.Fatal("reactivation reused discarded revision")
	}
	complete(connection,newer.Pending)
	afterEnable.Pending.Quota=0
	check(first.ID,afterEnable)
	replace(connection,all)
	check(first.ID,afterEnable)

	// Keep context state through disconnection and a failed upgrade; changes
	// made while disconnected remain pending until the next attachment.
	if !r.Detach(connection,time.Minute) {t.Fatal("detach failed")}
	disconnected := mark(first.ID,all)
	if disconnected.Flags!=all || disconnected.Pending.FolderTree==0 || disconnected.Pending.FolderList==0 || disconnected.Pending.Quota==0 {
		t.Fatal("disconnection lost context or pending changes")
	}
	if err:=r.ReplacePresentationContext(connection,protocol.ContextFlags{});!errors.Is(err,ErrInvalidSession) {
		t.Fatal("detached socket changed retained context")
	}
	if err:=r.CompletePendingContexts(connection,disconnected.Pending);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("detached socket completed retained pending work")
	}
	_, failedReconnect, err := r.ReserveAttachment(token,TransportCookie,1)
	if err!=nil {t.Fatal(err)}
	if !r.CancelAttachment(failedReconnect) {t.Fatal("failed reconnect cancellation failed")}
	check(first.ID,disconnected)

	_, next, err := attachTestConnection(r,token,TransportCookie,1)
	if err!=nil || next==connection {t.Fatal("reconnection failed",err)}
	check(first.ID,disconnected)
	if err:=r.CompletePendingContexts(connection,disconnected.Pending);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("old attachment completed current work")
	}
	if err:=r.ReplacePresentationContext(connection,protocol.ContextFlags{});!errors.Is(err,ErrInvalidSession) {
		t.Fatal("old attachment replaced current context")
	}
	complete(next,disconnected.Pending)
	check(first.ID,PresentationContext{Flags:all})
	replace(secondConnection,protocol.ContextFlags{Quota:true})
	other := mark(second.ID,all)
	if other.Pending.FolderTree!=0 || other.Pending.FolderList!=0 || other.Pending.Quota==0 {
		t.Fatal("second session did not keep independent flags")
	}
	check(first.ID,PresentationContext{Flags:all})

	// Null is represented by the parser as zero flags; replace clears all
	// pending indicators without invalidating the session or its sibling.
	mark(first.ID,all)
	replace(next,protocol.ContextFlags{})
	check(first.ID,PresentationContext{})
	check(second.ID,other)
	if !r.Detach(next,time.Minute) {t.Fatal("second detach failed")}
	now = now.Add(time.Minute)
	if _,err:=r.PresentationContext(first.ID);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("expired context remained readable")
	}
	if _,err:=r.MarkPendingContexts(first.ID,all);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("expired session accepted pending updates")
	}
	if _,ok:=r.Expire(first.ID,now);!ok {t.Fatal("expired context was not released")}
	if _,ok:=r.Invalidate(second.ID);!ok {t.Fatal("session invalidation failed")}
	if _,err:=r.PresentationContext(second.ID);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("revoked context remained readable")
	}
	if err:=r.CompletePendingContexts(secondConnection,other.Pending);!errors.Is(err,ErrInvalidSession) {
		t.Fatal("revoked attachment completed pending work")
	}
}

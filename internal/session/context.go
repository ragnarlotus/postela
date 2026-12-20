package session

import (
	"fmt"

	"github.com/ragnarlotus/postela/internal/protocol"
)

// PendingContextUpdates holds the revision of the newest outstanding update
// for each presentation context. Zero means no pending update. These are
// internal revision markers, not client request IDs or queued payloads.
type PendingContextUpdates struct {
	FolderTree uint64
	FolderList uint64
	Quota uint64
}

// PresentationContext is a credential-free, value-only snapshot of a
// session's context flags and pending state under RTSN008 and RTSN017. Listing
// parameters and their stale-view checks belong to the listing implementation.
type PresentationContext struct {
	Flags protocol.ContextFlags
	Pending PendingContextUpdates
}

// ReplacePresentationContext applies a complete validated replacement from
// the exact confirmed attachment. Disabling a context discards its pending
// update; enabling one does not create an update. Neither action queries IMAP.
func (r *Registry) ReplacePresentationContext(connection Connection, flags protocol.ContextFlags) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.connected || entry.generation != connection.Generation {
		return ErrInvalidSession
	}
	entry.presentation.Flags = flags
	if !flags.FolderTree {
		entry.presentation.Pending.FolderTree = 0
	}
	if !flags.FolderList {
		entry.presentation.Pending.FolderList = 0
	}
	if !flags.Quota {
		entry.presentation.Pending.Quota = 0
	}
	return nil
}

// PresentationContext returns independent state for any still-valid session,
// including one temporarily disconnected or waiting for its first attachment.
func (r *Registry) PresentationContext(id ID) (PresentationContext, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil || !entry.validAt(r.now()) {
		return PresentationContext{}, ErrInvalidSession
	}
	return entry.presentation, nil
}

// MarkPendingContexts records new relevant changes without retaining events,
// payloads or intermediate snapshots. Only enabled affected contexts receive
// a revision. The caller determines applicability to the active listing or
// other operation-specific view. Repeated changes replace the marker, so a
// completion for an older revision cannot clear newer work.
func (r *Registry) MarkPendingContexts(id ID, affected protocol.ContextFlags) (PresentationContext, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil || !entry.validAt(r.now()) {
		return PresentationContext{}, ErrInvalidSession
	}
	flags := entry.presentation.Flags
	tree := flags.FolderTree && affected.FolderTree
	list := flags.FolderList && affected.FolderList
	quota := flags.Quota && affected.Quota
	if !tree && !list && !quota {
		return entry.presentation, nil
	}
	revision := entry.contextRevision + 1
	if revision == 0 {
		return PresentationContext{}, fmt.Errorf("pending context revision exhausted")
	}
	entry.contextRevision = revision
	if tree {
		entry.presentation.Pending.FolderTree = revision
	}
	if list {
		entry.presentation.Pending.FolderList = revision
	}
	if quota {
		entry.presentation.Pending.Quota = revision
	}
	return entry.presentation, nil
}

// CompletePendingContexts clears only the supplied still-current markers,
// after a corresponding recovery update succeeds or fails with its final
// error. Only a current confirmed attachment may complete delivery. The
// operation layer owns applicability, retries and marking uncertain delivery
// pending again; this method never clears a newer independent change.
func (r *Registry) CompletePendingContexts(connection Connection, completed PendingContextUpdates) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.connected || entry.generation != connection.Generation {
		return ErrInvalidSession
	}
	pending := &entry.presentation.Pending
	if completed.FolderTree != 0 && pending.FolderTree == completed.FolderTree {
		pending.FolderTree = 0
	}
	if completed.FolderList != 0 && pending.FolderList == completed.FolderList {
		pending.FolderList = 0
	}
	if completed.Quota != 0 && pending.Quota == completed.Quota {
		pending.Quota = 0
	}
	return nil
}

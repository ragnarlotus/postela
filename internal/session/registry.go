package session

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

var (
	ErrInvalidSession = errors.New("invalid session")
	ErrGlobalSessionLimit = errors.New("global-session-limit-reached")
	ErrAccountSessionLimit = errors.New("account-session-limit-reached")
	ErrSessionAlreadyConnected = errors.New("session already has a connection")
)

// ID is an internal, non-credential identifier. The registry indexes the
// SHA-256 digest of the random opaque token, not the token itself.
type ID [sha256.Size]byte

type Transport string

const (
	TransportCookie Transport = "cookie"
	TransportBearer Transport = "bearer"
)

// Identity contains the immutable account and protocol binding. Empty
// ClientID represents the absence of an application identifier.
type Identity struct {
	AccountID       int64
	Email           string
	ClientID        string
	Transport       Transport
	ProtocolVersion int64
}

// Session is a credential-free snapshot suitable for lifecycle coordination.
type Session struct {
	ID ID
	Identity
}

// Connection identifies a particular attachment of a WebSocket. A stale
// disconnect callback must not detach a newer connection for the same session.
type Connection struct {
	SessionID ID
	Generation uint64
}

// InitialPreferenceDiagnostics contains only the conditions detected while
// resolving login preferences. It is not part of the credential or identity.
type InitialPreferenceDiagnostics struct {
	PageSizeUnavailable bool
	UnavailableSpecialFolders []string
}

type registryEntry struct {
	session     Session
	password    string
	expiresAt   time.Time
	connected   bool
	attaching   bool
	generation  uint64
	initialPreferences InitialPreferenceDiagnostics
	presentation PresentationContext
	contextRevision uint64
	expirationTimer *time.Timer
}

// Registry manages process-local session state independently of the HTTP
// and WebSocket transports. The service must coordinate monitoring ownership,
// storage, and resource cleanup around registration and invalidation.
type Registry struct {
	// Serialize only login completion, not IMAP authentication or monitoring.
	admissionMu sync.Mutex
	mu          sync.Mutex
	entries     map[ID]*registryEntry
	globalLimit int64
	now         func() time.Time
	onExpiration func(Session, time.Time)
	expirationStopped bool
	expirationWorkers sync.WaitGroup
}

func NewRegistry(globalLimit int64) (*Registry, error) {
	if globalLimit <= 0 {
		return nil, fmt.Errorf("session limit must be resolved to a positive integer")
	}
	return &Registry{
		entries: make(map[ID]*registryEntry),
		globalLimit: globalLimit,
		now: time.Now,
	}, nil
}

// Register completes admission only after independent IMAP authentication
// and all login prerequisites, while the caller coordinates the account's
// lifecycle (including monitoring, deletion and preference operations).
// identity must contain the authenticated email but no AccountID yet.
// persist must commit the login transaction and return its positive account
// ID, or return an error without committing. It must not call Register.
// Capacity is checked and the token generated before persistence; a session
// becomes visible only after persistence succeeds. The admission mutex
// serializes this short completion stage, while the state mutex is never
// held during persistence. No other login can consume the available slot.
// The raw token is returned once and is not retained by the registry.
func (r *Registry) Register(identity Identity, password string, accountLimit int64, initialWindow time.Duration, persist func() (int64, error)) (Session, string, error) {
	if identity.AccountID != 0 || identity.Email == "" || identity.ProtocolVersion <= 0 ||
		(identity.Transport != TransportCookie && identity.Transport != TransportBearer) ||
		accountLimit <= 0 || initialWindow <= 0 || persist == nil {
		return Session{}, "", fmt.Errorf("invalid session registration")
	}

	r.admissionMu.Lock()
	defer r.admissionMu.Unlock()

	r.mu.Lock()
	now := r.now()
	var total, account int64
	for _, entry := range r.entries {
		if !entry.validAt(now) {
			continue
		}
		total++
		if entry.session.Email == identity.Email {
			account++
		}
	}
	r.mu.Unlock()
	if total >= r.globalLimit {
		return Session{}, "", ErrGlobalSessionLimit
	}
	if account >= accountLimit {
		return Session{}, "", ErrAccountSessionLimit
	}

	var token string
	var id ID
	for {
		var entropy [32]byte
		if _, err := rand.Read(entropy[:]); err != nil {
			return Session{}, "", fmt.Errorf("generate session token: %w", err)
		}
		token = base64.RawURLEncoding.EncodeToString(entropy[:])
		id = ID(sha256.Sum256([]byte(token)))
		r.mu.Lock()
		_, exists := r.entries[id]
		r.mu.Unlock()
		if !exists {
			break
		}
	}

	accountID, err := persist()
	if err != nil {
		return Session{}, "", fmt.Errorf("persist authenticated login: %w", err)
	}
	if accountID <= 0 {
		return Session{}, "", fmt.Errorf("login persistence returned invalid account ID")
	}
	identity.AccountID = accountID
	s := Session{ID: id, Identity: identity}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := &registryEntry{
		session: s, password: password,
		expiresAt: r.now().Add(initialWindow),
	}
	r.entries[id] = entry
	r.scheduleExpiration(entry)
	return s, token, nil
}

// SetInitialPreferenceDiagnostics retains the login diagnostics before the
// token is delivered. Their lifetime is bounded by the session entry.
func (r *Registry) SetInitialPreferenceDiagnostics(id ID, diagnostics InitialPreferenceDiagnostics) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil || !entry.validAt(r.now()) || entry.generation != 0 {
		return ErrInvalidSession
	}
	entry.initialPreferences = InitialPreferenceDiagnostics{
		PageSizeUnavailable: diagnostics.PageSizeUnavailable,
		UnavailableSpecialFolders: slices.Clone(diagnostics.UnavailableSpecialFolders),
	}
	return nil
}

// TakeInitialPreferenceDiagnostics transfers the pending diagnostics once,
// only to the current confirmed attachment. Failed upgrades do not consume
// them. The caller owns delivery; no old notification is replayed.
func (r *Registry) TakeInitialPreferenceDiagnostics(connection Connection) (InitialPreferenceDiagnostics, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.connected || entry.generation != connection.Generation {
		return InitialPreferenceDiagnostics{}, ErrInvalidSession
	}
	diagnostics := entry.initialPreferences
	entry.initialPreferences = InitialPreferenceDiagnostics{}
	return diagnostics, nil
}

// Lookup validates the token, its bound transport and the current protocol
// revision. Expired sessions are never returned even before their timer callback runs.
func (r *Registry) Lookup(token string, transport Transport, protocolVersion int64) (Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.lookup(token, transport, protocolVersion, r.now())
	if entry == nil {
		return Session{}, ErrInvalidSession
	}
	return entry.session, nil
}

// ReserveAttachment validates the token and atomically reserves the single
// WebSocket slot before upgrade. A reservation is not an established
// connection and never suspends or extends the existing session deadline.
// The caller must confirm a successful upgrade or cancel a failed one.
func (r *Registry) ReserveAttachment(token string, transport Transport, protocolVersion int64) (Session, Connection, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.lookup(token, transport, protocolVersion, r.now())
	if entry == nil {
		return Session{}, Connection{}, ErrInvalidSession
	}
	if entry.connected || entry.attaching {
		return Session{}, Connection{}, ErrSessionAlreadyConnected
	}
	entry.attaching = true
	entry.generation++
	return entry.session, Connection{SessionID: entry.session.ID, Generation: entry.generation}, nil
}

// ConfirmAttachment activates a reserved slot only after successful upgrade.
// An expired or invalidated session cannot be revived by completing an
// outstanding handshake. The caller must close a socket if confirmation fails.
func (r *Registry) ConfirmAttachment(connection Connection) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.attaching || entry.generation != connection.Generation ||
		!entry.validAt(r.now()) {
		return ErrInvalidSession
	}
	entry.attaching = false
	entry.connected = true
	entry.expiresAt = time.Time{}
	r.cancelExpiration(entry)
	return nil
}

// CancelAttachment releases an unsuccessful upgrade reservation without
// changing the original expiry. A stale cancellation cannot affect a newer
// reservation or an established connection.
func (r *Registry) CancelAttachment(connection Connection) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.attaching || entry.generation != connection.Generation {
		return false
	}
	entry.attaching = false
	return true
}

// IsAttached reports whether this exact established attachment remains valid.
func (r *Registry) IsAttached(connection Connection) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	return entry != nil && entry.connected && entry.generation == connection.Generation
}

// Detach preserves the session for the caller's resolved reconnection budget.
// It does not extend an existing disconnected session or resurrect a revoked
// session. A stale connection handle has no effect.
func (r *Registry) Detach(connection Connection, retention time.Duration) bool {
	if retention <= 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.connected || entry.generation != connection.Generation {
		return false
	}
	entry.connected = false
	entry.expiresAt = r.now().Add(retention)
	r.scheduleExpiration(entry)
	return true
}

// Password returns credentials only for a currently valid session. Callers
// must not persist, log or retain them beyond the authorized operation.
func (r *Registry) Password(id ID) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil || !entry.validAt(r.now()) {
		return "", ErrInvalidSession
	}
	return entry.password, nil
}

// Invalidate revokes the token and releases the registry's credential
// reference immediately. The service owns cancellation and connection closure.
func (r *Registry) Invalidate(id ID) (Session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil {
		return Session{}, false
	}
	r.removeEntry(id, entry)
	return entry.session, true
}

// InvalidateAttachment revokes an explicit logout immediately, conditional
// on the exact authenticated WebSocket generation that requested it. A
// stale reader cannot revoke a replacement attachment. The service must
// reconcile monitoring ownership under the account lifecycle lease before
// confirming logout; no network or storage work runs under the registry lock.
func (r *Registry) InvalidateAttachment(connection Connection) (Session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[connection.SessionID]
	if entry == nil || !entry.connected || entry.generation != connection.Generation {
		return Session{}, false
	}
	r.removeEntry(connection.SessionID, entry)
	return entry.session, true
}

// StartExpiration installs the service's expiration callback before admission.
// The callback must coordinate the account lifecycle and call Expire with
// the supplied deadline. It runs outside the registry lock.
func (r *Registry) StartExpiration(callback func(Session, time.Time)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if callback == nil || r.onExpiration != nil || r.expirationStopped || len(r.entries) != 0 {
		return fmt.Errorf("invalid session expiration startup")
	}
	r.onExpiration = callback
	return nil
}

// scheduleExpiration and cancelExpiration require the registry lock.
func (r *Registry) scheduleExpiration(entry *registryEntry) {
	r.cancelExpiration(entry)
	if r.onExpiration == nil || r.expirationStopped {
		return
	}
	s, deadline, callback := entry.session, entry.expiresAt, r.onExpiration
	r.expirationWorkers.Add(1)
	entry.expirationTimer = time.AfterFunc(deadline.Sub(r.now()), func() {
		defer r.expirationWorkers.Done()
		callback(s, deadline)
	})
}

func (r *Registry) cancelExpiration(entry *registryEntry) {
	if entry.expirationTimer != nil {
		if entry.expirationTimer.Stop() {
			r.expirationWorkers.Done()
		}
		entry.expirationTimer = nil
	}
}

// StopExpiration prevents further scheduling and cancels outstanding timers.
// Call WaitExpiration afterwards to join callbacks already running. A
// shutdown must stop admission and join callbacks before finalizing resources.
func (r *Registry) StopExpiration() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.expirationStopped = true
	for _, entry := range r.entries {
		r.cancelExpiration(entry)
	}
}

func (r *Registry) WaitExpiration() {
	r.expirationWorkers.Wait()
}

// Expire removes only the still-expired session at the supplied deadline.
// A confirmed attachment, a newer deadline, or prior invalidation makes
// a late timer harmless. The service holds the corresponding account lease.
func (r *Registry) Expire(id ID, deadline time.Time) (Session, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry := r.entries[id]
	if entry == nil || !entry.expiresAt.Equal(deadline) || entry.validAt(r.now()) {
		return Session{}, false
	}
	r.removeEntry(id, entry)
	return entry.session, true
}

func (r *Registry) removeEntry(id ID, entry *registryEntry) {
	r.cancelExpiration(entry)
	entry.password = ""
	entry.initialPreferences = InitialPreferenceDiagnostics{}
	entry.presentation = PresentationContext{}
	delete(r.entries, id)
}

func (r *Registry) lookup(token string, transport Transport, protocolVersion int64, now time.Time) *registryEntry {
	if len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return nil
	}
	id := ID(sha256.Sum256([]byte(token)))
	entry := r.entries[id]
	if entry == nil || !entry.validAt(now) || entry.session.Transport != transport ||
		entry.session.ProtocolVersion != protocolVersion {
		return nil
	}
	return entry
}

func (entry *registryEntry) validAt(now time.Time) bool {
	return entry.connected || now.Before(entry.expiresAt)
}

// AccountSessions returns a credential-free snapshot of all currently valid
// sessions for one account, including sessions awaiting a first connection
// or a reconnection. Expired entries remain available for their expiry callback.
// The caller must coordinate account lifecycle changes around any decision
// based on this snapshot, including monitoring and preference transactions.
func (r *Registry) AccountSessions(accountID int64) []Session {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.now()
	sessions := make([]Session, 0)
	for _, entry := range r.entries {
		if entry.session.AccountID == accountID && entry.validAt(now) {
			sessions = append(sessions, entry.session)
		}
	}
	return sessions
}

// InvalidateAccount revokes every session for an account atomically, including
// disconnected and expired entries not yet cleaned up. Returned identities
// contain no credentials. The caller must prevent conflicting admission and
// coordinate resource cleanup and socket closure with the account lifecycle.
func (r *Registry) InvalidateAccount(accountID int64) []Session {
	r.mu.Lock()
	defer r.mu.Unlock()

	sessions := make([]Session, 0)
	for id, entry := range r.entries {
		if entry.session.AccountID != accountID {
			continue
		}
		r.removeEntry(id, entry)
		sessions = append(sessions, entry.session)
	}
	return sessions
}

// InvalidateAll is terminal service cleanup. The caller must first stop and
// join admission and other session-producing work. Revoke even expired or
// disconnected sessions, and release credentials and initial diagnostics.
func (r *Registry) InvalidateAll() []Session {
	r.admissionMu.Lock()
	defer r.admissionMu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	removed := make([]Session, 0, len(r.entries))
	for id, entry := range r.entries {
		removed = append(removed, entry.session)
		r.removeEntry(id, entry)
	}
	return removed
}

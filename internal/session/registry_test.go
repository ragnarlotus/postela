package session

import (
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testRegistry(t *testing.T, globalLimit int64) *Registry {
	t.Helper()
	registry, err := NewRegistry(globalLimit)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

func testIdentity(accountID int64) Identity {
	return Identity{
		AccountID: accountID, Email: fmt.Sprintf("user%d@example.com", accountID), ClientID: "test-client",
		Transport: TransportCookie, ProtocolVersion: 1,
	}
}

// registerTestSession models the persistence of a known fixture account.
func registerTestSession(r *Registry, identity Identity, password string, limit int64, window time.Duration) (Session, string, error) {
	id := identity.AccountID
	identity.AccountID = 0
	return r.Register(identity, password, limit, window, func() (int64, error) { return id, nil })
}

// attachTestConnection represents an already successful WebSocket upgrade.
func attachTestConnection(r *Registry, token string, transport Transport, version int64) (Session, Connection, error) {
	s, connection, err := r.ReserveAttachment(token, transport, version)
	if err != nil {
		return Session{}, Connection{}, err
	}
	if err := r.ConfirmAttachment(connection); err != nil {
		r.CancelAttachment(connection)
		return Session{}, Connection{}, err
	}
	return s, connection, nil
}

func TestRegistryTokensAndBindings(t *testing.T) {
	r := testRegistry(t, 10)
	identity := testIdentity(1)
	first, token1, err := registerTestSession(r, identity, "first-password", 3, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	identity.Transport = TransportBearer
	second, token2, err := registerTestSession(r, identity, "second-password", 3, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID == second.ID || token1 == token2 {
		t.Fatal("sessions share token or identity")
	}
	for _, token := range []string{token1, token2} {
		decoded, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil || len(decoded) != 32 {
			t.Fatal("token is not a 256-bit opaque credential")
		}
	}
	if got, err := r.Lookup(token1, TransportCookie, 1); err != nil || got != first {
		t.Fatalf("cookie lookup: %v, %v", got, err)
	}
	if got, err := r.Lookup(token2, TransportBearer, 1); err != nil || got != second {
		t.Fatalf("bearer lookup: %v, %v", got, err)
	}
	for _, tc := range []struct {
		token string
		transport Transport
		version int64
	}{
		{token1, TransportBearer, 1},
		{token2, TransportCookie, 1},
		{token1, TransportCookie, 2},
		{"invalid-token", TransportCookie, 1},
	} {
		if _, err := r.Lookup(tc.token, tc.transport, tc.version); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("invalid binding accepted")
		}
	}
	if password, err := r.Password(first.ID); err != nil || password != "first-password" {
		t.Fatal("incorrect session credentials")
	}
	if _, ok := r.Invalidate(first.ID); !ok {
		t.Fatal("session invalidation failed")
	}
	if _, err := r.Password(first.ID); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked credentials accessible")
	}
	if _, err := r.Lookup(token1, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked token accepted")
	}
	if password, err := r.Password(second.ID); err != nil || password != "second-password" {
		t.Fatal("invalidation affected another session")
	}
	restarted := testRegistry(t, 10)
	if _, err := restarted.Lookup(token2, TransportBearer, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("restart retained session")
	}
}

func TestRegistryConnectionLifetime(t *testing.T) {
	r := testRegistry(t, 1)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	s, token, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, first, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if _, _, err := attachTestConnection(r, token, TransportCookie, 1); !errors.Is(err, ErrSessionAlreadyConnected) {
		t.Fatal("duplicate connection accepted")
	}
	if !r.Detach(first, time.Minute) {
		t.Fatal("detach failed")
	}
	now = now.Add(30*time.Second)
	got, second, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil || got != s || second == first {
		t.Fatal("valid reconnection failed")
	}
	if r.Detach(first, time.Hour) {
		t.Fatal("stale connection detached current connection")
	}
	if !r.Detach(second, time.Minute) {
		t.Fatal("second detach failed")
	}
	if r.Detach(second, time.Hour) {
		t.Fatal("repeated detach extended retention")
	}
	now = now.Add(time.Minute)
	if _, _, err := attachTestConnection(r, token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("expired session accepted")
	}
	if _, err := r.Password(s.ID); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("expired credentials accessible")
	}
	expired, ok := r.Expire(s.ID, r.entries[s.ID].expiresAt)
	if !ok || expired != s || len(r.entries) != 0 {
		t.Fatal("expired session was not released")
	}
}

func TestRegistryLimitsIncludeDisconnectedSessions(t *testing.T) {
	r := testRegistry(t, 2)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	first, _, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute); !errors.Is(err, ErrAccountSessionLimit) {
		t.Fatal("account limit ignored")
	}
	if _, _, err := registerTestSession(r, testIdentity(2), "password", 3, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := registerTestSession(r, testIdentity(3), "password", 3, time.Minute); !errors.Is(err, ErrGlobalSessionLimit) {
		t.Fatal("global limit ignored")
	}
	now = now.Add(time.Minute)
	if _, _, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute); err != nil {
		t.Fatal("expired session consumed capacity")
	}
	expired, ok := r.Expire(first.ID, r.entries[first.ID].expiresAt)
	if !ok || expired != first {
		t.Fatal("expired login was not retained for cleanup")
	}
}

func TestRegistryConcurrentAdmission(t *testing.T) {
	r := testRegistry(t, 10)
	var successful atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := registerTestSession(r, testIdentity(1), "password", 3, time.Minute); err == nil {
				successful.Add(1)
			} else if !errors.Is(err, ErrAccountSessionLimit) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if successful.Load() != 3 || len(r.entries) != 3 {
		t.Fatalf("concurrent admission exceeded limit: %d", successful.Load())
	}
}

func TestRegistryRejectsUnresolvedLimits(t *testing.T) {
	if _, err := NewRegistry(0); err == nil {
		t.Fatal("unresolved global limit accepted")
	}
	r := testRegistry(t, 1)
	if _, _, err := registerTestSession(r, testIdentity(1), "password", 0, time.Minute); err == nil {
		t.Fatal("unresolved account limit accepted")
	}
	if _, _, err := registerTestSession(r, testIdentity(1), "password", 1, 0); err == nil {
		t.Fatal("unresolved initial window accepted")
	}
	if len(r.entries) != 0 {
		t.Fatal("invalid registration created session")
	}
}

func TestRegistryAccountSessions(t *testing.T) {
	r := testRegistry(t, 10)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }

	firstIdentity := testIdentity(1)
	firstIdentity.ClientID = "desktop"
	first, token1, err := registerTestSession(r, firstIdentity, "first-password", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, connection, err := attachTestConnection(r, token1, TransportCookie, 1)
	if err != nil {
		t.Fatal(err)
	}
	secondIdentity := testIdentity(1)
	secondIdentity.ClientID = "mobile"
	second, token2, err := registerTestSession(r, secondIdentity, "second-password", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, secondConnection, err := attachTestConnection(r, token2, TransportCookie, 1)
	if err != nil || !r.Detach(secondConnection, time.Hour) {
		t.Fatal("failed to create disconnected session")
	}
	thirdIdentity := testIdentity(1)
	thirdIdentity.ClientID = ""
	third, _, err := registerTestSession(r, thirdIdentity, "third-password", 5, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expired, _, err := registerTestSession(r, testIdentity(1), "expired-password", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	other, _, err := registerTestSession(r, testIdentity(2), "other-password", 5, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	now = now.Add(time.Minute)
	got := r.AccountSessions(1)
	want := map[ID]Session{first.ID: first, second.ID: second, third.ID: third}
	if len(got) != len(want) {
		t.Fatalf("account session count = %d, want %d", len(got), len(want))
	}
	for _, s := range got {
		if expected, ok := want[s.ID]; !ok || s != expected {
			t.Fatal("wrong session returned for account")
		}
		delete(want, s.ID)
	}
	if len(want) != 0 {
		t.Fatal("valid session omitted")
	}
	got[0].ClientID = "modified"
	for _, s := range r.AccountSessions(1) {
		if s.ClientID == "modified" {
			t.Fatal("snapshot modified registry")
		}
	}
	if sessions := r.AccountSessions(2); len(sessions) != 1 || sessions[0] != other {
		t.Fatal("account isolation failed")
	}
	if sessions := r.AccountSessions(3); len(sessions) != 0 {
		t.Fatal("unexpected sessions for unknown account")
	}
	if !r.Detach(connection, time.Hour) {
		t.Fatal("first connection was affected")
	}
	removed, ok := r.Expire(expired.ID, r.entries[expired.ID].expiresAt)
	if !ok || removed != expired {
		t.Fatal("account snapshot removed expired entries before cleanup")
	}
}

func TestRegistryInvalidateAccount(t *testing.T) {
	r := testRegistry(t, 10)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	first, token1, err := registerTestSession(r, testIdentity(1), "first-password", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, connection, err := attachTestConnection(r, token1, TransportCookie, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, token2, err := registerTestSession(r, testIdentity(1), "second-password", 5, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expired, token3, err := registerTestSession(r, testIdentity(1), "expired-password", 5, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	other, otherToken, err := registerTestSession(r, testIdentity(2), "other-password", 5, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)

	// Retain the old entries solely to verify credential references are
	// cleared even when an entry was already expired before invalidation.
	oldEntries := []*registryEntry{r.entries[first.ID], r.entries[second.ID], r.entries[expired.ID]}
	removed := r.InvalidateAccount(1)
	want := map[ID]Session{first.ID: first, second.ID: second, expired.ID: expired}
	if len(removed) != len(want) {
		t.Fatal("invalidation missed account sessions")
	}
	for _, s := range removed {
		if expected, ok := want[s.ID]; !ok || s != expected {
			t.Fatal("wrong session invalidated")
		}
		delete(want, s.ID)
		if _, err := r.Password(s.ID); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("invalidated password accessible")
		}
	}
	if len(want) != 0 {
		t.Fatal("session omitted during invalidation")
	}
	for _, entry := range oldEntries {
		if entry.password != "" {
			t.Fatal("credential reference retained")
		}
	}
	for _, token := range []string{token1, token2, token3} {
		if _, err := r.Lookup(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("invalidated token accepted")
		}
	}
	if r.Detach(connection, time.Hour) {
		t.Fatal("stale connection resurrected invalidated session")
	}
	if sessions := r.InvalidateAccount(1); len(sessions) != 0 {
		t.Fatal("repeat invalidation returned already removed sessions")
	}
	if _, ok := r.Expire(connection.SessionID, now); ok {
		t.Fatal("invalidated session returned for duplicate cleanup")
	}
	if s, err := r.Lookup(otherToken, TransportCookie, 1); err != nil || s != other {
		t.Fatal("another account was invalidated")
	}
	if password, err := r.Password(other.ID); err != nil || password != "other-password" {
		t.Fatal("another account lost credentials")
	}
}

func TestRegistryFailedUpgradePreservesOriginalDeadline(t *testing.T) {
	r := testRegistry(t, 1)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	s, token, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		now = now.Add(15*time.Second)
		_, reservation, err := r.ReserveAttachment(token, TransportCookie, 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.ReserveAttachment(token, TransportCookie, 1); !errors.Is(err, ErrSessionAlreadyConnected) {
			t.Fatal("duplicate upgrade reservation accepted")
		}
		if r.Detach(reservation, time.Hour) {
			t.Fatal("failed upgrade treated as a disconnection")
		}
		if !r.CancelAttachment(reservation) || r.CancelAttachment(reservation) {
			t.Fatal("upgrade cancellation was not one-shot")
		}
		if err := r.ConfirmAttachment(reservation); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("cancelled reservation confirmed")
		}
	}
	now = now.Add(15*time.Second)
	if _, _, err := r.ReserveAttachment(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("failed upgrades extended initial deadline")
	}
	if expired, ok := r.Expire(s.ID, r.entries[s.ID].expiresAt); !ok || expired != s {
		t.Fatal("expired session not released")
	}
}

func TestRegistryUpgradeCannotConfirmExpiredOrRevokedSession(t *testing.T) {
	for _, revoke := range []bool{false,true} {
		r := testRegistry(t, 1)
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		r.now = func() time.Time { return now }
		s, token, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		_, reservation, err := r.ReserveAttachment(token, TransportCookie, 1)
		if err != nil {
			t.Fatal(err)
		}
		if revoke {
			r.Invalidate(s.ID)
		} else {
			now = now.Add(time.Minute)
		}
		if err := r.ConfirmAttachment(reservation); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("invalid session revived by pending upgrade")
		}
		if _, err := r.Lookup(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
			t.Fatal("invalid session accepted")
		}
		if !revoke {
			if expired, ok := r.Expire(s.ID, r.entries[s.ID].expiresAt); !ok || expired != s {
				t.Fatal("pending upgrade prevented expiry")
			}
		}
	}
}

func TestRegistryAttachmentGenerationAndReconnectDeadline(t *testing.T) {
	r := testRegistry(t, 1)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	s, token, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, first, err := r.ReserveAttachment(token, TransportCookie, 1)
	if err != nil || !r.CancelAttachment(first) {
		t.Fatal("first reservation failed")
	}
	_, second, err := r.ReserveAttachment(token, TransportCookie, 1)
	if err != nil || first == second {
		t.Fatal("new reservation did not advance generation")
	}
	if r.CancelAttachment(first) || !errors.Is(r.ConfirmAttachment(first), ErrInvalidSession) {
		t.Fatal("stale reservation affected current upgrade")
	}
	if err := r.ConfirmAttachment(second); err != nil {
		t.Fatal(err)
	}
	if r.CancelAttachment(second) || !errors.Is(r.ConfirmAttachment(second), ErrInvalidSession) {
		t.Fatal("confirmed attachment remained pending")
	}
	now = now.Add(time.Hour)
	if got, err := r.Lookup(token, TransportCookie, 1); err != nil || got != s {
		t.Fatal("successful attachment did not suspend expiry")
	}
	if !r.Detach(second, time.Minute) {
		t.Fatal("disconnect failed")
	}
	now = now.Add(30*time.Second)
	_, third, err := r.ReserveAttachment(token, TransportCookie, 1)
	if err != nil || !r.CancelAttachment(third) {
		t.Fatal("failed reconnect reservation")
	}
	now = now.Add(30*time.Second)
	if _, _, err := r.ReserveAttachment(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("failed reconnect extended disconnected-session deadline")
	}
}

func TestRegistryConcurrentUpgradeReservation(t *testing.T) {
	r := testRegistry(t, 1)
	_, token, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var successes atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := r.ReserveAttachment(token, TransportCookie, 1); err == nil {
				successes.Add(1)
			} else if !errors.Is(err, ErrSessionAlreadyConnected) {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatal("multiple concurrent upgrade reservations accepted")
	}
}

func TestRegistryAdmissionBeforePersistence(t *testing.T) {
	r := testRegistry(t, 2)
	identity := testIdentity(1)
	identity.AccountID = 0
	calls := 0
	persist := func() (int64, error) {
		calls++
		return 1, nil
	}
	if _, _, err := r.Register(identity, "password", 1, time.Minute, persist); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(identity, "password", 1, time.Minute, persist); !errors.Is(err, ErrAccountSessionLimit) {
		t.Fatal("account limit ignored")
	}
	if calls != 1 {
		t.Fatal("rejected admission invoked persistence")
	}
	if _, _, err := registerTestSession(r, testIdentity(2), "password", 1, time.Minute); err != nil {
		t.Fatal(err)
	}
	identity.Email = "new@example.com"
	if _, _, err := r.Register(identity, "password", 1, time.Minute, persist); !errors.Is(err, ErrGlobalSessionLimit) {
		t.Fatal("global limit ignored")
	}
	if calls != 1 {
		t.Fatal("global rejection invoked persistence")
	}
}

func TestRegistryPersistenceFailureReleasesAdmission(t *testing.T) {
	r := testRegistry(t, 1)
	identity := testIdentity(1)
	identity.AccountID = 0
	failure := errors.New("persistence failure")
	s, token, err := r.Register(identity, "password", 1, time.Minute, func() (int64, error) {
		if len(r.AccountSessions(1)) != 0 {
			t.Fatal("session visible before persistence")
		}
		return 0, failure
	})
	if !errors.Is(err, failure) || token != "" || s != (Session{}) || len(r.entries) != 0 {
		t.Fatal("failed persistence published a session")
	}
	if _, _, err := registerTestSession(r, testIdentity(1), "password", 1, time.Minute); err != nil {
		t.Fatal("failed persistence consumed capacity")
	}
}

func TestRegistryInitialDeadlineStartsAfterPersistence(t *testing.T) {
	r := testRegistry(t, 1)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	identity := testIdentity(1)
	identity.AccountID = 0
	s, token, err := r.Register(identity, "password", 1, time.Minute, func() (int64, error) {
		now = now.Add(time.Hour)
		return 1, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := r.Lookup(token, TransportCookie, 1); err != nil || got != s {
		t.Fatal("persistence consumed initial connection window")
	}
	now = now.Add(time.Minute)
	if _, err := r.Lookup(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("initial deadline not enforced")
	}
}

func TestRegistryExpiryRequiresCurrentDeadline(t *testing.T) {
	r := testRegistry(t, 3)
	now := time.Now()
	r.now = func() time.Time { return now }
	s, token, err := registerTestSession(r, testIdentity(1), "password", 3, time.Minute)
	if err != nil { t.Fatal(err) }
	entry := r.entries[s.ID]
	oldDeadline := entry.expiresAt
	if _, ok := r.Expire(s.ID, oldDeadline); ok { t.Fatal("premature expiry") }
	_, attachment, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	now = now.Add(time.Minute)
	if _, ok := r.Expire(s.ID, oldDeadline); ok { t.Fatal("connected session expired") }
	if !r.Detach(attachment, time.Minute) { t.Fatal("detach failed") }
	now = now.Add(time.Minute)
	if _, ok := r.Expire(s.ID, oldDeadline); ok { t.Fatal("stale deadline expired session") }
	if got, ok := r.Expire(s.ID, entry.expiresAt); !ok || got != s || entry.password != "" {
		t.Fatal("current expiry did not release session")
	}
	if _, ok := r.Expire(s.ID, oldDeadline); ok { t.Fatal("duplicate expiration") }
}

func TestRegistrySchedulesInitialAndReconnectExpiry(t *testing.T) {
	r := testRegistry(t, 3)
	expired := make(chan Session, 3)
	if err := r.StartExpiration(func(s Session, deadline time.Time) {
		if removed, ok := r.Expire(s.ID, deadline); ok { expired <- removed }
	}); err != nil { t.Fatal(err) }
	defer func() { r.StopExpiration(); r.WaitExpiration() }()
	first, _, err := registerTestSession(r, testIdentity(1), "password", 3, time.Millisecond)
	if err != nil { t.Fatal(err) }
	wait := func(want Session) {
		t.Helper()
		select {
		case got := <-expired:
			if got != want { t.Fatal("unexpected expired session") }
		case <-time.After(5*time.Second):
			t.Fatal("expiration callback did not run")
		}
	}
	wait(first)
	second, token, err := registerTestSession(r, testIdentity(1), "password", 3, time.Minute)
	if err != nil { t.Fatal(err) }
	_, attachment, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	if !r.Detach(attachment, time.Millisecond) { t.Fatal("detach failed") }
	wait(second)
	third, _, err := registerTestSession(r, testIdentity(1), "password", 3, time.Hour)
	if err != nil { t.Fatal(err) }
	r.StopExpiration()
	r.WaitExpiration()
	if _, ok := r.entries[third.ID]; !ok { t.Fatal("stopping timers revoked session") }
	if err := r.StartExpiration(func(Session,time.Time){}); err == nil { t.Fatal("expiration restarted") }
}

func TestInitialPreferenceDiagnosticsLifetime(t *testing.T) {
	r := testRegistry(t, 3)
	now := time.Now()
	r.now = func() time.Time { return now }
	s, token, err := registerTestSession(r, testIdentity(1), "password", 3, time.Minute)
	if err != nil { t.Fatal(err) }
	roles := []string{"trash","archive"}
	if err := r.SetInitialPreferenceDiagnostics(s.ID, InitialPreferenceDiagnostics{
		PageSizeUnavailable:true, UnavailableSpecialFolders:roles,
	}); err != nil { t.Fatal(err) }
	roles[0] = "modified"
	_, failed, err := r.ReserveAttachment(token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	if _, err := r.TakeInitialPreferenceDiagnostics(failed); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("unconfirmed attachment consumed diagnostics")
	}
	r.CancelAttachment(failed)
	_, first, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	if _, err := r.TakeInitialPreferenceDiagnostics(failed); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("stale attachment consumed diagnostics")
	}
	got, err := r.TakeInitialPreferenceDiagnostics(first)
	if err != nil || !got.PageSizeUnavailable || len(got.UnavailableSpecialFolders)!=2 ||
		got.UnavailableSpecialFolders[0]!="trash" || got.UnavailableSpecialFolders[1]!="archive" {
		t.Fatal("incorrect initial diagnostics")
	}
	r.Detach(first,time.Minute)
	_, next, err := attachTestConnection(r,token,TransportCookie,1)
	if err != nil { t.Fatal(err) }
	got,err = r.TakeInitialPreferenceDiagnostics(next)
	if err!=nil || got.PageSizeUnavailable || len(got.UnavailableSpecialFolders)!=0 {
		t.Fatal("consumed diagnostics replayed")
	}
	revoked,_,err:=registerTestSession(r,testIdentity(1),"password",3,time.Minute)
	if err!=nil {t.Fatal(err)}
	if err:=r.SetInitialPreferenceDiagnostics(revoked.ID,InitialPreferenceDiagnostics{PageSizeUnavailable:true});err!=nil {t.Fatal(err)}
	r.Invalidate(revoked.ID)
	if _,ok:=r.entries[revoked.ID];ok {t.Fatal("revoked diagnostics retained")}
	expired,_,err:=registerTestSession(r,testIdentity(1),"password",3,time.Minute)
	if err!=nil {t.Fatal(err)}
	if err:=r.SetInitialPreferenceDiagnostics(expired.ID,InitialPreferenceDiagnostics{PageSizeUnavailable:true});err!=nil {t.Fatal(err)}
	now=now.Add(time.Minute)
	r.Expire(expired.ID, r.entries[expired.ID].expiresAt)
	if _,ok:=r.entries[expired.ID];ok {t.Fatal("expired diagnostics retained")}
}

func TestRegistryInvalidateAllReleasesEntryState(t *testing.T) {
	r:=testRegistry(t,3)
	now:=time.Now()
	r.now=func()time.Time{return now}
	first,token,err:=registerTestSession(r,testIdentity(1),"password",2,time.Hour)
	if err!=nil {t.Fatal(err)}
	_,connection,err:=attachTestConnection(r,token,TransportCookie,1)
	if err!=nil {t.Fatal(err)}
	second,_,err:=registerTestSession(r,testIdentity(2),"password",2,time.Minute)
	if err!=nil {t.Fatal(err)}
	if err:=r.SetInitialPreferenceDiagnostics(second.ID,InitialPreferenceDiagnostics{PageSizeUnavailable:true,UnavailableSpecialFolders:[]string{"archive"}});err!=nil {t.Fatal(err)}
	old:=[]*registryEntry{r.entries[first.ID],r.entries[second.ID]}
	now=now.Add(time.Minute)
	if removed:=r.InvalidateAll();len(removed)!=2||len(r.entries)!=0 {t.Fatal("incomplete revocation")}
	for _,entry:=range old {
		if entry.password!=""||entry.initialPreferences.PageSizeUnavailable||len(entry.initialPreferences.UnavailableSpecialFolders)!=0 {t.Fatal("entry state retained")}
	}
	if r.Detach(connection,time.Hour){t.Fatal("revoked connection revived session")}
	if len(r.InvalidateAll())!=0 {t.Fatal("duplicate revocation")}
}

func TestInvalidateAttachmentOnlyRevokesCurrentGeneration(t *testing.T) {
	r := testRegistry(t, 3)
	first, token, err := registerTestSession(r, testIdentity(1), "first-password", 3, time.Minute)
	if err != nil { t.Fatal(err) }
	second, otherToken, err := registerTestSession(r, testIdentity(1), "other-password", 3, time.Minute)
	if err != nil { t.Fatal(err) }
	_, old, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	if !r.Detach(old,time.Minute) { t.Fatal("detach failed") }
	_, current, err := attachTestConnection(r, token, TransportCookie, 1)
	if err != nil { t.Fatal(err) }
	if _, ok := r.InvalidateAttachment(old); ok || !r.IsAttached(current) {
		t.Fatal("stale attachment revoked a later connection")
	}
	if got, ok := r.InvalidateAttachment(current); !ok || got != first {
		t.Fatal("exact attachment not revoked")
	}
	if _, err := r.Lookup(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked token accepted")
	}
	if _, err := r.Password(first.ID); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked password accessible")
	}
	if _, _, err := r.ReserveAttachment(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("revoked token could reconnect")
	}
	if got, err := r.Lookup(otherToken, TransportCookie, 1); err != nil || got != second {
		t.Fatal("logout revoked another session for the same account")
	}
}

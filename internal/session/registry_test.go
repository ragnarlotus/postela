package session

import (
	"encoding/base64"
	"errors"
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
		AccountID: accountID, Email: "user@example.com", ClientID: "test-client",
		Transport: TransportCookie, ProtocolVersion: 1,
	}
}

func TestRegistryTokensAndBindings(t *testing.T) {
	r := testRegistry(t, 10)
	identity := testIdentity(1)
	first, token1, err := r.Register(identity, "first-password", 3, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	identity.Transport = TransportBearer
	second, token2, err := r.Register(identity, "second-password", 3, time.Minute)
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
	s, token, err := r.Register(testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, first, err := r.Attach(token, TransportCookie, 1)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if _, _, err := r.Attach(token, TransportCookie, 1); !errors.Is(err, ErrSessionAlreadyConnected) {
		t.Fatal("duplicate connection accepted")
	}
	if !r.Detach(first, time.Minute) {
		t.Fatal("detach failed")
	}
	now = now.Add(30*time.Second)
	got, second, err := r.Attach(token, TransportCookie, 1)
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
	if _, _, err := r.Attach(token, TransportCookie, 1); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("expired session accepted")
	}
	if _, err := r.Password(s.ID); !errors.Is(err, ErrInvalidSession) {
		t.Fatal("expired credentials accessible")
	}
	expired := r.Expire()
	if len(expired) != 1 || expired[0] != s || len(r.entries) != 0 {
		t.Fatal("expired session was not released")
	}
}

func TestRegistryLimitsIncludeDisconnectedSessions(t *testing.T) {
	r := testRegistry(t, 2)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	first, _, err := r.Register(testIdentity(1), "password", 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(testIdentity(1), "password", 1, time.Minute); !errors.Is(err, ErrAccountSessionLimit) {
		t.Fatal("account limit ignored")
	}
	if _, _, err := r.Register(testIdentity(2), "password", 3, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(testIdentity(3), "password", 3, time.Minute); !errors.Is(err, ErrGlobalSessionLimit) {
		t.Fatal("global limit ignored")
	}
	now = now.Add(time.Minute)
	if _, _, err := r.Register(testIdentity(1), "password", 1, time.Minute); err != nil {
		t.Fatal("expired session consumed capacity")
	}
	expired := r.Expire()
	if len(expired) != 1 || expired[0] != first {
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
			if _, _, err := r.Register(testIdentity(1), "password", 3, time.Minute); err == nil {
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
	if _, _, err := r.Register(testIdentity(1), "password", 0, time.Minute); err == nil {
		t.Fatal("unresolved account limit accepted")
	}
	if _, _, err := r.Register(testIdentity(1), "password", 1, 0); err == nil {
		t.Fatal("unresolved initial window accepted")
	}
	if len(r.entries) != 0 {
		t.Fatal("invalid registration created session")
	}
}

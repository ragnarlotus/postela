package session

import (
	"net/netip"
	"sync"
	"testing"
	"time"
)

func TestLoginLimiterRollingWindow(t *testing.T) {
	limiter, err := NewLoginLimiter(3, 10*time.Minute, 30*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	now := start
	limiter.now = func() time.Time { return now }
	ip := netip.MustParseAddr("192.0.2.10")
	other := netip.MustParseAddr("192.0.2.11")

	record := func(ip netip.Addr, want time.Time) {
		t.Helper()
		got, err := limiter.RecordFailure(ip)
		if err != nil || !got.Equal(want) {
			t.Fatalf("record failure: got %v, %v; want %v", got, err, want)
		}
	}
	check := func(ip netip.Addr, want time.Time) {
		t.Helper()
		got, err := limiter.BlockedUntil(ip)
		if err != nil || !got.Equal(want) {
			t.Fatalf("check block: got %v, %v; want %v", got, err, want)
		}
	}

	check(ip, time.Time{})
	if len(limiter.attempts) != 0 {
		t.Fatal("checking an unknown IP created state")
	}
	record(ip, time.Time{})
	now = start.Add(9*time.Minute)
	record(ip, time.Time{})
	now = start.Add(10*time.Minute)
	record(ip, time.Time{}) // the first failure is outside the rolling window
	now = start.Add(11*time.Minute)
	expiration := now.Add(30*24*time.Hour)
	record(ip, expiration)
	check(ip, expiration)
	check(other, time.Time{})
	record(other, time.Time{})

	now = now.Add(time.Hour)
	record(ip, expiration)
	check(ip, expiration)
	now = expiration
	check(ip, time.Time{})
	record(ip, time.Time{})
	check(ip, time.Time{})
}

func TestLoginLimiterConcurrentFailuresAndMappedIP(t *testing.T) {
	limiter, err := NewLoginLimiter(3, time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return now }
	ip := netip.MustParseAddr("192.0.2.20")
	mapped := netip.MustParseAddr("::ffff:192.0.2.20")
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			addr := ip
			if i%2 == 0 {
				addr = mapped
			}
			if _, err := limiter.RecordFailure(addr); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	for _, addr := range []netip.Addr{ip, mapped} {
		expiration, err := limiter.BlockedUntil(addr)
		if err != nil || !expiration.Equal(now.Add(time.Hour)) {
			t.Fatalf("concurrent block: %v, %v", expiration, err)
		}
	}
	if len(limiter.attempts) != 1 {
		t.Fatalf("expected one canonical IP entry, got %d", len(limiter.attempts))
	}
}

func TestLoginLimiterPruneAndRestart(t *testing.T) {
	limiter, err := NewLoginLimiter(2, time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	limiter.now = func() time.Time { return now }
	blocked := netip.MustParseAddr("2001:db8::1")
	old := netip.MustParseAddr("2001:db8::2")
	recent := netip.MustParseAddr("2001:db8::3")
	for _, ip := range []netip.Addr{blocked, blocked, old} {
		if _, err := limiter.RecordFailure(ip); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Minute)
	if _, err := limiter.RecordFailure(recent); err != nil {
		t.Fatal(err)
	}
	limiter.Prune()
	if len(limiter.attempts) != 2 || limiter.attempts[old] != nil ||
		limiter.attempts[blocked] == nil || limiter.attempts[recent] == nil {
		t.Fatal("pruning did not retain only current state")
	}
	restarted, err := NewLoginLimiter(2, time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	expiration, err := restarted.BlockedUntil(blocked)
	if err != nil || !expiration.IsZero() {
		t.Fatal("restart retained authentication blocks")
	}
	now = now.Add(time.Hour)
	limiter.Prune()
	if len(limiter.attempts) != 0 {
		t.Fatal("expired state was not released")
	}
}

func TestLoginLimiterRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		threshold int64
		window, duration time.Duration
	}{
		{0, time.Minute, time.Hour},
		{1, 0, time.Hour},
		{1, time.Minute, -time.Hour},
	} {
		if _, err := NewLoginLimiter(tc.threshold, tc.window, tc.duration); err == nil {
			t.Fatal("invalid configuration accepted")
		}
	}
	limiter, err := NewLoginLimiter(1, time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, ip := range []netip.Addr{{}, netip.MustParseAddr("fe80::1%eth0")} {
		if _, err := limiter.BlockedUntil(ip); err == nil {
			t.Fatal("invalid IP accepted")
		}
		if _, err := limiter.RecordFailure(ip); err == nil {
			t.Fatal("invalid IP recorded")
		}
	}
	if len(limiter.attempts) != 0 {
		t.Fatal("invalid inputs created state")
	}
}

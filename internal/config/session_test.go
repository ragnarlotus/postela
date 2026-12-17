package config

import (
	"math"
	"testing"
	"time"
)

func TestSessionRetention(t *testing.T) {
	for _, tc := range []struct {
		attempts, interval, timeout int64
		want time.Duration
	}{
		{1, 2000, 5000, 8*time.Second},
		{2, 2000, 5000, 15*time.Second},
		{3, 2000, 5000, 22*time.Second},
		{3, 1, 1, 1006*time.Millisecond},
	} {
		var cfg Config
		cfg.WebSocket.ReconnectAttempts = tc.attempts
		cfg.WebSocket.ReconnectIntervalMS = &tc.interval
		cfg.WebSocket.ConnectTimeoutMS = &tc.timeout
		got, err := cfg.SessionRetention()
		if err != nil || got != tc.want {
			t.Fatalf("retention = %v, %v; want %v", got, err, tc.want)
		}
	}
}

func TestSessionRetentionRejectsUnresolvedInvalidAndOverflowingPolicy(t *testing.T) {
	for _, change := range []func(*Config){
		func(c *Config) { c.WebSocket.ReconnectAttempts = 0 },
		func(c *Config) { c.WebSocket.ReconnectAttempts = 4 },
		func(c *Config) { c.WebSocket.ReconnectIntervalMS = nil },
		func(c *Config) { c.WebSocket.ConnectTimeoutMS = nil },
		func(c *Config) { *c.WebSocket.ReconnectIntervalMS = 0 },
		func(c *Config) { *c.WebSocket.ConnectTimeoutMS = -1 },
		func(c *Config) { *c.WebSocket.ReconnectIntervalMS = math.MaxInt64 },
		func(c *Config) { *c.WebSocket.ConnectTimeoutMS = math.MaxInt64 },
		func(c *Config) {
			*c.WebSocket.ReconnectIntervalMS = math.MaxInt64/int64(time.Millisecond)/2
			*c.WebSocket.ConnectTimeoutMS = math.MaxInt64/int64(time.Millisecond)/2
		},
	} {
		var cfg Config
		interval, timeout := int64(2000), int64(5000)
		cfg.WebSocket.ReconnectAttempts = 3
		cfg.WebSocket.ReconnectIntervalMS = &interval
		cfg.WebSocket.ConnectTimeoutMS = &timeout
		change(&cfg)
		if got, err := cfg.SessionRetention(); got != 0 || err == nil {
			t.Fatal("invalid retention policy accepted")
		}
	}
}

func TestSessionRetentionMaximumRepresentableBudget(t *testing.T) {
	var cfg Config
	interval := int64(math.MaxInt64)/int64(time.Millisecond) - 1001
	timeout := int64(1)
	cfg.WebSocket.ReconnectAttempts = 1
	cfg.WebSocket.ReconnectIntervalMS = &interval
	cfg.WebSocket.ConnectTimeoutMS = &timeout
	want := time.Duration(math.MaxInt64/int64(time.Millisecond))*time.Millisecond
	if got, err := cfg.SessionRetention(); err != nil || got != want {
		t.Fatalf("maximum representable budget: %v, %v", got, err)
	}
	interval++
	if got, err := cfg.SessionRetention(); err == nil || got != 0 {
		t.Fatal("overflowing budget accepted")
	}
}

func TestAccountSessionLimit(t *testing.T) {
	var cfg Config
	cfg.Sessions.MaxSessions = ResourceLimit{Value: 5}
	cfg.Sessions.MaxSessionsPerAccount = 3
	override := int64(10)
	cfg.Mail.Accounts = map[string]MailAccount{
		"user@example.com": {MaxSessions: &override},
		"other@example.com": {},
	}
	for email, want := range map[string]int64{
		"user@example.com": 10,
		"other@example.com": 3,
		"unlisted@example.com": 3,
	} {
		if got := cfg.AccountSessionLimit(email); got != want {
			t.Fatalf("limit for %s = %d; want %d", email, got, want)
		}
	}
	if cfg.Sessions.MaxSessions.Value != 5 {
		t.Fatal("account override modified global limit")
	}
}

func TestInitialConnectionWindow(t *testing.T) {
	for _, tc := range []struct {
		attempts, interval, timeout int64
		want time.Duration
	}{
		{1, 2000, 5000, 13*time.Second},
		{2, 2000, 5000, 20*time.Second},
		{3, 2000, 5000, 27*time.Second},
		{3, 1, 1, 1007*time.Millisecond},
	} {
		var cfg Config
		cfg.WebSocket.ReconnectAttempts = tc.attempts
		cfg.WebSocket.ReconnectIntervalMS = &tc.interval
		cfg.WebSocket.ConnectTimeoutMS = &tc.timeout
		got, err := cfg.InitialConnectionWindow()
		if err != nil || got != tc.want {
			t.Fatalf("initial connection window = %v, %v; want %v", got, err, tc.want)
		}
		retention, err := cfg.SessionRetention()
		if err != nil || got-retention != time.Duration(tc.timeout)*time.Millisecond {
			t.Fatal("initial attempt must not alter disconnected-session retention")
		}
	}
}

func TestInitialConnectionWindowRejectsInvalidOrOverflowingPolicy(t *testing.T) {
	var cfg Config
	if got, err := cfg.InitialConnectionWindow(); err == nil || got != 0 {
		t.Fatal("unresolved reconnection policy accepted")
	}
	const maxMS = int64(math.MaxInt64) / int64(time.Millisecond)
	interval, timeout := int64(maxMS-1002), int64(1)
	cfg.WebSocket.ReconnectAttempts = 1
	cfg.WebSocket.ReconnectIntervalMS = &interval
	cfg.WebSocket.ConnectTimeoutMS = &timeout
	if got, err := cfg.InitialConnectionWindow(); err != nil || got != time.Duration(maxMS)*time.Millisecond {
		t.Fatalf("maximum initial connection window = %v, %v", got, err)
	}
	interval++
	if _, err := cfg.SessionRetention(); err != nil {
		t.Fatal("disconnected-session retention should still be representable")
	}
	if got, err := cfg.InitialConnectionWindow(); err == nil || got != 0 {
		t.Fatal("overflowing initial connection window accepted")
	}
}

func TestWebSocketReadLimit(t *testing.T) {
	for _, tc := range []struct {
		value, want int64
	}{
		{1, 2}, {2, 3}, {3, 4}, {4, 5}, {5, 7},
		{50 * 1024 * 1024, 65536000},
		{9007199254740993, 11258999068426242},
		{7378697629483820644, math.MaxInt64-1},
	} {
		var cfg Config
		cfg.Composition.MaxMessageSize = ResourceLimit{Value: tc.value}
		got, err := cfg.WebSocketReadLimit()
		if err != nil || got != tc.want {
			t.Fatalf("read limit for %d = %d, %v; want %d", tc.value, got, err, tc.want)
		}
	}
	for _, limit := range []ResourceLimit{
		{}, {Automatic: true}, {Automatic: true, Value: 50},
		{Value: -1}, {Value: 7378697629483820645}, {Value: math.MaxInt64},
	} {
		var cfg Config
		cfg.Composition.MaxMessageSize = limit
		if got, err := cfg.WebSocketReadLimit(); got != 0 || err == nil {
			t.Fatalf("invalid or unrepresentable read limit accepted: %+v", limit)
		}
	}
}

package config

import (
	"fmt"
	"math"
	"time"
)

// sessionRetentionMarginMS accommodates scheduling and network timing beyond
// the complete client retry budget (RTCA020). It is not a TOML setting.
const sessionRetentionMarginMS int64 = 1000

// SessionRetention derives the disconnected-session retention duration from
// the effective WebSocket retry policy, including the delay before the first
// attempt. The caller must resolve deferred timing defaults before using it.
func (c Config) SessionRetention() (time.Duration, error) {
	attempts := c.WebSocket.ReconnectAttempts
	interval := c.WebSocket.ReconnectIntervalMS
	timeout := c.WebSocket.ConnectTimeoutMS
	if attempts < 1 || attempts > 3 || interval == nil || timeout == nil ||
		*interval <= 0 || *timeout <= 0 {
		return 0, fmt.Errorf("unresolved or invalid WebSocket reconnection policy")
	}

	// Bound the sum and multiplication before performing either. A positive
	// int64 millisecond setting is not necessarily a valid time.Duration.
	const maxMS = int64(math.MaxInt64) / int64(time.Millisecond)
	budget := (maxMS - sessionRetentionMarginMS) / attempts
	if *interval > budget || *timeout > budget-*interval {
		return 0, fmt.Errorf("WebSocket reconnection budget exceeds supported duration")
	}
	ms := attempts*(*interval+*timeout) + sessionRetentionMarginMS
	return time.Duration(ms) * time.Millisecond, nil
}

// AccountSessionLimit returns the effective per-account session limit for
// the resolved authenticated email. It does not modify the global limit.
// Call on a validated configuration.
func (c Config) AccountSessionLimit(email string) int64 {
	if account, ok := c.Mail.Accounts[email]; ok && account.MaxSessions != nil {
		return *account.MaxSessions
	}
	return c.Sessions.MaxSessionsPerAccount
}

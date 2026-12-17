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

// InitialConnectionWindow allows the first WebSocket connection attempt
// followed by the full reconnection budget (RTCA020). After the first
// attachment, subsequent disconnections use SessionRetention alone.
func (c Config) InitialConnectionWindow() (time.Duration, error) {
	retention, err := c.SessionRetention()
	if err != nil {
		return 0, err
	}
	// SessionRetention has already validated that the timeout fits in a
	// time.Duration. Check the additional sum before adding it.
	timeout := time.Duration(*c.WebSocket.ConnectTimeoutMS) * time.Millisecond
	if timeout > time.Duration(math.MaxInt64)-retention {
		return 0, fmt.Errorf("initial WebSocket connection window exceeds supported duration")
	}
	return timeout + retention, nil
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

// WebSocketReadLimit derives the maximum incoming message size in bytes
// from the resolved MIME-message limit (RTCD029). Use integer arithmetic
// to calculate ceil(n * 1.25) exactly and avoid overflow.
func (c Config) WebSocketReadLimit() (int64, error) {
	limit := c.Composition.MaxMessageSize
	if limit.Automatic || limit.Value <= 0 {
		return 0, fmt.Errorf("unresolved or invalid composition.max_message_size")
	}
	n := limit.Value
	margin := n / 4
	if n % 4 != 0 {
		margin++
	}
	// The pinned WebSocket library reads one additional byte to detect
	// oversized messages. Leave room for that byte as well.
	if n > math.MaxInt64-1-margin {
		return 0, fmt.Errorf("derived WebSocket read limit exceeds supported size")
	}
	return n + margin, nil
}

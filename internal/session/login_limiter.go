package session

import (
	"fmt"
	"net/netip"
	"sync"
	"time"
)

type loginAttempts struct {
	failures     []time.Time
	blockedUntil time.Time
}

// LoginLimiter tracks only explicit IMAP credential rejections, by trusted
// client IP. Its state is process-local and never persisted. The HTTP login
// layer must check the block before reading a request body and record only
// errors classified as explicit credential rejection.
type LoginLimiter struct {
	mu            sync.Mutex
	attempts      map[netip.Addr]*loginAttempts
	maxFailures   int64
	window        time.Duration
	blockDuration time.Duration
	now           func() time.Time
}

func NewLoginLimiter(maxFailures int64, window, blockDuration time.Duration) (*LoginLimiter, error) {
	if maxFailures <= 0 || window <= 0 || blockDuration <= 0 {
		return nil, fmt.Errorf("authentication limits and durations must be positive")
	}
	return &LoginLimiter{
		attempts:      make(map[netip.Addr]*loginAttempts),
		maxFailures:   maxFailures,
		window:        window,
		blockDuration: blockDuration,
		now:           time.Now,
	}, nil
}

// BlockedUntil returns the active block's expiration, or zero when login is
// permitted. Checking a block does not extend it or allocate a new entry.
func (l *LoginLimiter) BlockedUntil(ip netip.Addr) (time.Time, error) {
	if !ip.IsValid() || ip.Zone() != "" {
		return time.Time{}, fmt.Errorf("invalid client IP")
	}
	ip = ip.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.currentAttempts(ip, now)
	if entry == nil {
		return time.Time{}, nil
	}
	return entry.blockedUntil, nil
}

// RecordFailure records a confirmed credential rejection. It returns the
// expiration of a newly established or already active block, or zero if
// the threshold has not been reached. Failures from requests already in
// flight when a block was established cannot extend its duration.
func (l *LoginLimiter) RecordFailure(ip netip.Addr) (time.Time, error) {
	if !ip.IsValid() || ip.Zone() != "" {
		return time.Time{}, fmt.Errorf("invalid client IP")
	}
	ip = ip.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	entry := l.currentAttempts(ip, now)
	if entry == nil {
		entry = &loginAttempts{}
		l.attempts[ip] = entry
	}
	if !entry.blockedUntil.IsZero() {
		return entry.blockedUntil, nil
	}

	entry.failures = append(entry.failures, now)
	if int64(len(entry.failures)) >= l.maxFailures {
		entry.blockedUntil = now.Add(l.blockDuration)
		entry.failures = nil
	}
	return entry.blockedUntil, nil
}

// Prune releases expired blocks and obsolete failure histories for IPs that
// no longer make requests. The login pruning worker owns periodic invocation.
func (l *LoginLimiter) Prune() {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	for ip := range l.attempts {
		l.currentAttempts(ip, now)
	}
}

// currentAttempts must be called with mu held and a clock value obtained
// under that lock. An elapsed block starts a fresh failure history.
func (l *LoginLimiter) currentAttempts(ip netip.Addr, now time.Time) *loginAttempts {
	entry := l.attempts[ip]
	if entry == nil {
		return nil
	}
	if !entry.blockedUntil.IsZero() {
		if now.Before(entry.blockedUntil) {
			return entry
		}
		delete(l.attempts, ip)
		return nil
	}

	cutoff := now.Add(-l.window)
	first := 0
	for first < len(entry.failures) && !entry.failures[first].After(cutoff) {
		first++
	}
	if first == len(entry.failures) {
		delete(l.attempts, ip)
		return nil
	}
	if first != 0 {
		entry.failures = append(entry.failures[:0], entry.failures[first:]...)
	}
	return entry
}

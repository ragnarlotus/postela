package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/mail/imap"
	"github.com/ragnarlotus/postela/internal/protocol"
	"github.com/ragnarlotus/postela/internal/session"
)

// loginProtection owns the process-wide IP-based login limiter. The HTTP
// endpoint must enforce HTTPS, method and Origin before calling readRequest,
// and the service lifecycle must periodically prune obsolete limiter entries.
type loginProtection struct {
	proxies TrustedProxies
	limiter *session.LoginLimiter
	logger *slog.Logger
	exposeBlockExpiration bool
}

func newLoginProtection(cfg config.Config, proxies TrustedProxies, logger *slog.Logger) (*loginProtection, error) {
	if logger == nil {
		return nil, fmt.Errorf("login protection requires a logger")
	}
	window := cfg.Authentication.AttemptWindowSeconds
	duration := cfg.Authentication.BlockDurationSeconds
	if window <= 0 || duration <= 0 ||
		window > math.MaxInt64/int64(time.Second) || duration > math.MaxInt64/int64(time.Second) {
		return nil, fmt.Errorf("authentication durations exceed the supported range")
	}
	limiter, err := session.NewLoginLimiter(cfg.Authentication.MaxFailedAttemptsPerIP,
		time.Duration(window)*time.Second, time.Duration(duration)*time.Second)
	if err != nil {
		return nil, err
	}
	return &loginProtection{proxies: proxies, limiter: limiter, logger: logger,
		exposeBlockExpiration: cfg.Authentication.ExposeBlockExpiration}, nil
}

// readRequest checks the trusted client IP and its block before inspecting
// the body or Content-Type. maxBodyBytes is supplied by the endpoint's
// resolved request-size policy; no resource-sizing default is chosen here.
// A failure must stop login before account lookup or IMAP authentication.
// Retry-After is the only header this function may set.
func (p *loginProtection) readRequest(w http.ResponseWriter, r *http.Request, maxBodyBytes int64) (protocol.LoginRequest, netip.Addr, *protocol.HTTPError) {
	ip, err := p.proxies.ClientIP(r)
	if err != nil {
		p.logger.Warn("invalid login peer information", "subsystem", "authentication", "operation", "login")
		return protocol.LoginRequest{}, netip.Addr{}, invalidLoginRequest()
	}
	until, err := p.limiter.BlockedUntil(ip)
	if err != nil {
		p.logger.Warn("invalid client IP for login limiter", "subsystem", "authentication", "operation", "login")
		return protocol.LoginRequest{}, netip.Addr{}, invalidLoginRequest()
	}
	if !until.IsZero() {
		p.logger.Warn("blocked login attempt", "subsystem", "authentication", "operation", "login",
			"client_ip", ip.String(), "code", "authentication-blocked")
		if p.exposeBlockExpiration {
			w.Header().Set("Retry-After", strconv.FormatInt(retryAfterSeconds(until, time.Now()), 10))
		}
		return protocol.LoginRequest{}, ip, &protocol.HTTPError{
			Status: http.StatusTooManyRequests,
			Error: protocol.HTTPErrorData{Code: "authentication-blocked"},
		}
	}
	// The login contract is JSON. Do not accept form or text bodies, which
	// can be sent by cross-origin browser forms without a CORS preflight.
	contentTypes := r.Header.Values("Content-Type")
	if len(contentTypes) != 1 || r.Body == nil || maxBodyBytes <= 0 {
		return protocol.LoginRequest{}, ip, p.rejectInput(ip, invalidLoginRequest())
	}
	mediaType, _, err := mime.ParseMediaType(contentTypes[0])
	if err != nil || mediaType != "application/json" {
		return protocol.LoginRequest{}, ip, p.rejectInput(ip, invalidLoginRequest())
	}
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	defer body.Close()
	raw, err := io.ReadAll(body)
	if err != nil {
		return protocol.LoginRequest{}, ip, p.rejectInput(ip, invalidLoginRequest())
	}
	request, failure := protocol.ParseLoginRequest(raw, len(r.Header.Values("Origin")) != 0)
	if failure != nil {
		return protocol.LoginRequest{}, ip, p.rejectInput(ip, failure)
	}
	return request, ip, nil
}

func invalidLoginRequest() *protocol.HTTPError {
	return &protocol.HTTPError{
		Status: http.StatusBadRequest,
		Error: protocol.HTTPErrorData{Code: "invalid-login-request"},
	}
}

func (p *loginProtection) rejectInput(ip netip.Addr, failure *protocol.HTTPError) *protocol.HTTPError {
	p.logger.Warn("rejected login request", "subsystem", "authentication", "operation", "login",
		"client_ip", ip.String(), "code", failure.Error.Code)
	return failure
}

// recordFailure counts only an explicit credential rejection returned by
// the independent IMAP login authentication, not later operations or
// monitoring recovery. Other errors remain the caller's responsibility.
// Never log the supplied error text, account input, or credential material.
func (p *loginProtection) recordFailure(ip netip.Addr, failure error) error {
	if !errors.Is(failure, imap.ErrInvalidCredentials) {
		return nil
	}
	until, err := p.limiter.RecordFailure(ip)
	if err != nil {
		p.logger.Error("failed to record rejected authentication", "subsystem", "authentication", "operation", "login")
		return err
	}
	p.logger.Warn("IMAP credential rejection", "subsystem", "authentication", "operation", "login",
		"client_ip", ip.String(), "code", "invalid-credentials", "blocked", !until.IsZero())
	return nil
}

// Prune is called by the service's maintenance lifecycle.
func (p *loginProtection) Prune() {
	p.limiter.Prune()
}

// Retry-After is a delta-seconds header; round upward, never expose an
// absolute time or a nonpositive delay for a request rejected as blocked.
func retryAfterSeconds(until, now time.Time) int64 {
	remaining := until.Sub(now)
	if remaining <= 0 {
		return 1
	}
	seconds := int64(remaining / time.Second)
	if remaining%time.Second != 0 {
		seconds++
	}
	return seconds
}

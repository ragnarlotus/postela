package config

import (
	"errors"
	"strings"
	"unicode"
)

var (
	ErrInvalidLoginIdentifier = errors.New("invalid login identifier")
	ErrLoginDomainNotConfigured = errors.New("login domain not configured")
)

type ResolvedMailServer struct {
	MailServer
	Username string
}

type ResolvedMailAccount struct {
	Email string
	IMAP  ResolvedMailServer
	SMTP  ResolvedMailServer
}

// ResolveMailAccount resolves a login against administrator-controlled settings.
// Call on a validated configuration, before any IMAP authentication attempt.
// Preserve the exact account identifier used by persistent storage. Do not
// substitute the protocol-specific username for that identifier.
func (c Config) ResolveMailAccount(login string) (ResolvedMailAccount, error) {
	if login == "" || strings.IndexFunc(login, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0 {
		return ResolvedMailAccount{}, ErrInvalidLoginIdentifier
	}
	email := login
	if !strings.Contains(email, "@") {
		for name, domain := range c.Mail.Domains {
			if domain.Default {
				email += "@" + name
				break
			}
		}
	}
	local, domainName, ok := strings.Cut(email, "@")
	if !ok || local == "" || domainName == "" || strings.Contains(domainName, "@") {
		return ResolvedMailAccount{}, ErrInvalidLoginIdentifier
	}
	domain, ok := c.Mail.Domains[domainName]
	if !ok {
		return ResolvedMailAccount{}, ErrLoginDomainNotConfigured
	}
	account := c.Mail.Accounts[email]
	return ResolvedMailAccount{
		Email: email,
		IMAP: resolveMailServer(domain.IMAP, account.IMAP, email),
		SMTP: resolveMailServer(domain.SMTP, account.SMTP, email),
	}, nil
}

func resolveMailServer(base MailServer, override MailServerOverride, email string) ResolvedMailServer {
	resolved := ResolvedMailServer{MailServer: base, Username: email}
	if override.Host != nil {
		resolved.Host = *override.Host
	}
	if override.Port != nil {
		resolved.Port = *override.Port
	}
	if override.Encryption != nil {
		resolved.Encryption = *override.Encryption
	}
	if override.Username != nil {
		resolved.Username = *override.Username
	}
	return resolved
}

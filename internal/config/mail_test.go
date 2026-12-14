package config

import (
	"errors"
	"reflect"
	"testing"
)

func TestResolveMailAccount(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment+`
[mail.accounts."user@example.com".imap]
host = "imap2.example.com"
username = "imap-user"
`)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	expected := ResolvedMailAccount{
		Email: "user@example.com",
		IMAP: ResolvedMailServer{MailServer: MailServer{Host: "imap2.example.com", Port: 993, Encryption: "tls"}, Username: "imap-user"},
		SMTP: ResolvedMailServer{MailServer: MailServer{Host: "smtp.example.com", Port: 587, Encryption: "starttls"}, Username: "user"},
	}
	for _, login := range []string{"user", "user@example.com"} {
		resolved, err := cfg.ResolveMailAccount(login)
		if err != nil || !reflect.DeepEqual(resolved, expected) {
			t.Fatalf("resolve %q: %+v, %v", login, resolved, err)
		}
	}
	resolved, err := cfg.ResolveMailAccount("another@example.com")
	if err != nil || resolved.Email != "another@example.com" ||
		resolved.IMAP.Host != "imap.example.com" || resolved.IMAP.Port != 993 || resolved.IMAP.Encryption != "tls" ||
		resolved.IMAP.Username != resolved.Email || resolved.SMTP.Username != resolved.Email {
		t.Fatalf("domain inheritance: %+v, %v", resolved, err)
	}
}

func TestResolveMailAccountProtocolOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment+`
[mail.accounts."alternate@example.com".imap]
port = 143
encryption = "starttls"

[mail.accounts."alternate@example.com".smtp]
host = "smtp2.example.com"
port = 465
encryption = "tls"
`)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	account, err := cfg.ResolveMailAccount("alternate")
	if err != nil || account.IMAP.Host != "imap.example.com" || account.IMAP.Port != 143 ||
		account.IMAP.Encryption != "starttls" || account.SMTP.Host != "smtp2.example.com" ||
		account.SMTP.Port != 465 || account.SMTP.Encryption != "tls" ||
		account.IMAP.Username != "alternate@example.com" || account.SMTP.Username != account.IMAP.Username {
		t.Fatalf("protocol overrides: %+v, %v", account, err)
	}
}

func TestResolveMailAccountRejectedIdentifiers(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment)
	for _, login := range []string{"", "@example.com", "user@", "a@b@example.com", "user name", "user\n@example.com"} {
		if _, err := cfg.ResolveMailAccount(login); !errors.Is(err, ErrInvalidLoginIdentifier) {
			t.Fatalf("invalid identifier %q: %v", login, err)
		}
	}
	for _, login := range []string{"user@example.net", "user@EXAMPLE.COM"} {
		if _, err := cfg.ResolveMailAccount(login); !errors.Is(err, ErrLoginDomainNotConfigured) {
			t.Fatalf("unconfigured domain %q: %v", login, err)
		}
	}
	domain := cfg.Mail.Domains["example.com"]
	domain.Default = false
	cfg.Mail.Domains["example.com"] = domain
	if _, err := cfg.ResolveMailAccount("user"); !errors.Is(err, ErrInvalidLoginIdentifier) {
		t.Fatalf("missing default domain: %v", err)
	}
	resolved, err := cfg.ResolveMailAccount("User@example.com")
	if err != nil || resolved.Email != "User@example.com" || resolved.IMAP.Username != resolved.Email {
		t.Fatalf("exact account identifier: %+v, %v", resolved, err)
	}
}

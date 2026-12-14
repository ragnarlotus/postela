package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRepositoryDefaults(t *testing.T) {
	cfg, unknown, err := Load("../../config.default.toml", filepath.Join(t.TempDir(), "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 0 {
		t.Fatalf("unknown default keys: %v", unknown)
	}
	if cfg.Server.ListenAddress != "127.0.0.1:8080" || cfg.Logging.MaxFileSize != 10485760 || !cfg.Sessions.MaxSessions.Automatic || cfg.AccountPreferences.PageSize != 50 {
		t.Fatal("repository defaults were not decoded correctly")
	}
	if cfg.Server.PublicURL != "" || cfg.Mail.SpecialFolders.Sent != nil || len(cfg.Mail.Domains) != 0 {
		t.Fatal("deployment-specific values must not have built-in defaults")
	}
}

func TestLoadMergesKeys(t *testing.T) {
	dir := t.TempDir()
	defaults := filepath.Join(dir, "config.default.toml")
	overrides := filepath.Join(dir, "config.toml")
	writeConfig(t, defaults, `[server]
listen_address = "127.0.0.1:8080"
trusted_proxies = ["127.0.0.1"]
[server.tls]
enabled = true
cert_file = "cert.pem"
[logging]
level = "INFO"
max_files = 5
[sessions]
max_sessions = "auto"
[mail.domains."example.com".imap]
host = "imap.example.com"
port = 993
encryption = "tls"
[mail.accounts."user@example.com".smtp]
port = 587
`)
	writeConfig(t, overrides, `[server]
trusted_proxies = []
public_url = "https://mail.example.com:8443"
[server.tls]
enabled = false
[logging]
level = "DEBUG"
[sessions]
max_sessions = 12
[mail.domains."example.com".imap]
host = "imap2.example.com"
obsolete_key = true
[mail.accounts."user@example.com".smtp]
host = "smtp2.example.com"
[old]
unused = true
`)
	cfg, unknown, err := Load(defaults, overrides)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Server.ListenAddress != "127.0.0.1:8080" || cfg.Server.TLS.Enabled || cfg.Server.TLS.CertFile != "cert.pem" || len(cfg.Server.TrustedProxies) != 0 || cfg.Server.PublicURL != "https://mail.example.com:8443" {
		t.Fatal("server overrides did not preserve unrelated settings")
	}
	if cfg.Logging.Level != "DEBUG" || cfg.Logging.MaxFiles != 5 || cfg.Sessions.MaxSessions.Automatic || cfg.Sessions.MaxSessions.Value != 12 {
		t.Fatal("logging or resource limit override failed")
	}
	imap := cfg.Mail.Domains["example.com"].IMAP
	if imap.Host != "imap2.example.com" || imap.Port != 993 || imap.Encryption != "tls" {
		t.Fatal("domain settings were not merged at key level")
	}
	smtp := cfg.Mail.Accounts["user@example.com"].SMTP
	if smtp.Host == nil || *smtp.Host != "smtp2.example.com" || smtp.Port == nil || *smtp.Port != 587 || smtp.Encryption != nil {
		t.Fatal("account overrides were not merged at key level")
	}
	if !slices.Contains(unknown, "old.unused") || !slices.Contains(unknown, `mail.domains."example.com".imap.obsolete_key`) {
		t.Fatalf("unknown keys not identified: %v", unknown)
	}
}

func TestLoadRejectsInvalidInput(t *testing.T) {
	for _, override := range []string{
		"[server",
		"[logging]\nmax_files = \"five\"\n",
		"[sessions]\nmax_sessions = \"unlimited\"\n",
		"[sessions]\nmax_sessions = 0\n",
		"[sessions]\nmax_sessions = -1\n",
		"[sessions]\nmax_sessions = 1.5\n",
		"[sessions]\nmax_sessions_per_account = \"auto\"\n",
	} {
		t.Run(override, func(t *testing.T) {
			dir := t.TempDir()
			defaults := filepath.Join(dir, "config.default.toml")
			overrides := filepath.Join(dir, "config.toml")
			writeConfig(t, defaults, "[logging]\nmax_files = 5\n")
			writeConfig(t, overrides, override)
			if _, _, err := Load(defaults, overrides); err == nil {
				t.Fatal("expected invalid configuration to be rejected")
			}
		})
	}
}

func TestLoadRequiresDefaults(t *testing.T) {
	dir := t.TempDir()
	if _, _, err := Load(filepath.Join(dir, "missing.toml"), filepath.Join(dir, "config.toml")); err == nil {
		t.Fatal("expected missing defaults to be rejected")
	}
}

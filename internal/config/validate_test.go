package config

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validDeployment = `[server]
public_url = "https://mail.example.com:8443"
trusted_proxies = ["127.0.0.1", "192.0.2.0/24", "2001:db8::/32"]
allowed_origins = ["https://client.example.com:9443"]

[mail.special_folders]
sent = "Sent"
trash = "Trash"

[mail.domains."example.com"]
default = true

[mail.domains."example.com".imap]
host = "imap.example.com"
port = 993
encryption = "tls"

[mail.domains."example.com".smtp]
host = "smtp.example.com"
port = 587
encryption = "starttls"

[mail.domains."example.com".special_folders]
sent = "INBOX/Sent"

[mail.accounts."user@example.com".smtp]
username = "user"
`

func loadValidationConfig(t *testing.T, overrides string) Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, overrides)
	cfg, _, err := Load("../../config.default.toml", path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestValidateDeployment(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.ClientPreferences.InactivityRetentionDays != 30 {
		t.Fatal("unexpected client inactivity retention default")
	}
	if cfg.Server.ReadHeaderTimeoutSeconds != 5 || cfg.Server.ReadTimeoutSeconds != 10 || cfg.Server.IdleTimeoutSeconds != 60 {
		t.Fatal("unexpected HTTP transport timeout defaults")
	}
	if cfg.IMAP.ReconnectIntervalMS == nil || *cfg.IMAP.ReconnectIntervalMS != 2000 ||
		cfg.IMAP.ReconnectTimeoutMS == nil || *cfg.IMAP.ReconnectTimeoutMS != 10000 {
		t.Fatal("unexpected IMAP reconnection defaults")
	}
	if cfg.IMAP.LoginTimeoutMS == nil || *cfg.IMAP.LoginTimeoutMS != 10000 {
		t.Fatal("unexpected IMAP login timeout default")
	}
	if cfg.WebSocket.ReconnectAttempts != 3 ||
		cfg.WebSocket.ReconnectIntervalMS == nil || *cfg.WebSocket.ReconnectIntervalMS != 2000 ||
		cfg.WebSocket.ConnectTimeoutMS == nil || *cfg.WebSocket.ConnectTimeoutMS != 5000 {
		t.Fatal("unexpected WebSocket reconnection defaults")
	}
	if got, err := cfg.SessionRetention(); err != nil || got != 22*time.Second {
		t.Fatalf("default session retention = %v, %v; want 22s", got, err)
	}
	if got, err := cfg.InitialConnectionWindow(); err != nil || got != 27*time.Second {
		t.Fatalf("default initial connection window = %v, %v; want 27s", got, err)
	}
}

func TestValidateRequiresPublicURL(t *testing.T) {
	cfg := loadValidationConfig(t, "")
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "server.public_url") {
		t.Fatalf("expected public URL validation error, got %v", err)
	}
}

func TestValidateRejectsInvalidSettings(t *testing.T) {
	cases := []struct {
		name      string
		overrides string
		key       string
	}{
		{"empty automatic backup directory", "[database.backup]\nautomatic_directory = \"\"", "database.backup.automatic_directory"},
		{"empty migration backup directory", "[database.backup]\npre_migration_directory = \"\"", "database.backup.pre_migration_directory"},
		{"same backup directory", "[database.backup]\nautomatic_directory = \"backups/shared\"\npre_migration_directory = \"backups/./shared\"", "database.backup"},
		{"database pool", "[database]\nmax_connections = 0", "database.max_connections"},
		{"database busy timeout", "[database]\nbusy_timeout_ms = -1", "database.busy_timeout_ms"},
		{"database busy overflow", "[database]\nbusy_timeout_ms = 2147483648", "database.busy_timeout_ms"},
		{"backup interval zero", "[database.backup]\ninterval_hours = 0", "database.backup.interval_hours"},
		{"backup interval overflow", "[database.backup]\ninterval_hours = 2562048", "database.backup.interval_hours"},
		{"page bounds", "[pagination]\nmin_page_size = 60", "account_preferences.page_size"},
		{"page cap", "[pagination]\nmax_number_pages = 0", "pagination.max_number_pages"},
		{"list sort", "[account_preferences.sort]\nby = \"folder\"", "account_preferences.sort.by"},
		{"search sort", "[search]\nsort_by = \"size\"", "search.sort_by"},
		{"search direction", "[search]\nsort_direction = \"up\"", "search.sort_direction"},
		{"message format", "[account_preferences]\nmessage_format = \"xml\"", "account_preferences.message_format"},
		{"logging level", "[logging]\nlevel = \"TRACE\"", "logging.level"},
		{"log retention", "[logging]\nmax_files = 0", "logging.max_files"},
		{"client limit", "[client_preferences]\nmax_key_chars = -1", "client_preferences.max_key_chars"},
		{"client inactivity retention zero", "[client_preferences]\ninactivity_retention_days = 0", "client_preferences.inactivity_retention_days"},
		{"client inactivity retention overflow", "[client_preferences]\ninactivity_retention_days = 106752", "client_preferences.inactivity_retention_days"},
		{"retry limit", "[websocket]\nreconnect_attempts = 4", "websocket.reconnect_attempts"},
		{"retry timeout", "[imap]\nreconnect_timeout_ms = 0", "imap.reconnect_timeout_ms"},
		{"login timeout zero", "[imap]\nlogin_timeout_ms = 0", "imap.login_timeout_ms"},
		{"login timeout negative", "[imap]\nlogin_timeout_ms = -1", "imap.login_timeout_ms"},
		{"login timeout overflow", "[imap]\nlogin_timeout_ms = 9223372036855", "imap.login_timeout_ms"},
		{"retry interval", "[websocket]\nreconnect_interval_ms = -1", "websocket.reconnect_interval_ms"},
		{"read_header_timeout_seconds zero", "[server]\nread_header_timeout_seconds = 0", "server.read_header_timeout_seconds"},
		{"read_header_timeout_seconds negative", "[server]\nread_header_timeout_seconds = -1", "server.read_header_timeout_seconds"},
		{"read_header_timeout_seconds overflow", "[server]\nread_header_timeout_seconds = 9223372037", "server.read_header_timeout_seconds"},
		{"read_timeout_seconds zero", "[server]\nread_timeout_seconds = 0", "server.read_timeout_seconds"},
		{"read_timeout_seconds negative", "[server]\nread_timeout_seconds = -1", "server.read_timeout_seconds"},
		{"read_timeout_seconds overflow", "[server]\nread_timeout_seconds = 9223372037", "server.read_timeout_seconds"},
		{"idle_timeout_seconds zero", "[server]\nidle_timeout_seconds = 0", "server.idle_timeout_seconds"},
		{"idle_timeout_seconds negative", "[server]\nidle_timeout_seconds = -1", "server.idle_timeout_seconds"},
		{"idle_timeout_seconds overflow", "[server]\nidle_timeout_seconds = 9223372037", "server.idle_timeout_seconds"},
		{"TLS files", "[server.tls]\nenabled = true", "server.tls"},
		{"listen port", "[server]\nlisten_address = \"127.0.0.1:99999\"", "server.listen_address"},
		{"invalid proxy", "[server]\ntrusted_proxies = [\"not-an-ip\"]", "server.trusted_proxies"},
		{"invalid origin", "[server]\nallowed_origins = [\"https://client.example.com:9443/path\"]", "server.allowed_origins"},
		{"INBOX", "[mail.special_folders]\narchive = \"inbox\"", "mail.special_folders.archive"},
		{"duplicate folders", "[mail.special_folders]\nsent = \"Same\"\ntrash = \"Same\"", "mail.special_folders.trash"},
		{"account limit", "[mail.accounts.\"user@example.com\"]\nmax_sessions = 0", "max_sessions"},
		{"account encryption", "[mail.accounts.\"user@example.com\".smtp]\nencryption = \"none\"", "encryption"},
		{"account port", "[mail.accounts.\"user@example.com\".imap]\nport = 0", "port"},
		{"domain server", "[mail.domains.\"example.com\".imap]\nhost = \"imap.example.com\"", "port"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Each case gets a public URL separately to isolate the setting
			// under test without declaring duplicate TOML tables.
			cfg := loadValidationConfig(t, tc.overrides)
			cfg.Server.PublicURL = "https://mail.example.com:8443"
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("expected %s validation error, got %v", tc.key, err)
			}
		})
	}
}

func TestValidateInheritedFolderConflict(t *testing.T) {
	cfg := loadValidationConfig(t, strings.Replace(validDeployment, "sent = \"INBOX/Sent\"", "sent = \"Trash\"", 1))
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "effective") {
		t.Fatalf("expected inherited folder conflict, got %v", err)
	}
}

func TestValidateMultipleDefaultDomains(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment)
	domain := cfg.Mail.Domains["example.com"]
	cfg.Mail.Domains["example.net"] = domain
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "default login domain") {
		t.Fatalf("expected default domain conflict, got %v", err)
	}
}

func TestDatabaseConfigurationDefaultsAndOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment)
	if cfg.Database.MaxConnections != 4 || cfg.Database.BusyTimeoutMS != 5000 {
		t.Fatal("unexpected database defaults")
	}
	cfg = loadValidationConfig(t, validDeployment+"\n[database]\nmax_connections = 8\nbusy_timeout_ms = 2500\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Database.MaxConnections != 8 || cfg.Database.BusyTimeoutMS != 2500 || cfg.Database.Path != "data/postela.sqlite" {
		t.Fatal("database overrides did not preserve unrelated defaults")
	}
}

func TestBackupConfigurationDefaultsAndOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment)
	if cfg.Database.Backup.AutomaticDirectory != "backups/automatic" || cfg.Database.Backup.PreMigrationDirectory != "backups/pre-migration" || cfg.Database.Backup.MaxBackups != 7 || cfg.Database.Backup.IntervalHours != 24 {
		t.Fatal("unexpected backup defaults")
	}
	cfg = loadValidationConfig(t, validDeployment+"\n[database.backup]\nautomatic_directory = \"/mnt/backup/postela\"\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Database.Backup.AutomaticDirectory != "/mnt/backup/postela" || cfg.Database.Backup.PreMigrationDirectory != "backups/pre-migration" || cfg.Database.Backup.MaxBackups != 7 {
		t.Fatal("backup override did not preserve unrelated defaults")
	}
}

func TestObsoleteBackupDirectoryIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, validDeployment+"\n[database.backup]\ndirectory = \"old-backups\"\n")
	cfg, unknown, err := Load("../../config.default.toml", path)
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 1 || unknown[0] != "database.backup.directory" || cfg.Database.Backup.AutomaticDirectory != "backups/automatic" || cfg.Database.Backup.PreMigrationDirectory != "backups/pre-migration" {
		t.Fatalf("obsolete backup key not ignored: %v", unknown)
	}
}

func TestIMAPReconnectConfigurationOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment+"\n[imap]\nreconnect_interval_ms = 3500\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.IMAP.ReconnectIntervalMS == nil || *cfg.IMAP.ReconnectIntervalMS != 3500 ||
		cfg.IMAP.ReconnectTimeoutMS == nil || *cfg.IMAP.ReconnectTimeoutMS != 10000 {
		t.Fatal("interval override did not preserve timeout default")
	}
	cfg = loadValidationConfig(t, validDeployment+"\n[imap]\nreconnect_timeout_ms = 15000\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.IMAP.ReconnectIntervalMS == nil || *cfg.IMAP.ReconnectIntervalMS != 2000 ||
		cfg.IMAP.ReconnectTimeoutMS == nil || *cfg.IMAP.ReconnectTimeoutMS != 15000 {
		t.Fatal("timeout override did not preserve interval default")
	}
}

func TestWebSocketReconnectConfigurationOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment+"\n[websocket]\nreconnect_interval_ms = 3000\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.WebSocket.ReconnectIntervalMS == nil || *cfg.WebSocket.ReconnectIntervalMS != 3000 ||
		cfg.WebSocket.ConnectTimeoutMS == nil || *cfg.WebSocket.ConnectTimeoutMS != 5000 {
		t.Fatal("interval override did not preserve timeout default")
	}
	if got, err := cfg.SessionRetention(); err != nil || got != 25*time.Second {
		t.Fatalf("overridden retention = %v, %v; want 25s", got, err)
	}
	cfg = loadValidationConfig(t, validDeployment+"\n[websocket]\nconnect_timeout_ms = 8000\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.WebSocket.ReconnectIntervalMS == nil || *cfg.WebSocket.ReconnectIntervalMS != 2000 ||
		cfg.WebSocket.ConnectTimeoutMS == nil || *cfg.WebSocket.ConnectTimeoutMS != 8000 {
		t.Fatal("timeout override did not preserve interval default")
	}
	if got, err := cfg.InitialConnectionWindow(); err != nil || got != 39*time.Second {
		t.Fatalf("overridden initial connection window = %v, %v; want 39s", got, err)
	}
}

func TestIMAPLoginTimeoutOverride(t *testing.T) {
	cfg := loadValidationConfig(t, validDeployment+"\n[imap]\nlogin_timeout_ms = 15000\n")
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.IMAP.LoginTimeoutMS == nil || *cfg.IMAP.LoginTimeoutMS != 15000 ||
		cfg.IMAP.ReconnectTimeoutMS == nil || *cfg.IMAP.ReconnectTimeoutMS != 10000 {
		t.Fatal("login timeout override affected recovery policy")
	}
	cfg = loadValidationConfig(t, validDeployment+"\n[imap]\nreconnect_timeout_ms = 15000\n")
	if cfg.IMAP.LoginTimeoutMS == nil || *cfg.IMAP.LoginTimeoutMS != 10000 {
		t.Fatal("recovery timeout override affected login policy")
	}
}

func TestHTTPTransportTimeoutOverrides(t *testing.T) {
	cfg := loadValidationConfig(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\nread_header_timeout_seconds = 8\nread_timeout_seconds = 20\nidle_timeout_seconds = 120\n")
	if err := cfg.Validate(); err != nil { t.Fatal(err) }
	if cfg.Server.ReadHeaderTimeoutSeconds != 8 || cfg.Server.ReadTimeoutSeconds != 20 || cfg.Server.IdleTimeoutSeconds != 120 {
		t.Fatal("HTTP transport overrides not applied")
	}
	cfg = loadValidationConfig(t, "[server]\npublic_url = \"https://mail.example.com:8443\"\nread_timeout_seconds = 15\n")
	if err := cfg.Validate(); err != nil { t.Fatal(err) }
	if cfg.Server.ReadHeaderTimeoutSeconds != 5 || cfg.Server.ReadTimeoutSeconds != 15 || cfg.Server.IdleTimeoutSeconds != 60 {
		t.Fatal("HTTP transport override changed unrelated defaults")
	}
}

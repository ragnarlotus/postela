package config

import (
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Validate checks the effective configuration against the approved semantic
// constraints. Automatic resource sizing and implementation-dependent defaults
// are resolved separately before service startup.
func (c Config) Validate() error {
	positive := []struct {
		key   string
		value int64
	}{
		{"server.shutdown_timeout_seconds", c.Server.ShutdownTimeoutSeconds},
		{"authentication.max_failed_attempts_per_ip", c.Authentication.MaxFailedAttemptsPerIP},
		{"authentication.attempt_window_seconds", c.Authentication.AttemptWindowSeconds},
		{"authentication.block_duration_seconds", c.Authentication.BlockDurationSeconds},
		{"sessions.max_sessions_per_account", c.Sessions.MaxSessionsPerAccount},
		{"queues.max_wait_seconds", c.Queues.MaxWaitSeconds},
		{"logging.max_file_size", c.Logging.MaxFileSize},
		{"logging.max_files", c.Logging.MaxFiles},
		{"database.max_connections", c.Database.MaxConnections},
		{"database.busy_timeout_ms", c.Database.BusyTimeoutMS},
		{"database.backup.interval_hours", c.Database.Backup.IntervalHours},
		{"database.backup.max_backups", c.Database.Backup.MaxBackups},
		{"client_preferences.max_clients_per_account", c.ClientPreferences.MaxClientsPerAccount},
		{"client_preferences.max_preferences_per_client", c.ClientPreferences.MaxPreferencesPerClient},
		{"client_preferences.max_key_chars", c.ClientPreferences.MaxKeyChars},
		{"client_preferences.max_value_bytes", c.ClientPreferences.MaxValueBytes},
		{"client_preferences.inactivity_retention_days", c.ClientPreferences.InactivityRetentionDays},
		{"account_preferences.page_size", c.AccountPreferences.PageSize},
		{"pagination.min_page_size", c.Pagination.MinPageSize},
		{"pagination.max_page_size", c.Pagination.MaxPageSize},
		{"pagination.max_number_pages", c.Pagination.MaxNumberPages},
		{"search.max_results", c.Search.MaxResults},
	}
	for _, entry := range positive {
		if entry.value <= 0 {
			return fmt.Errorf("%s: must be a positive integer", entry.key)
		}
	}

	if c.Database.MaxConnections > math.MaxInt32 {
		return fmt.Errorf("database.max_connections: exceeds the supported integer range")
	}
	if c.Database.BusyTimeoutMS > math.MaxInt32 {
		return fmt.Errorf("database.busy_timeout_ms: exceeds the supported integer range")
	}
	if c.Database.Backup.IntervalHours > math.MaxInt64/int64(time.Hour) {
		return fmt.Errorf("database.backup.interval_hours: exceeds the supported duration range")
	}
	if c.ClientPreferences.InactivityRetentionDays > math.MaxInt64/int64(24*time.Hour) {
		return fmt.Errorf("client_preferences.inactivity_retention_days: exceeds the supported duration range")
	}

	limits := []struct {
		key   string
		value ResourceLimit
	}{
		{"sessions.max_sessions", c.Sessions.MaxSessions},
		{"imap.max_connections_per_session", c.IMAP.MaxConnectionsPerSession},
		{"queues.max_pending_operations", c.Queues.MaxPendingOperations},
		{"queues.max_pending_responses", c.Queues.MaxPendingResponses},
		{"cache.max_sort_uids", c.Cache.MaxSortUIDs},
		{"cache.max_thread_uids", c.Cache.MaxThreadUIDs},
		{"composition.max_attachment_size", c.Composition.MaxAttachmentSize},
		{"composition.max_message_size", c.Composition.MaxMessageSize},
	}
	for _, entry := range limits {
		if !entry.value.Automatic && entry.value.Value <= 0 {
			return fmt.Errorf("%s: must be a positive integer or auto", entry.key)
		}
	}
	if c.WebSocket.ReconnectAttempts < 1 || c.WebSocket.ReconnectAttempts > 3 {
		return fmt.Errorf("websocket.reconnect_attempts: must be between 1 and 3")
	}

	// Explicit timing values must be positive; runtime construction also
	// requires the effective durations to be resolved.
	durations := []struct {
		key   string
		value *int64
	}{
		{"imap.login_timeout_ms", c.IMAP.LoginTimeoutMS},
		{"imap.reconnect_interval_ms", c.IMAP.ReconnectIntervalMS},
		{"imap.reconnect_timeout_ms", c.IMAP.ReconnectTimeoutMS},
		{"websocket.reconnect_interval_ms", c.WebSocket.ReconnectIntervalMS},
		{"websocket.connect_timeout_ms", c.WebSocket.ConnectTimeoutMS},
	}
	for _, entry := range durations {
		if entry.value != nil && *entry.value <= 0 {
			return fmt.Errorf("%s: must be a positive integer", entry.key)
		}
	}

	if c.IMAP.LoginTimeoutMS != nil && *c.IMAP.LoginTimeoutMS > math.MaxInt64/1000000 {
		return fmt.Errorf("imap.login_timeout_ms: exceeds the supported duration")
	}

	if c.Pagination.MinPageSize > c.AccountPreferences.PageSize || c.AccountPreferences.PageSize > c.Pagination.MaxPageSize {
		return fmt.Errorf("account_preferences.page_size: must be within pagination.min_page_size and pagination.max_page_size")
	}
	if !slices.Contains([]string{"date", "sender_name", "sender_email", "subject"}, c.AccountPreferences.Sort.By) {
		return fmt.Errorf("account_preferences.sort.by: unsupported folder-list sorting criterion")
	}
	if !slices.Contains([]string{"asc", "desc"}, c.AccountPreferences.Sort.Direction) {
		return fmt.Errorf("account_preferences.sort.direction: must be asc or desc")
	}
	if !slices.Contains([]string{"date", "folder", "sender_name", "sender_email", "subject"}, c.Search.SortBy) {
		return fmt.Errorf("search.sort_by: unsupported search sorting criterion")
	}
	if !slices.Contains([]string{"asc", "desc"}, c.Search.SortDirection) {
		return fmt.Errorf("search.sort_direction: must be asc or desc")
	}
	if !slices.Contains([]string{"html", "text"}, c.AccountPreferences.MessageFormat) {
		return fmt.Errorf("account_preferences.message_format: must be html or text")
	}
	if !slices.Contains([]string{"DEBUG", "INFO", "WARN", "ERROR"}, c.Logging.Level) {
		return fmt.Errorf("logging.level: must be DEBUG, INFO, WARN or ERROR")
	}
	paths := []struct {
		key   string
		value string
	}{
		{"logging.directory", c.Logging.Directory},
		{"database.path", c.Database.Path},
		{"database.backup.automatic_directory", c.Database.Backup.AutomaticDirectory},
		{"database.backup.pre_migration_directory", c.Database.Backup.PreMigrationDirectory},
	}
	for _, entry := range paths {
		if strings.TrimSpace(entry.value) == "" {
			return fmt.Errorf("%s: must not be empty", entry.key)
		}
	}
	if filepath.Clean(c.Database.Backup.AutomaticDirectory) == filepath.Clean(c.Database.Backup.PreMigrationDirectory) {
		return fmt.Errorf("database.backup: automatic_directory and pre_migration_directory must be distinct")
	}
	if err := c.validateServer(); err != nil {
		return err
	}
	return c.validateMail()
}

func (c Config) validateServer() error {
	for _, timeout := range []struct {
		key string
		seconds int64
	}{
		{"server.read_header_timeout_seconds", c.Server.ReadHeaderTimeoutSeconds},
		{"server.read_timeout_seconds", c.Server.ReadTimeoutSeconds},
		{"server.idle_timeout_seconds", c.Server.IdleTimeoutSeconds},
	} {
		if timeout.seconds <= 0 || timeout.seconds > math.MaxInt64/int64(time.Second) {
			return fmt.Errorf("%s: must be a positive integer within the supported duration", timeout.key)
		}
	}
	host, port, err := net.SplitHostPort(c.Server.ListenAddress)
	n, portErr := strconv.Atoi(port)
	if _, ipErr := netip.ParseAddr(host); err != nil || ipErr != nil || portErr != nil || n < 1 || n > 65535 {
		return fmt.Errorf("server.listen_address: must specify an IP address and valid port")
	}
	publicURL, err := url.Parse(c.Server.PublicURL)
	if err != nil || publicURL.Scheme != "https" || publicURL.Hostname() == "" || publicURL.User != nil || publicURL.RawQuery != "" || publicURL.ForceQuery || publicURL.Fragment != "" || !validURLPort(publicURL) {
		return fmt.Errorf("server.public_url: must specify a valid public HTTPS URL")
	}
	for i, proxy := range c.Server.TrustedProxies {
		if _, err := netip.ParseAddr(proxy); err == nil {
			continue
		}
		if _, err := netip.ParsePrefix(proxy); err != nil {
			return fmt.Errorf("server.trusted_proxies[%d]: must be an IP address or CIDR range", i)
		}
	}
	for i, origin := range c.Server.AllowedOrigins {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !validURLPort(u) {
			return fmt.Errorf("server.allowed_origins[%d]: must specify an HTTP or HTTPS origin", i)
		}
	}
	if c.Server.TLS.Enabled && (strings.TrimSpace(c.Server.TLS.CertFile) == "" || strings.TrimSpace(c.Server.TLS.KeyFile) == "") {
		return fmt.Errorf("server.tls: cert_file and key_file are required when TLS is enabled")
	}
	return nil
}

func validURLPort(u *url.URL) bool {
	port := u.Port()
	if port == "" {
		return !strings.HasSuffix(u.Host, ":")
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func (c Config) validateMail() error {
	if err := validateSpecialFolders("mail.special_folders", c.Mail.SpecialFolders); err != nil {
		return err
	}
	domains := make([]string, 0, len(c.Mail.Domains))
	for name := range c.Mail.Domains {
		domains = append(domains, name)
	}
	slices.Sort(domains)
	defaultCount := 0
	for _, name := range domains {
		domain := c.Mail.Domains[name]
		key := fmt.Sprintf("mail.domains.%q", name)
		if domain.Default {
			defaultCount++
			if defaultCount > 1 {
				return fmt.Errorf("mail.domains: at most one default login domain is permitted")
			}
		}
		if err := validateMailServer(key+".imap", domain.IMAP); err != nil {
			return err
		}
		if err := validateMailServer(key+".smtp", domain.SMTP); err != nil {
			return err
		}
		if err := validateSpecialFolders(key+".special_folders", domain.SpecialFolders); err != nil {
			return err
		}
		effective := c.Mail.SpecialFolders
		overrideFolders(&effective, domain.SpecialFolders)
		if err := validateSpecialFolders(key+".special_folders (effective)", effective); err != nil {
			return err
		}
	}
	accounts := make([]string, 0, len(c.Mail.Accounts))
	for name := range c.Mail.Accounts {
		accounts = append(accounts, name)
	}
	slices.Sort(accounts)
	for _, name := range accounts {
		account := c.Mail.Accounts[name]
		key := fmt.Sprintf("mail.accounts.%q", name)
		if account.MaxSessions != nil && *account.MaxSessions <= 0 {
			return fmt.Errorf("%s.max_sessions: must be a positive integer", key)
		}
		if err := validateMailOverride(key+".imap", account.IMAP); err != nil {
			return err
		}
		if err := validateMailOverride(key+".smtp", account.SMTP); err != nil {
			return err
		}
	}
	return nil
}

func validateMailServer(key string, server MailServer) error {
	return validateMailOverride(key, MailServerOverride{
		Host: &server.Host, Port: &server.Port, Encryption: &server.Encryption,
	})
}

func validateMailOverride(key string, server MailServerOverride) error {
	if server.Host != nil && strings.TrimSpace(*server.Host) == "" {
		return fmt.Errorf("%s.host: must not be empty", key)
	}
	if server.Port != nil && (*server.Port < 1 || *server.Port > 65535) {
		return fmt.Errorf("%s.port: must be between 1 and 65535", key)
	}
	if server.Encryption != nil && *server.Encryption != "tls" && *server.Encryption != "starttls" {
		return fmt.Errorf("%s.encryption: must be tls or starttls", key)
	}
	if server.Username != nil && *server.Username == "" {
		return fmt.Errorf("%s.username: must not be empty", key)
	}
	return nil
}

func overrideFolders(base *SpecialFolders, overrides SpecialFolders) {
	for _, pair := range []struct {
		target **string
		value  *string
	}{
		{&base.Sent, overrides.Sent}, {&base.Drafts, overrides.Drafts},
		{&base.Trash, overrides.Trash}, {&base.Junk, overrides.Junk},
		{&base.Archive, overrides.Archive},
	} {
		if pair.value != nil {
			*pair.target = pair.value
		}
	}
}

func validateSpecialFolders(key string, folders SpecialFolders) error {
	seen := make(map[string]string)
	for _, entry := range []struct {
		role  string
		value *string
	}{
		{"sent", folders.Sent}, {"drafts", folders.Drafts},
		{"trash", folders.Trash}, {"junk", folders.Junk},
		{"archive", folders.Archive},
	} {
		if entry.value == nil {
			continue
		}
		if *entry.value == "" || strings.EqualFold(*entry.value, "INBOX") {
			return fmt.Errorf("%s.%s: must be a nonempty mailbox name other than INBOX", key, entry.role)
		}
		if other, ok := seen[*entry.value]; ok {
			return fmt.Errorf("%s.%s: duplicates the %s mailbox mapping", key, entry.role, other)
		}
		seen[*entry.value] = entry.role
	}
	return nil
}

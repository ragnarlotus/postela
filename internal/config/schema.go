package config

import "errors"

// ResourceLimit retains the configured numeric limit or the unresolved "auto"
// value. Automatic limits must be resolved before they are used at runtime.
type ResourceLimit struct {
	Automatic bool
	Value     int64
}

func (l *ResourceLimit) UnmarshalTOML(value any) error {
	switch v := value.(type) {
	case int64:
		if v > 0 {
			*l = ResourceLimit{Value: v}
			return nil
		}
	case string:
		if v == "auto" {
			*l = ResourceLimit{Automatic: true}
			return nil
		}
	}
	return errors.New("expected a positive integer or the string auto")
}

type Config struct {
	Server struct {
		ListenAddress          string   `toml:"listen_address"`
		PublicURL              string   `toml:"public_url"`
		TrustedProxies         []string `toml:"trusted_proxies"`
		AllowedOrigins         []string `toml:"allowed_origins"`
		ShutdownTimeoutSeconds int64    `toml:"shutdown_timeout_seconds"`
		ReadHeaderTimeoutSeconds int64    `toml:"read_header_timeout_seconds"`
		ReadTimeoutSeconds       int64    `toml:"read_timeout_seconds"`
		IdleTimeoutSeconds       int64    `toml:"idle_timeout_seconds"`
		TLS                    struct {
			Enabled  bool   `toml:"enabled"`
			CertFile string `toml:"cert_file"`
			KeyFile  string `toml:"key_file"`
		} `toml:"tls"`
	} `toml:"server"`
	Authentication struct {
		MaxFailedAttemptsPerIP int64 `toml:"max_failed_attempts_per_ip"`
		AttemptWindowSeconds   int64 `toml:"attempt_window_seconds"`
		BlockDurationSeconds   int64 `toml:"block_duration_seconds"`
		ExposeBlockExpiration  bool  `toml:"expose_block_expiration"`
	} `toml:"authentication"`
	Sessions struct {
		MaxSessions           ResourceLimit `toml:"max_sessions"`
		MaxSessionsPerAccount int64         `toml:"max_sessions_per_account"`
	} `toml:"sessions"`
	IMAP struct {
		MaxConnectionsPerSession ResourceLimit `toml:"max_connections_per_session"`
		LoginTimeoutMS           *int64         `toml:"login_timeout_ms"`
		ReconnectIntervalMS      *int64         `toml:"reconnect_interval_ms"`
		ReconnectTimeoutMS       *int64         `toml:"reconnect_timeout_ms"`
	} `toml:"imap"`
	WebSocket struct {
		ReconnectAttempts   int64 `toml:"reconnect_attempts"`
		ReconnectIntervalMS *int64 `toml:"reconnect_interval_ms"`
		ConnectTimeoutMS     *int64 `toml:"connect_timeout_ms"`
	} `toml:"websocket"`
	Queues struct {
		MaxPendingOperations ResourceLimit `toml:"max_pending_operations"`
		MaxPendingResponses  ResourceLimit `toml:"max_pending_responses"`
		MaxWaitSeconds       int64         `toml:"max_wait_seconds"`
	} `toml:"queues"`
	Logging struct {
		Level       string `toml:"level"`
		Directory   string `toml:"directory"`
		MaxFileSize int64  `toml:"max_file_size"`
		MaxFiles    int64  `toml:"max_files"`
	} `toml:"logging"`
	Database struct {
		Path           string `toml:"path"`
		MaxConnections int64  `toml:"max_connections"`
		BusyTimeoutMS  int64  `toml:"busy_timeout_ms"`
		Backup         struct {
			AutomaticDirectory    string `toml:"automatic_directory"`
			PreMigrationDirectory string `toml:"pre_migration_directory"`
			IntervalHours         int64  `toml:"interval_hours"`
			MaxBackups             int64  `toml:"max_backups"`
		} `toml:"backup"`
	} `toml:"database"`
	ClientPreferences struct {
		MaxClientsPerAccount    int64 `toml:"max_clients_per_account"`
		MaxPreferencesPerClient int64 `toml:"max_preferences_per_client"`
		MaxKeyChars             int64 `toml:"max_key_chars"`
		MaxValueBytes           int64 `toml:"max_value_bytes"`
		InactivityRetentionDays int64 `toml:"inactivity_retention_days"`
	} `toml:"client_preferences"`
	AccountPreferences struct {
		PageSize          int64  `toml:"page_size"`
		DeleteToTrash     bool   `toml:"delete_to_trash"`
		ThreadView        bool   `toml:"thread_view"`
		ThreadMultifolder bool   `toml:"thread_multifolder"`
		MarkAsRead        bool   `toml:"mark_as_read"`
		MessageFormat     string `toml:"message_format"`
		Sort              struct {
			By        string `toml:"by"`
			Direction string `toml:"direction"`
		} `toml:"sort"`
	} `toml:"account_preferences"`
	Pagination struct {
		MinPageSize    int64 `toml:"min_page_size"`
		MaxPageSize    int64 `toml:"max_page_size"`
		MaxNumberPages int64 `toml:"max_number_pages"`
	} `toml:"pagination"`
	Cache struct {
		MaxSortUIDs   ResourceLimit `toml:"max_sort_uids"`
		MaxThreadUIDs ResourceLimit `toml:"max_thread_uids"`
	} `toml:"cache"`
	Search struct {
		SortBy        string `toml:"sort_by"`
		SortDirection string `toml:"sort_direction"`
		MaxResults    int64  `toml:"max_results"`
	} `toml:"search"`
	Folders struct {
		AllowDeleteNonemptyFolders   bool `toml:"allow_delete_nonempty_folders"`
		AllowRecursiveFolderDeletion bool `toml:"allow_recursive_folder_deletion"`
		AllowDeleteSpecialFolders    bool `toml:"allow_delete_special_folders"`
	} `toml:"folders"`
	Composition struct {
		MaxAttachmentSize ResourceLimit `toml:"max_attachment_size"`
		MaxMessageSize    ResourceLimit `toml:"max_message_size"`
	} `toml:"composition"`
	Mail struct {
		Domains        map[string]MailDomain  `toml:"domains"`
		Accounts       map[string]MailAccount `toml:"accounts"`
		SpecialFolders SpecialFolders       `toml:"special_folders"`
	} `toml:"mail"`
}

type MailDomain struct {
	Default        bool              `toml:"default"`
	IMAP           MailServer        `toml:"imap"`
	SMTP           MailServer        `toml:"smtp"`
	SpecialFolders SpecialFolders     `toml:"special_folders"`
}

type MailServer struct {
	Host       string `toml:"host"`
	Port       int64  `toml:"port"`
	Encryption string `toml:"encryption"`
}

// Pointers distinguish an omitted account override (inherit from the domain)
// from an explicit value, including an invalid empty or zero value.
type MailServerOverride struct {
	Host       *string `toml:"host"`
	Port       *int64  `toml:"port"`
	Encryption *string `toml:"encryption"`
	Username   *string `toml:"username"`
}

type MailAccount struct {
	MaxSessions *int64             `toml:"max_sessions"`
	IMAP        MailServerOverride `toml:"imap"`
	SMTP        MailServerOverride `toml:"smtp"`
}

type SpecialFolders struct {
	Sent    *string `toml:"sent"`
	Drafts  *string `toml:"drafts"`
	Trash   *string `toml:"trash"`
	Junk    *string `toml:"junk"`
	Archive *string `toml:"archive"`
}

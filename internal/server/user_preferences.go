package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	wireimap "github.com/kiliant/go-imap"
	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/mail/folders"
	"github.com/ragnarlotus/postela/internal/storage"
)

// resolveGeneralPreferences resolves RTGS001–RTGS010 independently of mailbox
// discovery and IMAP capability fallbacks. The caller must add effective
// special_folders before returning the complete user_preferences object.
// pageSizeUnavailable signals RTGS005 without changing the saved override.
func resolveGeneralPreferences(cfg config.Config, overrides map[string]json.RawMessage) (effective map[string]json.RawMessage, pageSizeUnavailable bool, err error) {
	defaults := map[string]any{
		"page_size":          cfg.AccountPreferences.PageSize,
		"delete_to_trash":    cfg.AccountPreferences.DeleteToTrash,
		"thread_view":        cfg.AccountPreferences.ThreadView,
		"thread_multifolder": cfg.AccountPreferences.ThreadMultifolder,
		"mark_as_read":       cfg.AccountPreferences.MarkAsRead,
		"message_format":     cfg.AccountPreferences.MessageFormat,
		"sort": map[string]string{
			"by":        cfg.AccountPreferences.Sort.By,
			"direction": cfg.AccountPreferences.Sort.Direction,
		},
	}
	effective = make(map[string]json.RawMessage, len(defaults)+1)
	for key, value := range defaults {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, false, fmt.Errorf("encode default preference %s: %w", key, err)
		}
		effective[key] = raw
	}
	for key, raw := range overrides {
		switch key {
		case "page_size":
			var size int64
			if json.Unmarshal(raw, &size) != nil || size <= 0 {
				return nil, false, fmt.Errorf("invalid stored page_size preference")
			}
			if size < cfg.Pagination.MinPageSize || size > cfg.Pagination.MaxPageSize {
				pageSizeUnavailable = true
				continue
			}
		case "delete_to_trash", "thread_view", "thread_multifolder", "mark_as_read":
			// Unmarshal into a bool alone would accept JSON null.
			if string(raw) != "true" && string(raw) != "false" {
				return nil, false, fmt.Errorf("invalid stored boolean preference %s", key)
			}
		case "message_format":
			var format string
			if json.Unmarshal(raw, &format) != nil || !slices.Contains([]string{"html", "text"}, format) {
				return nil, false, fmt.Errorf("invalid stored message_format preference")
			}
		case "sort":
			var sort map[string]string
			if json.Unmarshal(raw, &sort) != nil || len(sort) != 2 ||
				!slices.Contains([]string{"date", "sender_name", "sender_email", "subject"}, sort["by"]) ||
				!slices.Contains([]string{"asc", "desc"}, sort["direction"]) {
				return nil, false, fmt.Errorf("invalid stored sort preference")
			}
		case "timezone":
			var zone string
			if json.Unmarshal(raw, &zone) != nil || zone == "" || zone == "Local" {
				return nil, false, fmt.Errorf("invalid stored timezone preference")
			}
			if _, err := time.LoadLocation(zone); err != nil {
				return nil, false, fmt.Errorf("unrecognized stored timezone preference")
			}
		case "special_folders":
			// Resolved separately from the live mailbox inventory.
			continue
		default:
			return nil, false, fmt.Errorf("unrecognized stored account preference")
		}
		effective[key] = slices.Clone(raw)
	}
	return effective, pageSizeUnavailable, nil
}

// effectiveUserPreferences includes internal resolution diagnostics for the
// caller's warning delivery, not extra properties in the preference object.
type effectiveUserPreferences struct {
	Values map[string]json.RawMessage
	PageSizeUnavailable bool
	UnavailableSpecialFolders []string
}

// resolveUserPreferences combines general overrides and all five special
// folder roles using a successfully retrieved current mailbox inventory.
// It is shared by login and subsequent account preference reads.
func resolveUserPreferences(cfg config.Config, email string, overrides map[string]json.RawMessage, inventory []*wireimap.ListData) (effectiveUserPreferences, error) {
	_, domain, ok := strings.Cut(email, "@")
	if !ok {
		return effectiveUserPreferences{}, fmt.Errorf("resolved account email is required")
	}
	domainConfig, ok := cfg.Mail.Domains[domain]
	if !ok {
		return effectiveUserPreferences{}, fmt.Errorf("resolved account domain is not configured")
	}
	values, pageSizeUnavailable, err := resolveGeneralPreferences(cfg, overrides)
	if err != nil {
		return effectiveUserPreferences{}, err
	}
	special, err := folders.ResolveSpecialFolders(cfg.Mail.SpecialFolders, domainConfig.SpecialFolders, overrides["special_folders"], inventory)
	if err != nil {
		return effectiveUserPreferences{}, err
	}
	raw, err := json.Marshal(special.Mappings)
	if err != nil {
		return effectiveUserPreferences{}, fmt.Errorf("encode effective special folders: %w", err)
	}
	values["special_folders"] = raw
	return effectiveUserPreferences{
		Values: values,
		PageSizeUnavailable: pageSizeUnavailable,
		UnavailableSpecialFolders: special.UnavailableRoles,
	}, nil
}

// readLoginPreferences loads the existing preference snapshot and resolves it
// without writing login metadata or creating registrations. The caller must
// have authenticated the account and obtained a successful LIST inventory,
// and must coordinate login with account deletion until admission completes.
func readLoginPreferences(ctx context.Context, db *sql.DB, cfg config.Config, email, clientID string, inventory []*wireimap.ListData) (int64, effectiveUserPreferences, map[string]json.RawMessage, error) {
	stored, err := storage.ReadLoginPreferences(ctx, db, email, clientID)
	if err != nil {
		return 0, effectiveUserPreferences{}, nil, err
	}
	effective, err := resolveUserPreferences(cfg, email, stored.UserOverrides, inventory)
	if err != nil {
		return 0, effectiveUserPreferences{}, nil, err
	}
	return stored.AccountID, effective, stored.ClientPreferences, nil
}

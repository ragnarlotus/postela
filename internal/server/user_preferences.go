package server

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/ragnarlotus/postela/internal/config"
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

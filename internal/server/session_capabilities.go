package server

import (
	"slices"

	"github.com/ragnarlotus/postela/internal/config"
	"github.com/ragnarlotus/postela/internal/protocol"
)

// sessionCapabilities projects the authenticated account's advertised
// capabilities and effective preferences into RTCA043's public contract.
// The caller supplies the resolved account sort preference, not the current
// view's temporary sort. This never changes the saved preference or issues
// CAPABILITY. Base folder operations remain subject to actual IMAP permissions.
func sessionCapabilities(cfg config.Config, advertised map[string]bool, requested protocol.SortPreference) protocol.SessionCapabilities {
	options := make([]string, 0, 4)
	if advertised["SORT"] {
		options = append(options, "date")
		if advertised["SORT=DISPLAY"] {
			options = append(options, "sender_name")
		}
		// Native FROM orders by the address local part (RFC 5256), as
		// explicitly approved for folder listings. Search is independent.
		options = append(options, "sender_email", "subject")
	}
	return protocol.SessionCapabilities{
		MessagesList: protocol.MessageListCapabilities{
			Threading: advertised["THREAD=REFS"],
			Sort: protocol.SortCapabilities{
				Options: options,
				Default: effectiveListingSort(options, requested),
			},
		},
		MessagesSearch: protocol.MessageSearchCapabilities{
			Sort: protocol.SortCapabilities{
				Options: []string{"date", "folder", "sender_name", "sender_email", "subject"},
				Default: &protocol.SortPreference{By: cfg.Search.SortBy, Direction: cfg.Search.SortDirection},
			},
		},
		Messages: protocol.MessageCapabilities{
			Move: advertised["MOVE"] || advertised["UIDPLUS"],
			PermanentDelete: advertised["UIDPLUS"],
		},
		Folders: protocol.FolderCapabilities{
			Create: true,
			Rename: true,
			Move: true,
			Delete: true,
			DeleteNonempty: cfg.Folders.AllowDeleteNonemptyFolders,
			DeleteRecursive: cfg.Folders.AllowRecursiveFolderDeletion,
			DeleteSpecial: cfg.Folders.AllowDeleteSpecialFolders,
		},
	}
}

// effectiveListingSort applies the same capability fallback to account
// defaults and temporary listing sort requests. An absent result means the
// server-provided order must be used without claiming a particular sort.
func effectiveListingSort(options []string, requested protocol.SortPreference) *protocol.SortPreference {
	if len(options) == 0 {
		return nil
	}
	if slices.Contains(options, requested.By) {
		return &requested
	}
	if requested.By == "sender_name" && slices.Contains(options, "sender_email") {
		return &protocol.SortPreference{By: "sender_email", Direction: requested.Direction}
	}
	if slices.Contains(options, "date") {
		return &protocol.SortPreference{By: "date", Direction: "desc"}
	}
	return &protocol.SortPreference{By: options[0], Direction: "desc"}
}

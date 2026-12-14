package folders

import (
	"encoding/json"
	"fmt"
	"strings"

	wireimap "github.com/kiliant/go-imap"
	"github.com/ragnarlotus/postela/internal/config"
)

var specialRoles = []string{"sent", "drafts", "trash", "junk", "archive"}

// SpecialFolderResolution holds the complete five-role effective object and
// unavailable roles for RTGS014–RTGS017. ConflictingRoles additionally lets
// preference updates detect duplicate assignments before committing.
type SpecialFolderResolution struct {
	Mappings         map[string]*string
	UnavailableRoles []string
	ConflictingRoles []string
}

// ResolveSpecialFolders evaluates a successful current LIST inventory. It
// never modifies the inventory or stored preferences. Explicit null overrides
// block all fallback sources (RTRM005, confirmed deletion). Mailbox names are
// compared exactly except for the reserved INBOX name.
func ResolveSpecialFolders(global, domain config.SpecialFolders, stored json.RawMessage, inventory []*wireimap.ListData) (SpecialFolderResolution, error) {
	overrides := make(map[string]*string)
	if len(stored) != 0 {
		if err := json.Unmarshal(stored, &overrides); err != nil || overrides == nil {
			return SpecialFolderResolution{}, fmt.Errorf("invalid stored special_folders object")
		}
		for role, name := range overrides {
			if !isSpecialRole(role) || (name != nil && (*name == "" || strings.EqualFold(*name, "INBOX"))) {
				return SpecialFolderResolution{}, fmt.Errorf("invalid stored special-folder assignment")
			}
		}
	}

	// Collect distinct eligible full names; repeated LIST entries do not
	// manufacture additional candidates for a role.
	available := make(map[string]bool)
	discovered := make(map[string]map[string]bool)
	for _, role := range specialRoles {
		discovered[role] = make(map[string]bool)
	}
	for _, mailbox := range inventory {
		if mailbox == nil || mailbox.Mailbox == "" || strings.EqualFold(mailbox.Mailbox, "INBOX") {
			continue
		}
		eligible := true
		for _, attr := range mailbox.Attrs {
			if strings.EqualFold(string(attr), `\Noselect`) || strings.EqualFold(string(attr), `\NonExistent`) {
				eligible = false
				break
			}
		}
		if !eligible {
			continue
		}
		available[mailbox.Mailbox] = true
		for _, attr := range mailbox.Attrs {
			for _, role := range specialRoles {
				if strings.EqualFold(string(attr), "\\"+role) {
					discovered[role][mailbox.Mailbox] = true
				}
			}
		}
	}

	result := SpecialFolderResolution{
		Mappings: make(map[string]*string, len(specialRoles)),
		UnavailableRoles: make([]string, 0),
		ConflictingRoles: make([]string, 0),
	}
	explicit := make(map[string]bool)
	byMailbox := make(map[string][]string)
	for _, role := range specialRoles {
		result.Mappings[role] = nil
		name, assigned := overrides[role]
		if !assigned {
			name = configuredSpecialFolder(domain, role)
			if name == nil {
				name = configuredSpecialFolder(global, role)
			}
			assigned = name != nil
		}
		if assigned {
			explicit[role] = true
			if name == nil || !available[*name] {
				continue
			}
		} else {
			candidates := discovered[role]
			if len(candidates) != 1 {
				continue
			}
			for candidate := range candidates {
				name = &candidate
			}
		}
		// Copy the name rather than exposing pointers into configuration
		// or the caller's stored preferences.
		value := *name
		result.Mappings[role] = &value
		byMailbox[value] = append(byMailbox[value], role)
	}

	// Preserve a unique explicit assignment against automatic discovery.
	// Ambiguous assignments at the same level are unavailable rather than
	// choosing a role arbitrarily. All involved roles are reported as
	// conflicts so a proposed user update cannot silently introduce one.
	conflicts := make(map[string]bool)
	for _, roles := range byMailbox {
		if len(roles) < 2 {
			continue
		}
		var explicitCount int
		for _, role := range roles {
			if explicit[role] {
				explicitCount++
			}
		}
		for _, role := range roles {
			conflicts[role] = true
			if explicitCount != 1 || !explicit[role] {
				result.Mappings[role] = nil
			}
		}
	}
	for _, role := range specialRoles {
		if result.Mappings[role] == nil {
			result.UnavailableRoles = append(result.UnavailableRoles, role)
		}
		if conflicts[role] {
			result.ConflictingRoles = append(result.ConflictingRoles, role)
		}
	}
	return result, nil
}

func isSpecialRole(role string) bool {
	for _, known := range specialRoles {
		if role == known {
			return true
		}
	}
	return false
}

func configuredSpecialFolder(folders config.SpecialFolders, role string) *string {
	switch role {
	case "sent":
		return folders.Sent
	case "drafts":
		return folders.Drafts
	case "trash":
		return folders.Trash
	case "junk":
		return folders.Junk
	case "archive":
		return folders.Archive
	default:
		return nil
	}
}

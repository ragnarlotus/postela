package protocol

// SortPreference is the common requested or effective sorting specification.
type SortPreference struct {
	By string `json:"by"`
	Direction string `json:"direction"`
}

type SortCapabilities struct {
	Options []string `json:"options"`
	Default *SortPreference `json:"default"`
}

type MessageListCapabilities struct {
	Threading bool `json:"threading"`
	Sort SortCapabilities `json:"sort"`
}

type MessageSearchCapabilities struct {
	Sort SortCapabilities `json:"sort"`
}

type MessageCapabilities struct {
	Move bool `json:"move"`
	PermanentDelete bool `json:"permanent_delete"`
}

type FolderCapabilities struct {
	Create bool `json:"create"`
	Rename bool `json:"rename"`
	Move bool `json:"move"`
	Delete bool `json:"delete"`
	DeleteNonempty bool `json:"delete_nonempty"`
	DeleteRecursive bool `json:"delete_recursive"`
	DeleteSpecial bool `json:"delete_special"`
}

// SessionCapabilities exposes product features rather than IMAP wire tokens.
type SessionCapabilities struct {
	MessagesList MessageListCapabilities `json:"messages_list"`
	MessagesSearch MessageSearchCapabilities `json:"messages_search"`
	Messages MessageCapabilities `json:"messages"`
	Folders FolderCapabilities `json:"folders"`
}

type SessionCapabilitiesEvent struct {
	Type string `json:"type"`
	Data SessionCapabilities `json:"data"`
}

func (c SessionCapabilities) Event(changed bool) SessionCapabilitiesEvent {
	eventType := "session_capabilities"
	if changed {
		eventType = "session_capabilities_changed"
	}
	return SessionCapabilitiesEvent{Type: eventType, Data: c}
}

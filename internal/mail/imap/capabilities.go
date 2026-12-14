package imap

import (
	"fmt"
	"maps"
	"strings"
	"sync"

	"github.com/kiliant/go-imap/imapclient"
)

// ValidateRequiredCapabilities checks the advertised authenticated capabilities
// independently of subscription setup. Every new login must satisfy RTSN003,
// even when its account already has an operational monitoring connection.
// This function performs no IMAP command and does not close the client.
func ValidateRequiredCapabilities(client *imapclient.Client) error {
	if client == nil || client.State() != imapclient.StateAuthenticated {
		return fmt.Errorf("%w: expected an authenticated unselected connection", ErrMonitoringFailed)
	}
	capabilities := client.Capabilities()
	var missing []string
	for _, name := range []string{"NOTIFY", "CONDSTORE", "ENABLE"} {
		if !capabilities[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		return fmt.Errorf("%w: missing %s", ErrUnsupportedCapabilities, strings.Join(missing, ", "))
	}
	return nil
}

// CapabilityCache represents one account's shared authenticated IMAP
// capability state (RTCA043). Its zero value is empty and usable. The account
// lifecycle owns the cache and discards it when the last valid session ends.
// Cache operations do not perform IMAP commands or emit client events.
type CapabilityCache struct {
	mu sync.RWMutex
	capabilities map[string]bool
}

// Update replaces the previous advertised capability set with a snapshot
// from a successfully authenticated connection. The caller must not supply
// pre-authentication or incomplete capability information. It returns true
// only when the set changes. No caller-owned map is retained.
func (c *CapabilityCache) Update(advertised map[string]bool) bool {
	next := make(map[string]bool, len(advertised))
	for name, present := range advertised {
		if present {
			next[strings.ToUpper(name)] = true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if maps.Equal(c.capabilities, next) {
		return false
	}
	c.capabilities = next
	return true
}

// Snapshot returns an independent copy of the advertised capability set.
func (c *CapabilityCache) Snapshot() map[string]bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make(map[string]bool, len(c.capabilities))
	maps.Copy(result, c.capabilities)
	return result
}

// RemoveUnsupported removes a capability only after the caller has established
// that the server unequivocally rejected its use because it is unavailable.
// Generic command failures do not justify calling this method.
func (c *CapabilityCache) RemoveUnsupported(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	name = strings.ToUpper(name)
	if !c.capabilities[name] {
		return false
	}
	delete(c.capabilities, name)
	return true
}

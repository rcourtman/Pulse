//go:build release

package unifiedresources

import "github.com/rcourtman/pulse-go-rewrite/internal/models"

// Release builds retain the existing per-registry identity rules and never
// read, create or update development guest bindings.
const proxmoxGuestHistorySchema = ""

type proxmoxGuestHistory struct{}

func guestHistoryFor(ResourceStore) *proxmoxGuestHistory               { return nil }
func (*ResourceRegistry) prepareGuestIdentities(models.StateSnapshot)  {}
func (*ResourceRegistry) pinnedGuestIDLocked(*Resource, string) string { return "" }
func (*ResourceRegistry) seedGuestIdentityLocked(*Resource)            {}
func (*ResourceRegistry) recordGuestOccupantLocked(*Resource)          {}
func (*ResourceRegistry) guestAtSlotLocked(kind ResourceType, instance string, vmid int) string {
	return ProxmoxGuestCanonicalID(kind, instance, vmid)
}

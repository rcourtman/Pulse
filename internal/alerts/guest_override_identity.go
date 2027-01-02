package alerts

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type guestOverrideIdentity struct {
	instance string
	node     string
	vmid     int
}

func isCanonicalGuestKeyPart(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.Contains(value, "/")
}

func stableGuestOverrideKey(instance string, vmid int) string {
	return fmt.Sprintf("guest:%s:%d", strings.TrimSpace(instance), vmid)
}

func legacyGuestStableOverrideKey(instance string, vmid int) string {
	return fmt.Sprintf("%s-%d", strings.TrimSpace(instance), vmid)
}

func legacyClusterGuestOverrideKey(instance, node string, vmid int) string {
	return fmt.Sprintf("%s-%s-%d", strings.TrimSpace(instance), strings.TrimSpace(node), vmid)
}

func parseCanonicalGuestKey(guestID string) (guestOverrideIdentity, bool) {
	parts := strings.Split(strings.TrimSpace(guestID), ":")
	if len(parts) != 3 || strings.EqualFold(parts[0], "guest") {
		return guestOverrideIdentity{}, false
	}

	vmid, err := strconv.Atoi(parts[2])
	if err != nil || vmid <= 0 {
		return guestOverrideIdentity{}, false
	}

	instance := strings.TrimSpace(parts[0])
	node := strings.TrimSpace(parts[1])
	if !isCanonicalGuestKeyPart(instance) || !isCanonicalGuestKeyPart(node) {
		return guestOverrideIdentity{}, false
	}
	if instance == "" {
		instance = node
	}
	if instance == "" || node == "" {
		return guestOverrideIdentity{}, false
	}

	return guestOverrideIdentity{
		instance: instance,
		node:     node,
		vmid:     vmid,
	}, true
}

func parseStableGuestOverrideKey(key string) (guestOverrideIdentity, bool) {
	parts := strings.Split(strings.TrimSpace(key), ":")
	if len(parts) != 3 || parts[0] != "guest" {
		return guestOverrideIdentity{}, false
	}

	vmid, err := strconv.Atoi(parts[2])
	if err != nil || vmid <= 0 {
		return guestOverrideIdentity{}, false
	}

	instance := strings.TrimSpace(parts[1])
	if !isCanonicalGuestKeyPart(instance) {
		return guestOverrideIdentity{}, false
	}

	return guestOverrideIdentity{
		instance: instance,
		node:     instance,
		vmid:     vmid,
	}, true
}

func guestOverrideIdentityFromGuestOrID(guest any, guestID string) (guestOverrideIdentity, bool) {
	switch g := guest.(type) {
	case models.VM:
		return guestOverrideIdentityFromParts(g.Instance, g.Node, g.VMID)
	case *models.VM:
		if g == nil {
			return guestOverrideIdentity{}, false
		}
		return guestOverrideIdentityFromParts(g.Instance, g.Node, g.VMID)
	case models.Container:
		return guestOverrideIdentityFromParts(g.Instance, g.Node, g.VMID)
	case *models.Container:
		if g == nil {
			return guestOverrideIdentity{}, false
		}
		return guestOverrideIdentityFromParts(g.Instance, g.Node, g.VMID)
	default:
		if parsed, ok := parseCanonicalGuestKey(guestID); ok {
			return parsed, true
		}
		return parseStableGuestOverrideKey(guestID)
	}
}

func guestOverrideIdentityFromParts(instance, node string, vmid int) (guestOverrideIdentity, bool) {
	instance = strings.TrimSpace(instance)
	node = strings.TrimSpace(node)
	if instance == "" {
		instance = node
	}
	if instance == "" || node == "" || vmid <= 0 {
		return guestOverrideIdentity{}, false
	}
	return guestOverrideIdentity{
		instance: instance,
		node:     node,
		vmid:     vmid,
	}, true
}

func clusteredGuestOverrideKey(ident guestOverrideIdentity) string {
	if ident.instance == "" || ident.node == "" || ident.vmid <= 0 || ident.instance == ident.node {
		return ""
	}
	return stableGuestOverrideKey(ident.instance, ident.vmid)
}

// movedGuestOverrideKey is the key an override of the same guest carries when it
// was saved on the other side of a move to or from the node that shares its
// connection's name. Such a guest looks standalone, so it is keyed by node there
// and by the stable key on every other cluster node.
func movedGuestOverrideKey(ident guestOverrideIdentity) string {
	if ident.instance == ident.node {
		return stableGuestOverrideKey(ident.instance, ident.vmid)
	}
	return fmt.Sprintf("%s:%s:%d", ident.instance, ident.instance, ident.vmid)
}

func guestOverridePrimaryKey(guest any, guestID string) string {
	ident, ok := guestOverrideIdentityFromGuestOrID(guest, guestID)
	if !ok {
		return strings.TrimSpace(guestID)
	}
	if stableKey := clusteredGuestOverrideKey(ident); stableKey != "" {
		return stableKey
	}
	return fmt.Sprintf("%s:%s:%d", ident.instance, ident.node, ident.vmid)
}

func guestDiskOverrideKey(guest any, guestID, diskKey string) string {
	base := guestOverridePrimaryKey(guest, guestID)
	diskKey = sanitizeAlertKey(diskKey)
	if base == "" || diskKey == "" {
		return ""
	}
	return fmt.Sprintf("guest-disk:%s/disk:%s", base, diskKey)
}

func lookupGuestDiskOverride(overrides map[string]ThresholdConfig, guest any, guestID, diskKey string) (ThresholdConfig, bool) {
	ident, hasIdentity := guestOverrideIdentityFromGuestOrID(guest, guestID)
	candidates := make([]string, 0, 6)
	sanitizedDiskKey := sanitizeAlertKey(diskKey)
	addCandidate := func(base string) {
		base = strings.TrimSpace(base)
		if base == "" || sanitizedDiskKey == "" {
			return
		}
		key := fmt.Sprintf("guest-disk:%s/disk:%s", base, sanitizedDiskKey)
		for _, existing := range candidates {
			if existing == key {
				return
			}
		}
		candidates = append(candidates, key)
	}

	if hasIdentity {
		if stableKey := clusteredGuestOverrideKey(ident); stableKey != "" {
			addCandidate(stableKey)
		}
		addCandidate(fmt.Sprintf("%s:%s:%d", ident.instance, ident.node, ident.vmid))
		addCandidate(legacyGuestStableOverrideKey(ident.instance, ident.vmid))
		if ident.instance != ident.node {
			addCandidate(legacyClusterGuestOverrideKey(ident.instance, ident.node, ident.vmid))
		}
	}
	addCandidate(strings.TrimSpace(guestID))
	if hasIdentity {
		addCandidate(movedGuestOverrideKey(ident))
	}

	for _, candidate := range candidates {
		if override, ok := overrides[candidate]; ok {
			return override, true
		}
	}
	return ThresholdConfig{}, false
}

func lookupGuestOverride(overrides map[string]ThresholdConfig, guest any, guestID string) (ThresholdConfig, bool) {
	ident, ok := guestOverrideIdentityFromGuestOrID(guest, guestID)
	if ok {
		if stableKey := clusteredGuestOverrideKey(ident); stableKey != "" {
			if override, exists := overrides[stableKey]; exists {
				return override, true
			}
		}
	}

	guestID = strings.TrimSpace(guestID)
	if guestID != "" {
		if override, exists := overrides[guestID]; exists {
			return override, true
		}
	}

	if !ok {
		return ThresholdConfig{}, false
	}

	legacyStableKey := legacyGuestStableOverrideKey(ident.instance, ident.vmid)
	if override, exists := overrides[legacyStableKey]; exists {
		return override, true
	}

	if ident.instance == ident.node {
		override, exists := overrides[movedGuestOverrideKey(ident)]
		return override, exists
	}

	legacyClusterKey := legacyClusterGuestOverrideKey(ident.instance, ident.node, ident.vmid)
	if override, exists := overrides[legacyClusterKey]; exists {
		return override, true
	}

	for key, override := range overrides {
		parsed, ok := parseCanonicalGuestKey(key)
		if !ok {
			continue
		}
		if parsed.instance == ident.instance && parsed.vmid == ident.vmid {
			return override, true
		}
	}

	return ThresholdConfig{}, false
}

func isGuestThresholdResourceType(typeKey string) bool {
	switch strings.ToLower(strings.TrimSpace(typeKey)) {
	case "vm", "system-container":
		return true
	default:
		return false
	}
}

package alerts

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// CoverageExcludedResourceIDs returns the set of canonical resource IDs marked
// intentionally excluded from Recovery Coverage via
// AlertConfig.Overrides[id].Backup.ExcludeFromCoverage.
//
// Direct canonical resource ID keys match themselves. Proxmox guest override
// keys ("guest:<instance>:<vmid>" or "<instance>:<node>:<vmid>") also map to
// their instance-scoped canonical Proxmox VM and container resource IDs so
// identical VMIDs on different clusters never collide.
func CoverageExcludedResourceIDs(cfg AlertConfig) map[string]struct{} {
	if len(cfg.Overrides) == 0 {
		return nil
	}
	var excluded map[string]struct{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if excluded == nil {
			excluded = make(map[string]struct{})
		}
		excluded[id] = struct{}{}
	}
	for rawKey, override := range cfg.Overrides {
		if override.Backup == nil || !override.Backup.ExcludeFromCoverage {
			continue
		}
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		add(key)
		if ident, ok := parseCanonicalGuestKey(key); ok {
			add(unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, ident.instance, ident.vmid))
			add(unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, ident.instance, ident.vmid))
		} else if ident, ok := parseStableGuestOverrideKey(key); ok {
			add(unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, ident.instance, ident.vmid))
			add(unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, ident.instance, ident.vmid))
		}
	}
	return excluded
}

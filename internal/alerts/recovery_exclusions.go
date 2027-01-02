package alerts

import (
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// maxCoverageFreshnessHours matches the longest limit the editor accepts.
const maxCoverageFreshnessHours = 10000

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
		for _, id := range coverageResourceIDsForOverrideKey(key) {
			add(id)
		}
	}
	return excluded
}

// CoverageFreshnessWindows returns, by canonical resource ID, how old the
// newest backup may be for workloads that carry their own backup hours. It is
// the same Stale Hours that Workloads uses: an hour the override leaves unset
// falls back to the global default, and Stale Hours is never below Fresh Hours.
//
// A workload whose Stale Hours equals the global default has no limit of its
// own and keeps the default Coverage window. Older configs hold frozen copies
// of the global hours, which must not shorten that window.
func CoverageFreshnessWindows(cfg AlertConfig) map[string]time.Duration {
	defaults := cfg.BackupDefaults
	defaults.StaleHours = max(defaults.StaleHours, defaults.FreshHours)

	keys := make([]string, 0, len(cfg.Overrides))
	for key, override := range cfg.Overrides {
		if override.Backup != nil && (override.Backup.FreshHours > 0 || override.Backup.StaleHours > 0) {
			keys = append(keys, key)
		}
	}
	// A guest can still have an override under an older per-node key. Apply the
	// guest: keys last, so the current key wins as it does on Workloads.
	sort.Slice(keys, func(i, j int) bool {
		_, iStable := parseStableGuestOverrideKey(strings.TrimSpace(keys[i]))
		_, jStable := parseStableGuestOverrideKey(strings.TrimSpace(keys[j]))
		if iStable != jStable {
			return jStable
		}
		return keys[i] < keys[j]
	})

	windows := make(map[string]time.Duration, len(keys))
	for _, key := range keys {
		merged := mergeBackupOverride(defaults, *cfg.Overrides[key].Backup)
		hours := min(max(merged.StaleHours, merged.FreshHours), maxCoverageFreshnessHours)
		for _, id := range coverageResourceIDsForOverrideKey(strings.TrimSpace(key)) {
			if hours == defaults.StaleHours {
				delete(windows, id)
				continue
			}
			windows[id] = time.Duration(hours) * time.Hour
		}
	}
	return windows
}

func coverageResourceIDsForOverrideKey(key string) []string {
	if key == "" {
		return nil
	}
	ident, ok := parseCanonicalGuestKey(key)
	if !ok {
		ident, ok = parseStableGuestOverrideKey(key)
	}
	if !ok {
		return []string{key}
	}
	return []string{
		key,
		unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeVM, ident.instance, ident.vmid),
		unifiedresources.ProxmoxGuestCanonicalID(unifiedresources.ResourceTypeSystemContainer, ident.instance, ident.vmid),
	}
}

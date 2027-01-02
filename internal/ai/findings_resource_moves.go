package ai

import (
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// supersededResourceIDs maps every ID a current resource used to have to the
// ID it has now: the eras the registry records, and the source ID earlier
// releases filed findings under ("instance:node:vmid" for a Proxmox guest).
// An ID claimed by two resources, or still in use, is left out.
func supersededResourceIDs(resources []unifiedresources.Resource) map[string]string {
	current := make(map[string]bool, len(resources))
	for _, resource := range resources {
		current[strings.TrimSpace(resource.ID)] = true
	}
	moves := make(map[string]string)
	ambiguous := make(map[string]bool)
	add := func(oldID, newID string) {
		oldID = strings.TrimSpace(oldID)
		if oldID == "" || newID == "" || current[oldID] || ambiguous[oldID] {
			return
		}
		if existing, ok := moves[oldID]; ok && existing != newID {
			delete(moves, oldID)
			ambiguous[oldID] = true
			return
		}
		moves[oldID] = newID
	}
	for _, resource := range resources {
		id := strings.TrimSpace(resource.ID)
		for _, oldID := range resource.SupersededCanonicalIDs {
			add(oldID, id)
		}
		if resource.Canonical != nil {
			for _, oldID := range resource.Canonical.SupersededIDs {
				add(oldID, id)
			}
		}
		if resource.Proxmox == nil {
			continue
		}
		add(resource.Proxmox.SourceID, id)
		switch unifiedresources.CanonicalResourceType(resource.Type) {
		case unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer:
			if p := resource.Proxmox; p.Instance != "" && p.NodeName != "" && p.VMID > 0 {
				add(p.Instance+":"+p.NodeName+":"+strconv.Itoa(p.VMID), id)
			}
		}
	}
	return moves
}

// adoptResourceIDs moves findings and suppression rules filed under a
// resource's earlier ID to its current one. A finding keeps its own ID, so
// everything that refers to it still does. Without this, an upgrade that
// changes how resource IDs are made brings back every dismissed, snoozed and
// suppressed finding as a new one.
func (s *FindingsStore) adoptResourceIDs(moves map[string]string) int {
	if s == nil || len(moves) == 0 {
		return 0
	}
	s.mu.Lock()
	moved := 0
	for id, finding := range s.findings {
		if newID, ok := moves[finding.ResourceID]; ok {
			finding.ResourceID = newID
			appendFindingResourceIndexUnique(s.byResource, newID, id)
			moved++
		}
	}
	// The index can also list findings that other reports were folded into, so
	// move whole entries rather than only the findings changed above.
	for oldID, newID := range moves {
		for _, id := range s.byResource[oldID] {
			appendFindingResourceIndexUnique(s.byResource, newID, id)
		}
		delete(s.byResource, oldID)
	}
	for _, rule := range s.suppressionRules {
		if newID, ok := moves[rule.ResourceID]; ok {
			rule.ResourceID = newID
			moved++
		}
	}
	s.mu.Unlock()
	if moved > 0 {
		s.scheduleSave()
		log.Info().Int("count", moved).Msg("AI Patrol: Moved findings and suppression rules to current resource IDs")
	}
	return moved
}

// continuedFindingID returns the ID of the finding already filed for this
// issue. It differs from id only for a finding made under an earlier resource
// ID; a finding stored under id itself always wins.
func (s *FindingsStore) continuedFindingID(id, resourceID string, category FindingCategory, key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, exists := s.findings[id]; exists {
		return id
	}
	var match *Finding
	for _, finding := range s.findings {
		if finding.ResourceID != resourceID || finding.Category != category || normalizeFindingKey(finding.Key) != key {
			continue
		}
		if match == nil || finding.LastSeenAt.After(match.LastSeenAt) ||
			(finding.LastSeenAt.Equal(match.LastSeenAt) && finding.ID < match.ID) {
			match = finding
		}
	}
	if match == nil {
		return id
	}
	return match.ID
}

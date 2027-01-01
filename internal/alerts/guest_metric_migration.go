package alerts

import (
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rs/zerolog/log"
)

// Guest alerts are keyed by node-scoped resource IDs ("instance:node:vmid"),
// so a guest that moves between cluster nodes changes identity while remaining
// the same guest. The helpers in this file re-home active alerts of any kind
// (metric thresholds and lifecycle kinds such as powered-state) onto the
// guest's current node identity so they keep updating and can resolve.

type guestAlertIdentity struct {
	instance       string
	node           string
	vmid           int
	resourceSuffix string
}

func isGuestAlertResourceType(resourceType string) bool {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "guest", "vm", "container", "system-container":
		return true
	default:
		return false
	}
}

func parseGuestAlertIdentity(resourceID string) (guestAlertIdentity, bool) {
	resourceID = strings.TrimSpace(resourceID)
	if resourceID == "" {
		return guestAlertIdentity{}, false
	}

	// Only the last two separators divide the node and VMID. The instance
	// may itself contain colons. Keep views into the ID instead of splitting
	// and rebuilding it for every candidate in an active-alert scan.
	lastSeparator := strings.LastIndexByte(resourceID, ':')
	if lastSeparator < 0 {
		return guestAlertIdentity{}, false
	}
	parent := resourceID[:lastSeparator]
	nodeSeparator := strings.LastIndexByte(parent, ':')
	if nodeSeparator < 0 {
		return guestAlertIdentity{}, false
	}

	last := strings.TrimSpace(resourceID[lastSeparator+1:])
	digitCount := 0
	for digitCount < len(last) && last[digitCount] >= '0' && last[digitCount] <= '9' {
		digitCount++
	}
	if digitCount == 0 {
		return guestAlertIdentity{}, false
	}

	vmid, err := strconv.Atoi(last[:digitCount])
	if err != nil || vmid <= 0 {
		return guestAlertIdentity{}, false
	}

	suffix := last[digitCount:]
	if suffix != "" && !strings.HasPrefix(suffix, "-") {
		return guestAlertIdentity{}, false
	}

	instance := strings.TrimSpace(parent[:nodeSeparator])
	node := strings.TrimSpace(parent[nodeSeparator+1:])
	if instance == "" {
		instance = node
	}
	if instance == "" || node == "" {
		return guestAlertIdentity{}, false
	}

	return guestAlertIdentity{
		instance:       instance,
		node:           node,
		vmid:           vmid,
		resourceSuffix: suffix,
	}, true
}

func sameStableGuestAlertIdentity(left, right guestAlertIdentity) bool {
	return left.instance == right.instance &&
		left.vmid == right.vmid &&
		left.resourceSuffix == right.resourceSuffix
}

// guestAlertBelongsToGuest reports whether resourceID identifies the same
// guest as guestID (same instance and vmid) regardless of the node segment,
// including per-disk sub-resources of that guest.
func guestAlertBelongsToGuest(resourceID, guestID string) bool {
	alertIdentity, ok := parseGuestAlertIdentity(resourceID)
	if !ok {
		return false
	}
	guestIdentity, ok := parseGuestAlertIdentity(guestID)
	if !ok || guestIdentity.resourceSuffix != "" {
		return false
	}
	return alertIdentity.instance == guestIdentity.instance && alertIdentity.vmid == guestIdentity.vmid
}

// guestDiskAlertBelongsToGuest is guestAlertBelongsToGuest restricted to
// per-disk sub-resources ("<guestID>-disk-<key>").
func guestDiskAlertBelongsToGuest(resourceID, guestID string) bool {
	identity, ok := parseGuestAlertIdentity(resourceID)
	if !ok || !strings.HasPrefix(identity.resourceSuffix, "-disk-") {
		return false
	}
	guestIdentity, ok := parseGuestAlertIdentity(guestID)
	return ok && guestIdentity.resourceSuffix == "" &&
		identity.instance == guestIdentity.instance && identity.vmid == guestIdentity.vmid
}

// guestSpecIDMatchesAcrossNodes reports whether an existing alert's canonical
// spec is the same logical spec as specID once the node-scoped resource ID is
// swapped out. Metric spec IDs are node-independent ("metric-threshold:cpu");
// lifecycle spec IDs embed the node-scoped resource ID
// ("<resourceID>-powered-state").
func guestSpecIDMatchesAcrossNodes(existingSpecID, existingResourceID, specID, resourceID string) bool {
	if specID == "" || existingSpecID == "" {
		return false
	}
	if existingSpecID == specID {
		return true
	}
	suffix, ok := strings.CutPrefix(specID, resourceID)
	if !ok || suffix == "" || existingResourceID == "" {
		return false
	}
	existingSuffix, ok := strings.CutPrefix(existingSpecID, existingResourceID)
	if !ok {
		return false
	}
	if existingSuffix == suffix {
		return true
	}
	name, ok := guestSnapshotNameFromSpecSuffix(suffix, resourceID)
	existingName, existingOK := guestSnapshotNameFromSpecSuffix(existingSuffix, existingResourceID)
	return ok && existingOK && existingName == name
}

// guestSnapshotNameFromSpecSuffix returns the snapshot name in the part of a
// snapshot spec ID after the resource ID,
// "/snapshot:<instance>-<node>-<vmid>-<name>", which names the node again.
func guestSnapshotNameFromSpecSuffix(suffix, resourceID string) (string, bool) {
	snapshotID, ok := strings.CutPrefix(suffix, "/snapshot:")
	if !ok {
		return "", false
	}
	guest, ok := parseGuestAlertIdentity(resourceID)
	if !ok {
		return "", false
	}
	return strings.CutPrefix(snapshotID, guest.instance+"-"+guest.node+"-"+strconv.Itoa(guest.vmid)+"-")
}

// Capture only immutable diagnostic fields during the move. The active and
// historical occurrence, tracking state, and event recording still move under
// the manager lock; writing diagnostic logs does not require that lock.
type guestAlertMigrationDiagnostic struct {
	oldTrackingKey, newTrackingKey string
	resourceID, specID             string
	matchCount                     int
	eventLogs                      notificationPolicyDiagnostics
}

func (d guestAlertMigrationDiagnostic) emit() {
	d.eventLogs.emit()
	if d.matchCount == 0 {
		return
	}
	if d.matchCount > 1 {
		log.Warn().
			Str("resourceID", d.resourceID).
			Str("specID", d.specID).
			Int("matches", d.matchCount).
			Msg("Multiple guest alerts matched node-move identity; migrated the most recently seen alert")
	}

	log.Info().
		Str("oldTrackingKey", d.oldTrackingKey).
		Str("newTrackingKey", d.newTrackingKey).
		Str("resourceID", d.resourceID).
		Str("specID", d.specID).
		Msg("Migrated guest alert to current node identity")

}

// hasMigratedGuestAlertNoLock reports whether an active alert for the same
// stable guest identity already exists on another node. It is read-only and
// safe under m.mu.RLock().
func (m *Manager) hasMigratedGuestAlertNoLock(storageKey, specID, resourceID, resourceType string) bool {
	if !isGuestAlertResourceType(resourceType) {
		return false
	}
	currentIdentity, ok := parseGuestAlertIdentity(resourceID)
	if !ok {
		return false
	}
	for existingStorageKey, alert := range m.activeAlerts {
		if existingStorageKey == storageKey || alert == nil {
			continue
		}
		existingResourceID := alert.ResourceID
		if inferred := inferCanonicalResourceIDFromLegacyAlert(alert); inferred != "" {
			existingResourceID = inferred
		}
		existingSpecID := alert.CanonicalSpecID
		if existingSpecID == "" && alert.Metadata != nil {
			if raw, ok := alert.Metadata["canonicalSpecID"].(string); ok {
				existingSpecID = raw
			}
		}
		if existingSpecID == "" {
			existingSpecID = inferCanonicalSpecIDFromLegacyAlert(alert)
		}
		if !guestSpecIDMatchesAcrossNodes(existingSpecID, existingResourceID, specID, resourceID) {
			continue
		}
		existingIdentity, ok := parseGuestAlertIdentity(existingResourceID)
		if ok && sameStableGuestAlertIdentity(existingIdentity, currentIdentity) {
			return true
		}
	}
	return false
}

func (m *Manager) migrateGuestAlertNoLock(storageKey, specID, kind, resourceID, resourceName, node, instance, resourceType string, diagnostic *guestAlertMigrationDiagnostic) *Alert {
	if !isGuestAlertResourceType(resourceType) {
		return nil
	}

	currentIdentity, ok := parseGuestAlertIdentity(resourceID)
	if !ok {
		return nil
	}

	normalizedInstance := strings.TrimSpace(instance)
	if normalizedInstance == "" {
		normalizedInstance = currentIdentity.instance
	}
	normalizedNode := strings.TrimSpace(node)
	if normalizedNode == "" {
		normalizedNode = currentIdentity.node
	}

	var matchedStorageKey string
	var matchedAlert *Alert
	matchCount := 0

	for existingStorageKey, alert := range m.activeAlerts {
		if existingStorageKey == storageKey || alert == nil {
			continue
		}

		backfillCanonicalIdentity(alert)
		if !guestSpecIDMatchesAcrossNodes(alert.CanonicalSpecID, alert.ResourceID, specID, resourceID) {
			continue
		}

		existingIdentity, ok := parseGuestAlertIdentity(alert.ResourceID)
		if !ok || !sameStableGuestAlertIdentity(existingIdentity, currentIdentity) {
			continue
		}

		matchCount++
		if matchedAlert == nil || alert.LastSeen.After(matchedAlert.LastSeen) {
			matchedStorageKey = existingStorageKey
			matchedAlert = alert
		}
	}

	if matchedAlert == nil {
		return nil
	}

	oldTrackingKey := canonicalTrackingKeyOrFallback(matchedAlert, matchedStorageKey)
	previous := matchedAlert.Clone()
	m.mirrorForgetAlertNoLock(previous)
	delete(m.activeAlerts, matchedStorageKey)
	m.unregisterActiveAlertAliasNoLock(matchedStorageKey, matchedAlert)
	m.removeActiveRecoveryAlert(matchedAlert, matchedStorageKey)

	if matchedAlert.DeliveryID == "" {
		matchedAlert.DeliveryID = effectiveAlertID(previous, matchedStorageKey)
	}
	matchedAlert.ID = storageKey
	matchedAlert.ResourceID = resourceID
	matchedAlert.ResourceName = resourceName
	matchedAlert.Node = normalizedNode
	matchedAlert.Instance = normalizedInstance
	if dn := m.resolveNodeDisplayName(normalizedInstance, normalizedNode); dn != "" {
		matchedAlert.NodeDisplayName = dn
	} else {
		matchedAlert.NodeDisplayName = ""
	}
	applyCanonicalIdentity(matchedAlert, specID, kind)

	if !m.setActiveAlertNoLock(storageKey, matchedAlert) {
		m.recordAlertEventWithDiagnostics(eventlog.TypeActiveRetired, previous, previous.ID, "identity-move-suppressed", "Previous active identity retired by suppressed guest migration.", nil, &diagnostic.eventLogs)
		return nil
	}
	m.moveAlertTrackingStateNoLock(oldTrackingKey, storageKey, matchedAlert)
	m.recordAlertEventWithDiagnostics(eventlog.TypeActiveMoved, matchedAlert, storageKey, "guest-node-migration", "Active alert identity moved with its guest; occurrence preserved.", map[string]string{"previousAlertId": effectiveAlertID(previous, matchedStorageKey)}, &diagnostic.eventLogs)

	diagnostic.oldTrackingKey = oldTrackingKey
	diagnostic.newTrackingKey = storageKey
	diagnostic.resourceID = resourceID
	diagnostic.specID = specID
	diagnostic.matchCount = matchCount

	return matchedAlert
}

// rehomeStrandedGuestAlert re-homes a guest alert left under an old node-scoped
// identity onto storageKey so that an immediately following clear/resolve by
// the current identity can find it. No-op when storageKey is already active or
// no stranded alert matches. The caller emits the diagnostic after the clear.
func (m *Manager) rehomeStrandedGuestAlert(storageKey, specID, kind, resourceID, resourceName, node, instance, resourceType string) guestAlertMigrationDiagnostic {
	var diagnostic guestAlertMigrationDiagnostic
	if storageKey == "" {
		return diagnostic
	}
	m.mu.Lock()
	var migrated *Alert
	if _, exists := m.getActiveAlertNoLock(storageKey); !exists {
		migrated = m.migrateGuestAlertNoLock(storageKey, specID, kind, resourceID, resourceName, node, instance, resourceType, &diagnostic)
	}
	m.mu.Unlock()
	if migrated != nil {
		m.saveActiveAlertsAsync("guest alert node move")
	}
	return diagnostic
}

func (m *Manager) moveAlertTrackingStateNoLock(oldTrackingKey, newTrackingKey string, alert *Alert) {
	if oldTrackingKey == "" || newTrackingKey == "" || oldTrackingKey == newTrackingKey {
		return
	}

	// Pending sustained-for runs are core-owned and keyed by resource ID;
	// a node move restarts an in-flight pending run (firing continuity is
	// preserved through alert adoption). Deliberate simplification.

	if waiting, ok := m.firingWaits[oldTrackingKey]; ok {
		delete(m.firingWaits, oldTrackingKey)
		m.firingWaits[newTrackingKey] = waiting
	}

	if recent, exists := m.recentAlerts[oldTrackingKey]; exists {
		delete(m.recentAlerts, oldTrackingKey)
		if alert != nil {
			m.recentAlerts[newTrackingKey] = alert
		} else {
			m.recentAlerts[newTrackingKey] = recent
		}
	} else if alert != nil {
		m.recentAlerts[newTrackingKey] = alert
	}

	if until, exists := m.suppressedUntil[oldTrackingKey]; exists {
		delete(m.suppressedUntil, oldTrackingKey)
		m.suppressedUntil[newTrackingKey] = until
	}

	if rateLimit, exists := m.alertRateLimit[oldTrackingKey]; exists {
		delete(m.alertRateLimit, oldTrackingKey)
		m.alertRateLimit[newTrackingKey] = rateLimit
	}

	if record, exists := m.ackStateByCanonical[oldTrackingKey]; exists {
		delete(m.ackStateByCanonical, oldTrackingKey)
		m.ackStateByCanonical[newTrackingKey] = record
	}

	if record, exists := m.ackState[oldTrackingKey]; exists {
		delete(m.ackState, oldTrackingKey)
		m.ackState[newTrackingKey] = record
	}

	if flapping, exists := m.flappingHistory[oldTrackingKey]; exists {
		delete(m.flappingHistory, oldTrackingKey)
		m.flappingHistory[newTrackingKey] = flapping
	}

	if active, exists := m.flappingActive[oldTrackingKey]; exists {
		delete(m.flappingActive, oldTrackingKey)
		m.flappingActive[newTrackingKey] = active
	}

	if alert != nil {
		m.historyManager.MigrateActiveAlert(oldTrackingKey, *alert)
	}
}

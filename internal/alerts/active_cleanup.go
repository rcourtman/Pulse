package alerts

import (
	"fmt"
	"strings"
	"time"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// cleanupDiagnostic contains only scalar values captured with the cleanup mutation.
type cleanupDiagnostic struct {
	level   zerolog.Level
	idField string
	id      string
	message string
	age     time.Duration
	atField string
	at      time.Time
}

// Cleanup removes old acknowledged alerts and cleans up tracking maps.
func (m *Manager) Cleanup(maxAge time.Duration) {
	autoAcked, retired, diagnostics, eventLogs := m.cleanupActiveAlerts(maxAge)
	if len(autoAcked) > 0 || retired {
		m.saveActiveAlertsAsync("alert cleanup")
	}
	for _, alert := range autoAcked {
		m.safeCallAcknowledgedCallback(alert, "system-auto")
	}
	eventLogs.emit()
	for _, diagnostic := range diagnostics {
		event := log.WithLevel(diagnostic.level).Str(diagnostic.idField, diagnostic.id)
		if diagnostic.level == zerolog.InfoLevel {
			event.Dur("age", diagnostic.age)
		}
		if diagnostic.atField != "" {
			event.Time(diagnostic.atField, diagnostic.at)
		}
		event.Msg(diagnostic.message)
	}
}

func (m *Manager) cleanupActiveAlerts(maxAge time.Duration) ([]*Alert, bool, []cleanupDiagnostic, notificationPolicyDiagnostics) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// A slow diagnostic sink must not hold up alert reads or evaluation.
	// Preserve diagnostic fields without keeping pointers to live alert state.
	var diagnostics []cleanupDiagnostic
	var eventLogs notificationPolicyDiagnostics
	info := logging.IsLevelEnabled(zerolog.InfoLevel)
	debug := logging.IsLevelEnabled(zerolog.DebugLevel)
	recordInfo := func(id, message string, age time.Duration) {
		if info {
			diagnostics = append(diagnostics, cleanupDiagnostic{
				level: zerolog.InfoLevel, idField: "alertID", id: id, message: message, age: age,
			})
		}
	}
	recordDebug := func(idField, id, message, atField string, at time.Time) {
		if debug {
			diagnostics = append(diagnostics, cleanupDiagnostic{
				level: zerolog.DebugLevel, idField: idField, id: id, message: message, atField: atField, at: at,
			})
		}
	}

	now := m.policyNow()
	var autoAcked []*Alert
	retired := false

	lastSeenTooOld := func(alert *Alert, cutoff time.Duration) bool {
		if alert == nil {
			return true
		}
		lastSeen := alert.lastObservedAt()
		if lastSeen.IsZero() {
			lastSeen = alert.StartTime
		}
		return now.Sub(lastSeen) > cutoff
	}

	if m.config.AutoAcknowledgeAfterHours > 0 {
		autoAckThreshold := time.Duration(m.config.AutoAcknowledgeAfterHours) * time.Hour
		for id, alert := range m.activeAlerts {
			if !alert.Acknowledged && now.Sub(alert.StartTime) > autoAckThreshold {
				recordInfo(id, "Auto-acknowledging old alert", now.Sub(alert.StartTime))
				alert.Acknowledged = true
				ackTime := now
				alert.AckTime = &ackTime
				alert.AckUser = "system-auto"
				// Preserve the same recurrence retention and reducer state as a
				// manual acknowledgement, not just the active alert's display.
				m.setAckRecordNoLock(alert, id, ackRecord{
					acknowledged: true,
					user:         "system-auto",
					time:         ackTime,
				})
				m.mirrorAcknowledgeNoLock(alert, "system-auto", ackTime)
				autoAcked = append(autoAcked, alert.Clone())
			}
		}
	}

	if m.config.MaxAcknowledgedAgeDays > 0 {
		acknowledgedTTL := time.Duration(m.config.MaxAcknowledgedAgeDays) * 24 * time.Hour
		for id, alert := range m.activeAlerts {
			if alert.Acknowledged && alert.AckTime != nil &&
				now.Sub(*alert.AckTime) > acknowledgedTTL &&
				lastSeenTooOld(alert, acknowledgedTTL) {
				recordInfo(id, "Cleaning up old acknowledged alert (TTL)", now.Sub(*alert.AckTime))
				m.retireActiveAlertNoLock(id, "acknowledged-retention", &eventLogs)
				retired = true
			}
		}
	}

	if m.config.MaxAlertAgeDays > 0 {
		alertTTL := time.Duration(m.config.MaxAlertAgeDays) * 24 * time.Hour
		for id, alert := range m.activeAlerts {
			// Retention is housekeeping for inactive alerts, not recovery
			// evidence. As with acknowledged alerts, keep a condition still
			// observed; deleting it would re-fire on the next failing poll.
			if !alert.Acknowledged && now.Sub(alert.StartTime) > alertTTL &&
				lastSeenTooOld(alert, alertTTL) {
				recordInfo(id, "Cleaning up old unacknowledged alert (TTL)", now.Sub(alert.StartTime))
				m.retireActiveAlertNoLock(id, "inactive-retention", &eventLogs)
				retired = true
			}
		}
	}

	for id, alert := range m.activeAlerts {
		if alert.Acknowledged && alert.AckTime != nil &&
			now.Sub(*alert.AckTime) > maxAge &&
			lastSeenTooOld(alert, maxAge) {
			m.retireActiveAlertNoLock(id, "acknowledged-retention", &eventLogs)
			retired = true
		}
	}

	m.pruneAckStateMapsNoLock(now, 1*time.Hour)
	m.pruneRecentAlertsNoLock(now, false)
	m.expireSuppressionsNoLock(now)
	m.pruneAlertRateLimitNoLock(now, 1*time.Hour)

	m.resolvedMutex.Lock()
	m.pruneRecentlyResolvedUnlocked(now)
	m.resolvedMutex.Unlock()

	// Pending confirmation/delay runs whose resource stopped being observed
	// mid-run would otherwise linger in the core forever.
	m.core.PruneStalePending(now.Add(-10 * time.Minute))

	m.pruneFlappingHistoryNoLock(now, 0, func(alertID string) {
		recordDebug("alertID", alertID, "Cleaned up flapping history for inactive alert", "", time.Time{})
	})

	staleTrackerAge := 24 * time.Hour
	m.pruneStaleTrackersNoLock(now, staleTrackerAge, func(resourceID string) {
		recordDebug("resourceID", resourceID, "Cleaned up stale Docker restart tracking entry", "", time.Time{})
	}, func(resourceID string) {
		recordDebug("resourceID", resourceID, "Cleaned up stale SMART counter snapshot", "", time.Time{})
	})

	for pmgID, tracker := range m.pmgAnomalyTrackers {
		if tracker != nil && !tracker.LastSampleTime.IsZero() && now.Sub(tracker.LastSampleTime) > staleTrackerAge {
			delete(m.pmgAnomalyTrackers, pmgID)
			recordDebug("pmgID", pmgID, "Cleaned up stale PMG anomaly tracker", "lastSampleTime", tracker.LastSampleTime)
		}
	}

	staleHistoryAge := 7 * 24 * time.Hour
	for pmgID, snapshots := range m.pmgQuarantineHistory {
		if len(snapshots) == 0 {
			delete(m.pmgQuarantineHistory, pmgID)
			recordDebug("pmgID", pmgID, "Cleaned up empty PMG quarantine history", "", time.Time{})
			continue
		}
		if last := snapshots[len(snapshots)-1]; now.Sub(last.Timestamp) > staleHistoryAge {
			delete(m.pmgQuarantineHistory, pmgID)
			recordDebug("pmgID", pmgID, "Cleaned up stale PMG quarantine history", "lastSnapshot", last.Timestamp)
		}
	}

	return autoAcked, retired, diagnostics, eventLogs
}

func (m *Manager) expireSuppressionsNoLock(now time.Time) int {
	cleaned := 0
	for id := range m.suppressedUntil {
		if m.expireSuppressionNoLock(id, now) {
			cleaned++
		}
	}
	return cleaned
}

func (m *Manager) pruneRecentAlertsNoLock(now time.Time, byLastSeen bool) int {
	window := time.Duration(m.config.SuppressionWindow) * time.Minute
	if window <= 0 {
		window = 5 * time.Minute
	}
	cleaned := 0
	for id, alert := range m.recentAlerts {
		ref := alert.StartTime
		if byLastSeen {
			ref = alert.LastSeen
		}
		if now.Sub(ref) > window {
			delete(m.recentAlerts, id)
			cleaned++
		}
	}
	return cleaned
}

func (m *Manager) pruneStaleTrackersNoLock(now time.Time, maxAge time.Duration, onDocker, onSMART func(string)) int {
	cleaned := 0
	for resourceID, record := range m.dockerRestartTracking {
		if record != nil && now.Sub(record.lastChecked) > maxAge {
			delete(m.dockerRestartTracking, resourceID)
			cleaned++
			if onDocker != nil {
				onDocker(resourceID)
			}
		}
	}
	for resourceID, snapshot := range m.smartCounterSnapshots {
		if snapshot.LastObserved.IsZero() || now.Sub(snapshot.LastObserved) > maxAge {
			delete(m.smartCounterSnapshots, resourceID)
			cleaned++
			if onSMART != nil {
				onSMART(resourceID)
			}
		}
	}
	return cleaned
}

func (m *Manager) pruneAckStateMapsNoLock(now time.Time, maxIdle time.Duration) int {
	cleaned := 0
	prune := func(records map[string]ackRecord, isActive func(string) bool) {
		for key, record := range records {
			if isActive(key) {
				continue
			}
			checkTime := record.inactiveAt
			if checkTime.IsZero() {
				checkTime = record.time
			}
			if now.Sub(checkTime) > maxIdle {
				delete(records, key)
				cleaned++
			}
		}
	}
	prune(m.ackState, m.hasActiveAlertNoLock)
	prune(m.ackStateByCanonical, m.hasActiveAlertTrackingKeyNoLock)
	return cleaned
}

func (m *Manager) pruneAlertRateLimitNoLock(now time.Time, window time.Duration) int {
	cutoff := now.Add(-window)
	cleaned := 0
	for alertID, times := range m.alertRateLimit {
		var recent []time.Time
		for _, t := range times {
			if t.After(cutoff) {
				recent = append(recent, t)
			}
		}
		if len(recent) == 0 {
			delete(m.alertRateLimit, alertID)
			cleaned++
		} else if len(recent) < len(times) {
			m.alertRateLimit[alertID] = recent
		}
	}
	return cleaned
}

func (m *Manager) pruneFlappingHistoryNoLock(now time.Time, maxIdle time.Duration, onDelete func(string)) int {
	if window := time.Duration(m.config.FlappingWindowSeconds) * time.Second; window > maxIdle {
		maxIdle = window
	}
	cleaned := 0
	for alertID, history := range m.flappingHistory {
		if m.hasActiveAlertTrackingKeyNoLock(alertID) {
			continue
		}
		if suppressUntil, suppressed := m.suppressedUntil[alertID]; suppressed && !now.After(suppressUntil.Add(time.Hour)) {
			continue
		}
		if len(history) > 0 && now.Sub(history[len(history)-1]) <= maxIdle {
			continue
		}
		delete(m.flappingHistory, alertID)
		delete(m.flappingActive, alertID)
		cleaned++
		if onDelete != nil {
			onDelete(alertID)
		}
	}
	return cleaned
}

func alertMetadataResourceType(alert *Alert) string {
	if alert == nil || alert.Metadata == nil {
		return ""
	}
	if value, ok := alert.Metadata["resourceType"].(string); ok {
		return strings.ToLower(strings.TrimSpace(value))
	}
	return ""
}

func shouldPreserveAlertOutsideNodeCleanup(alertID string, alert *Alert) bool {
	if alert == nil || isIndependentResourceAlert(alert) {
		return true
	}
	if strings.HasPrefix(alertID, "docker-") || strings.HasPrefix(alert.ResourceID, "docker:") {
		return true
	}
	if strings.HasPrefix(alertID, "pbs-") || alert.Type == "pbs-offline" {
		return true
	}
	if strings.HasPrefix(alert.ResourceID, "agent:") {
		return true
	}
	if alert.CanonicalKind == string(alertspecs.AlertSpecKindProviderIncident) {
		return true
	}
	// Kubernetes, TrueNAS and vSphere metric alerts carry a display label such
	// as "TrueNAS Disk" or "Kubernetes Pod" in resourceType, which the platform
	// words below never matched, and a cluster or host in Node rather than a
	// Proxmox node. Every Proxmox poll used to delete them silently, and the
	// next evaluation raised them again as new alerts.
	if metadataStringValue(alert.Metadata, alertPlatformTypeKey) != "" ||
		isUnifiedModernPlatformAlertType(alertconfig.CanonicalAlertResourceType(alertMetadataResourceType(alert))) {
		return true
	}

	switch alertMetadataResourceType(alert) {
	case string(unifiedresources.ResourceTypeAgent),
		string(unifiedresources.ResourceTypeAppContainer),
		string(unifiedresources.ResourceTypeDockerService),
		string(unifiedresources.ResourceTypeK8sCluster),
		string(unifiedresources.ResourceTypeK8sNode),
		string(unifiedresources.ResourceTypePod),
		string(unifiedresources.ResourceTypeK8sDeployment),
		string(unifiedresources.ResourceTypeStorage),
		string(unifiedresources.ResourceTypePBS),
		string(unifiedresources.ResourceTypePMG),
		string(unifiedresources.ResourceTypeCeph),
		string(unifiedresources.ResourceTypePhysicalDisk),
		string(unifiedresources.ResourceTypeNetworkShare),
		string(unifiedresources.ResourceTypeNetworkEndpoint),
		"docker",
		"host",
		"kubernetes",
		"k8s",
		"truenas",
		"vmware":
		return true
	default:
		return false
	}
}

type removedNodeAlert struct {
	id   string
	node string
}

type nodeAlertCleanup struct {
	totalAlerts  int
	remaining    int
	removedCount int
	removed      []removedNodeAlert
	eventLogs    notificationPolicyDiagnostics
}

// CleanupAlertsForNodes removes stale Proxmox node-scoped alerts.
func (m *Manager) CleanupAlertsForNodes(existingNodes map[string]bool) {
	m.runNodeAlertCleanup(existingNodes, false)
}

func parseProxmoxDiskIdentity(resourceID string) (instance, node string, ok bool) {
	prefix, diskKey, found := strings.Cut(strings.TrimSpace(resourceID), ":disk:")
	if !found || diskKey == "" {
		return "", "", false
	}
	sep := strings.LastIndexByte(prefix, ':')
	if sep <= 0 || sep >= len(prefix)-1 {
		return "", "", false
	}
	return strings.TrimSpace(prefix[:sep]), strings.TrimSpace(prefix[sep+1:]), true
}

func isGuestOperationalPendingSpec(resourceID, subKey string) bool {
	return !isIndependentResourcePendingSpec(resourceID, subKey) &&
		(strings.HasPrefix(subKey, "metric-threshold:") || subKey == canonicalPoweredStateSpecID(resourceID))
}

// CleanupAlertsForPolledNodes does the same after one PVE connection's node
// inventory was read. Only that inventory says which of its nodes are gone, and
// their alerts resolve for whoever was told. Another connection's alerts wait
// for its own poll, which after a restart may not have happened yet.
func (m *Manager) CleanupAlertsForPolledNodes(instance string, instanceNodes, existingNodes map[string]bool) {
	var dropPending func() bool
	if len(instanceNodes) > 0 {
		removedNodeResource := func(resourceID, resourceType string) bool {
			if guest, ok := parseGuestAlertIdentity(resourceID); ok && guest.instance == instance &&
				(guest.resourceSuffix == "" || strings.HasPrefix(guest.resourceSuffix, "-disk-")) &&
				!instanceNodes[guest.node] && (resourceType == "" || isGuestAlertResourceType(resourceType)) {
				return true
			}
			if inst, node, ok := parseProxmoxDiskIdentity(resourceID); ok && inst == instance &&
				!instanceNodes[node] && (resourceType == "" || resourceType == proxmoxDiskResourceType) {
				return true
			}
			return false
		}
		dropPending = func() bool {
			_, intentChanged := m.dropPendingRunsNoLock(
				func(incident reducer.Incident) bool {
					if !removedNodeResource(incident.ResourceID, incident.ResourceType) {
						return false
					}
					if _, _, isDisk := parseProxmoxDiskIdentity(incident.ResourceID); isDisk {
						return !isIndependentResourcePendingSpec(incident.ResourceID, incident.Key)
					}
					return isGuestOperationalPendingSpec(incident.ResourceID, incident.Key)
				},
				func(_ string, pending IntentPendingState) bool {
					return (pending.Signal == string(AlertIntentSignalOffline) || strings.HasPrefix(pending.Signal, "metric.")) &&
						removedNodeResource(pending.ResourceID, pending.ResourceType)
				},
			)
			return intentChanged
		}
	}
	m.resolveRemovedAlertsWithPending("node removed", &AlertResolution{Reason: AlertResolutionNoLongerMonitored}, func(alert *Alert) bool {
		return len(instanceNodes) > 0 && alert.Node != "" && !instanceNodes[alert.Node] &&
			proxmoxConnectionOfAlert(alert) == PVEInstanceKey(instance) &&
			!shouldPreserveAlertOutsideNodeCleanup(alert.ID, alert)
	}, dropPending)
	m.runNodeAlertCleanup(existingNodes, true)
}

// runNodeAlertCleanup leaves the alerts of a known PVE connection alone when
// keepPVE is set.
func (m *Manager) runNodeAlertCleanup(existingNodes map[string]bool, keepPVE bool) {
	debug := logging.IsLevelEnabled(zerolog.DebugLevel)
	result := m.cleanupAlertsForNodes(existingNodes, keepPVE, debug)
	result.eventLogs.emit()
	if !debug {
		return
	}

	// A slow log sink must not hold up alert evaluation or snapshot reads.
	// Keep the per-sweep trace, using counts and IDs captured under m.mu.
	log.Debug().
		Int("totalAlerts", result.totalAlerts).
		Int("existingNodes", len(existingNodes)).
		Interface("nodes", existingNodes).
		Msg("Starting alert cleanup for non-existent nodes")
	for _, alert := range result.removed {
		log.Debug().Str("alertID", alert.id).Str("node", alert.node).Msg("removed alert for non-existent node")
	}
	if result.removedCount > 0 {
		log.Debug().Int("removed", result.removedCount).Int("remaining", result.remaining).Msg("cleaned up alerts for non-existent nodes")
	} else {
		log.Debug().Msg("no alerts needed cleanup")
	}
}

func (m *Manager) cleanupAlertsForNodes(existingNodes map[string]bool, keepPVE bool, captureDebug bool) nodeAlertCleanup {
	m.mu.Lock()
	defer m.mu.Unlock()

	result := nodeAlertCleanup{totalAlerts: len(m.activeAlerts)}
	for storageKey, alert := range m.activeAlerts {
		alertID := effectiveAlertID(alert, storageKey)
		if alert == nil {
			continue
		}

		if alert.CanonicalKind == string(alertspecs.AlertSpecKindConnectivity) && strings.HasPrefix(alert.ResourceID, "pbs") {
			continue
		}
		if shouldPreserveAlertOutsideNodeCleanup(alertID, alert) {
			continue
		}
		if keepPVE && strings.HasPrefix(proxmoxConnectionOfAlert(alert), PVEInstanceKey("")) {
			continue
		}

		node := alert.Node
		if node == "" || !existingNodes[node] {
			m.retireActiveAlertNoLock(alertID, "resource-removed", &result.eventLogs)
			result.removedCount++
			if captureDebug {
				result.removed = append(result.removed, removedNodeAlert{id: alertID, node: node})
			}
		}
	}

	if result.removedCount > 0 {
		m.saveActiveAlertsAsync("node cleanup")
	}
	result.remaining = len(m.activeAlerts)
	return result
}

// ResolveRemovedGuestAlerts resolves the usage and powered-off alerts of guests
// that were deleted in Proxmox. Nothing checks a deleted guest again, so its
// alert would otherwise stay open and keep escalating.
//
// presentVMIDs is the instance's guest inventory. onlineNodes names the nodes
// that inventory can speak for: a guest that is missing together with its node
// is unknown, not deleted. Backup and snapshot alerts have their own
// inventories, which outlive the guest.
func (m *Manager) ResolveRemovedGuestAlerts(instance string, presentVMIDs map[int]struct{}, onlineNodes map[string]struct{}) {
	isRemovedGuest := func(resourceID string) bool {
		guest, ok := parseGuestAlertIdentity(resourceID)
		if !ok || guest.instance != instance || (guest.resourceSuffix != "" && !strings.HasPrefix(guest.resourceSuffix, "-disk-")) {
			return false
		}
		_, present := presentVMIDs[guest.vmid]
		_, online := onlineNodes[guest.node]
		return online && !present
	}
	m.resolveRemovedAlertsWithPending("guest removed", nil, func(alert *Alert) bool {
		if !isMetricThresholdAlertType(alert.Type) && alert.CanonicalKind != string(alertspecs.AlertSpecKindPoweredState) {
			return false
		}
		return isGuestAlertResourceType(alertMetadataResourceType(alert)) && isRemovedGuest(alert.ResourceID)
	}, func() bool {
		_, intentChanged := m.dropPendingRunsNoLock(
			func(incident reducer.Incident) bool {
				return isGuestOperationalPendingSpec(incident.ResourceID, incident.Key) &&
					(incident.ResourceType == "" || isGuestAlertResourceType(incident.ResourceType)) &&
					isRemovedGuest(incident.ResourceID)
			},
			func(_ string, pending IntentPendingState) bool {
				return (pending.Signal == string(AlertIntentSignalOffline) || strings.HasPrefix(pending.Signal, "metric.")) &&
					(pending.ResourceType == "" || isGuestAlertResourceType(pending.ResourceType)) &&
					isRemovedGuest(pending.ResourceID)
			},
		)
		return intentChanged
	})
}

// PVEInstanceKey is the ResolveRemovedConnectionAlerts key of a name PVE alerts
// carry in Alert.Instance: a connection's name or its cluster's.
func PVEInstanceKey(name string) string { return "pve-instance:" + name }

// ResolveRemovedConnectionAlerts resolves the alerts read from a PVE, PBS or
// PMG connection that is not in configured, which holds the connection IDs
// ("pbs:name"), the server IDs ("pbs-name") and the PVEInstanceKeys.
func (m *Manager) ResolveRemovedConnectionAlerts(configured map[string]struct{}) {
	readsBackups := false
	for key := range configured {
		readsBackups = readsBackups || strings.HasPrefix(key, string(ConnectionTypePVE)+":") || strings.HasPrefix(key, string(ConnectionTypePBS)+":")
	}
	isProxmoxConnectionID := func(resourceID string) bool {
		return strings.HasPrefix(resourceID, string(ConnectionTypePVE)+":") ||
			strings.HasPrefix(resourceID, string(ConnectionTypePBS)+":") ||
			strings.HasPrefix(resourceID, string(ConnectionTypePMG)+":")
	}
	removedPendingResource := func(resourceID, resourceType string, isConnDegraded bool) bool {
		if isConnDegraded {
			if !isProxmoxConnectionID(resourceID) {
				return false
			}
			_, known := configured[resourceID]
			return !known
		}
		if (resourceType == "pbs" && strings.HasPrefix(resourceID, "pbs-")) ||
			(resourceType == "pmg" && strings.HasPrefix(resourceID, "pmg-")) {
			_, known := configured[resourceID]
			return !known
		}
		if guest, ok := parseGuestAlertIdentity(resourceID); ok && (resourceType == "" || isGuestAlertResourceType(resourceType)) {
			_, known := configured[PVEInstanceKey(guest.instance)]
			return !known
		}
		if inst, _, ok := parseProxmoxDiskIdentity(resourceID); ok && (resourceType == "" || resourceType == proxmoxDiskResourceType) {
			_, known := configured[PVEInstanceKey(inst)]
			return !known
		}
		return false
	}
	m.resolveRemovedAlertsWithPending("connection removed", &AlertResolution{Reason: AlertResolutionNoLongerMonitored}, func(alert *Alert) bool {
		if alert.Type == "backup-age" {
			// Only PVE and PBS polls check the age of backups. The instance is
			// the guest's, so it names the connection only for a PVE backup. PBS
			// can hold backups of guests whose connection is long gone.
			_, known := configured[PVEInstanceKey(alert.Instance)]
			return !readsBackups || (metadataStringValue(alert.Metadata, "source") == "PVE" && alert.Instance != "" && !known)
		}
		owner := proxmoxConnectionOfAlert(alert)
		if owner == "" {
			return false
		}
		if _, known := configured[owner]; known {
			return false
		}
		if owner == alert.Instance {
			// Storage of a PVE connection or cluster whose name starts with
			// "pbs-" reads like a PBS server's datastore.
			_, known := configured[PVEInstanceKey(alert.Instance)]
			return !known
		}
		return true
	}, func() bool {
		_, intentChanged := m.dropPendingRunsNoLock(
			func(incident reducer.Incident) bool {
				isConnDegraded := incident.Key == canonicalDiscreteStateSpecID(incident.ResourceID, connectionDegradedStateKey)
				if !isConnDegraded && isIndependentResourcePendingSpec(incident.ResourceID, incident.Key) {
					return false
				}
				if strings.HasSuffix(incident.Key, "-backup-age") {
					return !readsBackups
				}
				return removedPendingResource(incident.ResourceID, incident.ResourceType, isConnDegraded)
			},
			func(_ string, pending IntentPendingState) bool {
				if pending.Signal == string(AlertIntentSignalAvailability) {
					return false
				}
				return removedPendingResource(pending.ResourceID, pending.ResourceType, pending.ResourceType == "connection")
			},
		)
		for pmgID := range m.pmgAnomalyTrackers {
			if strings.HasPrefix(pmgID, "pmg-") {
				if _, known := configured[pmgID]; !known {
					delete(m.pmgAnomalyTrackers, pmgID)
				}
			}
		}
		for pmgID := range m.pmgQuarantineHistory {
			if strings.HasPrefix(pmgID, "pmg-") {
				if _, known := configured[pmgID]; !known {
					delete(m.pmgQuarantineHistory, pmgID)
				}
			}
		}
		return intentChanged
	})
}

// proxmoxConnectionOfAlert names the Proxmox connection an alert was read from,
// as a ResolveRemovedConnectionAlerts key. It is empty for an alert with
// another owner, or whose owner is not certain: another resource can have an ID
// or type that looks like a server's.
func proxmoxConnectionOfAlert(alert *Alert) string {
	if connectionType, ok := connectionTypeFromAlert(alert); ok {
		switch connectionType {
		case ConnectionTypePVE, ConnectionTypePBS, ConnectionTypePMG:
			return alert.ResourceID
		}
		return ""
	}
	if platform := platformAlertOwner(alert); platform.Connection != "" || platform.Platform != "" {
		return ""
	}
	if alert.Instance == "" || alert.Type == packageUpdateAlert || alert.Type == "backup-age" ||
		IsRequestedAlertType(alert.Type) || IsSystemAlert(alert) ||
		alert.CanonicalKind == string(alertspecs.AlertSpecKindProviderIncident) ||
		metadataStringValue(alert.Metadata, alertPlatformTypeKey) != "" ||
		strings.HasPrefix(alert.ResourceID, "agent:") || strings.HasPrefix(alert.ResourceID, "docker:") {
		return ""
	}
	resourceType := alertMetadataResourceType(alert)
	switch resourceType {
	case "pbs", "pmg":
		if alert.ResourceID == resourceType+"-"+alert.Instance {
			return alert.ResourceID
		}
	case "storage":
		// A PBS datastore's instance is its server's ID.
		if strings.HasPrefix(alert.Instance, "pbs-") && strings.HasPrefix(alert.ResourceID, alert.Instance+"-") {
			return alert.Instance
		}
		// A Ceph pool read by a host agent carries the agent's hostname, which
		// is no connection. Alerts saved by older versions do not say who read
		// the pool.
		if strings.HasPrefix(alert.ResourceID, alert.Instance+"-ceph-pool-") &&
			metadataStringValue(alert.Metadata, alertCephSourceKey) != models.CephClusterSourceProxmoxAPI {
			return ""
		}
		return PVEInstanceKey(alert.Instance)
	case "node", proxmoxDiskResourceType:
		return PVEInstanceKey(alert.Instance)
	default:
		if isGuestAlertResourceType(resourceType) {
			return PVEInstanceKey(alert.Instance)
		}
	}
	return ""
}

// PlatformAlertOwner names what an active alert is about and where it is read
// from. Connection is "truenas:<id>" or "vmware:<id>" and empty while unknown.
// Platform is set for an alert that belongs to one of the two platforms alone.
type PlatformAlertOwner struct {
	ResourceID string
	Connection string
	Platform   ConnectionType
}

func platformAlertOwner(alert *Alert) PlatformAlertOwner {
	owner := PlatformAlertOwner{ResourceID: alert.ResourceID, Connection: alert.Connection}
	if connectionType, ok := connectionTypeFromAlert(alert); ok {
		if connectionType == ConnectionTypeTrueNAS || connectionType == ConnectionTypeVMware {
			owner.Connection, owner.Platform = alert.ResourceID, connectionType
		}
		return owner
	}
	switch metadataStringValue(alert.Metadata, alertPlatformTypeKey) {
	case unifiedAlertPlatformType("truenas-"):
		owner.Platform = ConnectionTypeTrueNAS
	case unifiedAlertPlatformType("vmware-"):
		owner.Platform = ConnectionTypeVMware
	}
	// Restored metadata holds the sources as []interface{}.
	switch fmt.Sprint(alert.Metadata["resourceSources"]) {
	case "[" + string(ConnectionTypeTrueNAS) + "]":
		owner.Platform = ConnectionTypeTrueNAS
	case "[" + string(ConnectionTypeVMware) + "]":
		owner.Platform = ConnectionTypeVMware
	}
	return owner
}

func pendingPlatformAlertOwner(resourceID, resourceType string) (PlatformAlertOwner, bool) {
	switch {
	case strings.HasPrefix(resourceID, string(ConnectionTypeTrueNAS)+":"):
		return PlatformAlertOwner{ResourceID: resourceID, Connection: resourceID, Platform: ConnectionTypeTrueNAS}, true
	case strings.HasPrefix(resourceID, string(ConnectionTypeVMware)+":"):
		return PlatformAlertOwner{ResourceID: resourceID, Connection: resourceID, Platform: ConnectionTypeVMware}, true
	}
	switch typeKey := alertPolicyFamilySwitchKey(resourceType); {
	case isUnifiedTrueNASAlertType(typeKey):
		return PlatformAlertOwner{ResourceID: resourceID, Platform: ConnectionTypeTrueNAS}, true
	case isUnifiedVMwareAlertType(typeKey):
		return PlatformAlertOwner{ResourceID: resourceID, Platform: ConnectionTypeVMware}, true
	default:
		return PlatformAlertOwner{}, false
	}
}

// PlatformAlertOwners returns the distinct owners of active alerts and pending
// TrueNAS/vSphere confirmation runs.
func (m *Manager) PlatformAlertOwners() map[PlatformAlertOwner]struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()
	owners := make(map[PlatformAlertOwner]struct{})
	activeResources := make(map[string]struct{}, len(m.activeAlerts))
	for _, alert := range m.activeAlerts {
		if alert != nil && !isKubernetesAlert(alert) {
			owners[platformAlertOwner(alert)] = struct{}{}
			activeResources[alert.ResourceID] = struct{}{}
		}
	}
	addPending := func(resourceID, resourceType string) {
		if _, hasActive := activeResources[resourceID]; hasActive {
			return
		}
		if owner, ok := pendingPlatformAlertOwner(resourceID, resourceType); ok {
			owners[owner] = struct{}{}
		}
	}
	if m.core != nil {
		m.core.VisitPending(func(incident reducer.Incident) {
			if incident.Key == canonicalDiscreteStateSpecID(incident.ResourceID, connectionDegradedStateKey) ||
				!isIndependentResourcePendingSpec(incident.ResourceID, incident.Key) {
				addPending(incident.ResourceID, incident.ResourceType)
			}
		})
	}
	for _, pending := range m.intentPending {
		if pending.Signal != string(AlertIntentSignalAvailability) {
			addPending(pending.ResourceID, pending.ResourceType)
		}
	}
	return owners
}

// RecordAlertConnections stores which connection each resource, by ID, is read
// from on its active alerts.
func (m *Manager) RecordAlertConnections(connections map[string]string) {
	if len(connections) == 0 {
		return
	}
	updated := false
	m.mu.Lock()
	for _, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		if connection, ok := connections[alert.ResourceID]; ok && alert.Connection != connection {
			alert.Connection = connection
			updated = true
		}
	}
	m.mu.Unlock()
	if updated {
		m.saveActiveAlertsAsync("alert connection recorded")
	}
}

// ResolveRemovedPlatformAlerts resolves the alerts of the given owners, whose
// TrueNAS or vSphere connection is no longer monitored.
func (m *Manager) ResolveRemovedPlatformAlerts(removed map[PlatformAlertOwner]struct{}) {
	removedIDs := make(map[string]struct{}, len(removed))
	for owner := range removed {
		if owner.ResourceID != "" {
			removedIDs[owner.ResourceID] = struct{}{}
		}
	}
	m.resolveRemovedAlertsWithPending("platform connection removed", &AlertResolution{Reason: AlertResolutionNoLongerMonitored}, func(alert *Alert) bool {
		_, gone := removed[platformAlertOwner(alert)]
		return gone
	}, func() bool {
		_, intentChanged := m.dropPendingRunsNoLock(
			func(incident reducer.Incident) bool {
				_, gone := removedIDs[incident.ResourceID]
				if !gone {
					return false
				}
				return incident.Key == canonicalDiscreteStateSpecID(incident.ResourceID, connectionDegradedStateKey) ||
					!isIndependentResourcePendingSpec(incident.ResourceID, incident.Key)
			},
			func(_ string, pending IntentPendingState) bool {
				_, gone := removedIDs[pending.ResourceID]
				return gone && pending.Signal != string(AlertIntentSignalAvailability)
			},
		)
		return intentChanged
	})
}

// AvailabilityCheckAlertTargets returns the IDs of the availability checks that
// have an open alert.
func (m *Manager) AvailabilityCheckAlertTargets() map[string]struct{} {
	m.mu.RLock()
	defer m.mu.RUnlock()
	targets := make(map[string]struct{})
	for _, alert := range m.activeAlerts {
		if id := availabilityCheckOfAlert(alert); id != "" {
			targets[id] = struct{}{}
		}
	}
	return targets
}

// ResolveRemovedAvailabilityAlerts resolves the alerts of the given availability
// checks, which were deleted or turned off.
func (m *Manager) ResolveRemovedAvailabilityAlerts(removed map[string]struct{}) {
	m.resolveRemovedAlerts("availability check removed", &AlertResolution{Reason: AlertResolutionNoLongerMonitored}, func(alert *Alert) bool {
		_, gone := removed[availabilityCheckOfAlert(alert)]
		return gone
	})
}

// availabilityCheckOfAlert returns the ID of the availability check an alert was
// read from, or nothing for any other alert.
func availabilityCheckOfAlert(alert *Alert) string {
	if alertMetadataString(alert, "incidentProvider") != string(unifiedresources.SourceAvailability) {
		return ""
	}
	return alertMetadataString(alert, "incidentNativeID")
}

// resolveRemovedAlerts resolves every active alert whose subject is gone, with
// a recovery for whoever was told about it. A nil resolution is an ordinary one.
func (m *Manager) resolveRemovedAlerts(saveReason string, resolution *AlertResolution, removed func(*Alert) bool) {
	m.resolveRemovedAlertsWithPending(saveReason, resolution, removed, nil)
}

func (m *Manager) resolveRemovedAlertsWithPending(saveReason string, resolution *AlertResolution, removed func(*Alert) bool, dropPending func() bool) {
	var clears alertClearDiagnostics
	intentChanged := false
	m.mu.Lock()
	for storageKey, alert := range m.activeAlerts {
		if alert != nil && removed(alert) {
			alert.Resolution = resolution.Clone()
			clears.resolveNoLock(m, storageKey)
		}
	}
	if dropPending != nil {
		intentChanged = dropPending()
	}
	m.mu.Unlock()
	clears.emit()
	if len(clears) > 0 || intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

// ClearActiveAlerts removes all active and pending alerts, resetting the manager state.
func (m *Manager) ClearActiveAlerts() {
	var eventLogs notificationPolicyDiagnostics
	m.mu.Lock()
	m.packageChecks = nil
	hasCoreState := m.core != nil && (m.core.PendingCount() > 0 || m.core.FiringCount() > 0)
	if len(m.activeAlerts) == 0 && len(m.intentPending) == 0 && !hasCoreState &&
		len(m.smartCounterSnapshots) == 0 && len(m.hostDiskTempPendingContexts) == 0 && len(m.hostNativeSensorPendingCtx) == 0 &&
		len(m.hostDiskTempAbsences) == 0 && len(m.hostSMARTRiskAbsences) == 0 && len(m.hostRAIDAbsences) == 0 && len(m.hostUnraidAbsences) == 0 &&
		len(m.kubernetesAbsences) == 0 && len(m.storageActivity) == 0 &&
		len(m.unifiedIncidentConfirmations) == 0 && len(m.unifiedIncidentFirstSeen) == 0 && len(m.unifiedIncidentRecoveries) == 0 &&
		len(m.flappingHistory) == 0 && len(m.flappingActive) == 0 &&
		len(m.pmgQuarantineHistory) == 0 && len(m.pmgAnomalyTrackers) == 0 &&
		len(m.dockerRestartTracking) == 0 && len(m.dockerUpdateFirstSeen) == 0 && len(m.dockerUpdateFirstSeenByIdentity) == 0 &&
		len(m.recentAlerts) == 0 && len(m.suppressedUntil) == 0 && len(m.alertRateLimit) == 0 &&
		len(m.maintenanceRecoveries) == 0 && len(m.ackState) == 0 && len(m.ackStateByCanonical) == 0 {
		m.resetActiveRecoveryState()
		m.mu.Unlock()
		return
	}
	for id := range m.activeAlerts {
		m.retireActiveAlertNoLock(id, "state-reset", &eventLogs)
	}
	m.resetActiveRecoveryState()
	clear(m.activeAlerts)
	m.restoredBackupNotifications = nil
	m.closeAllFiringWaitsNoLock()
	clear(m.activeAlertAlias)
	if m.core != nil {
		m.core.Reset()
	}
	clear(m.hostDiskTempPendingContexts)
	clear(m.hostNativeSensorPendingCtx)
	clear(m.hostDiskTempAbsences)
	clear(m.hostSMARTRiskAbsences)
	clear(m.hostRAIDAbsences)
	clear(m.hostUnraidAbsences)
	clear(m.kubernetesAbsences)
	clear(m.smartCounterSnapshots)
	clear(m.storageActivity)
	clear(m.intentPending)
	clear(m.intentRuntimeTicks)
	clear(m.recentAlerts)
	clear(m.suppressedUntil)
	clear(m.alertRateLimit)
	clear(m.flappingHistory)
	clear(m.flappingActive)
	clear(m.maintenanceRecoveries)
	clear(m.ackState)
	clear(m.ackStateByCanonical)
	m.unifiedIncidentTracker = newUnifiedIncidentTracker()
	m.dockerTracker = newDockerTracker()
	m.pmgTracker = newPMGTracker()
	m.resolvedMutex.Lock()
	m.recentlyResolved = make(map[string]*ResolvedAlert)
	m.resolvedAlias = make(map[string]string)
	m.resolvedMutex.Unlock()
	m.mu.Unlock()

	eventLogs.emit()
	log.Info().Msg("cleared all active and pending alerts")

	m.saveActiveAlertsAsync("clear active alerts")
}

// Retirement records removal by housekeeping/reset without inventing detector
// recovery or dispatching resolution callbacks. The caller holds m.mu.
func (m *Manager) retireActiveAlertNoLock(id, reason string, diagnostics *notificationPolicyDiagnostics) {
	alert, ok := m.getActiveAlertNoLock(id)
	if ok && alert != nil {
		m.mirrorForgetAlertNoLock(alert)
	}
	m.removeActiveAlertNoLock(id)
	if ok && alert != nil {
		m.recordAlertEventWithDiagnostics(eventlog.TypeActiveRetired, alert, id, reason, "Active alert retired without detector recovery.", nil, diagnostics)
	}
}

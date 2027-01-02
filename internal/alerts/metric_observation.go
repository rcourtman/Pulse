package alerts

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
)

// interruptMetricRun records a missing observation for a metric spec. The
// incident and any open alert are kept, but a pending activation run is
// dropped and a recovery run restarts, so a sustained-for or recovery delay
// never completes across a gap in evidence.
func (m *Manager) interruptMetricRun(spec alertspecs.ResourceAlertSpec) {
	m.interruptMetricRunIDs(spec.ResourceID, spec.ID, canonicalTrackingKeyForSpec(spec, spec.ID))
}

func (m *Manager) interruptMetricRunIDs(resourceID, specID, trackingKey string) {
	m.mu.Lock()
	intentChanged := m.interruptMetricRunNoLock(resourceID, specID, trackingKey)
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("metric observation gap")
	}
}

func (m *Manager) interruptMetricRunNoLock(resourceID, specID, trackingKey string) bool {
	if m.core != nil {
		m.core.InterruptMetricRun(resourceID, specID)
	}
	return m.clearIntentPendingNoLock(trackingKey)
}

// interruptAllRunsNoLock ends every in-flight activation, confirmation, intent
// grace, and recovery run without resolving already-firing alerts. Callers must
// hold m.mu.
func (m *Manager) interruptAllRunsNoLock() bool {
	if m.core != nil {
		m.core.InterruptAllRuns()
	}
	clear(m.hostDiskTempPendingContexts)
	clear(m.hostNativeSensorPendingCtx)
	clear(m.unifiedIncidentConfirmations)
	clear(m.unifiedIncidentFirstSeen)
	clear(m.unifiedIncidentPendingMeta)
	clear(m.unifiedIncidentRecoveries)
	if len(m.intentPending) == 0 {
		return false
	}
	clear(m.intentPending)
	return true
}

// interruptAllRunsWhileDisabled clears in-flight pending and recovery runs when
// alerts are globally disabled without going through UpdateConfig. In steady
// state (nothing pending) it exits under RLock without taking the write lock.
func (m *Manager) interruptAllRunsWhileDisabled() {
	m.mu.RLock()
	needed := !m.config.Enabled && (len(m.intentPending) > 0 ||
		len(m.hostDiskTempPendingContexts) > 0 ||
		len(m.hostNativeSensorPendingCtx) > 0 ||
		len(m.unifiedIncidentConfirmations) > 0 ||
		len(m.unifiedIncidentFirstSeen) > 0 ||
		len(m.unifiedIncidentRecoveries) > 0 ||
		m.core.HasInterruptibleRuns())
	m.mu.RUnlock()
	if !needed {
		return
	}
	m.mu.Lock()
	intentChanged := false
	if !m.config.Enabled {
		intentChanged = m.interruptAllRunsNoLock()
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("alerts disabled globally")
	}
}

func (m *Manager) forgetSpecNoLock(resourceID, specID, trackingKey string, now time.Time) bool {
	if m.core != nil {
		m.core.Forget(resourceID, specID, now)
	}
	return m.clearIntentPendingNoLock(trackingKey)
}

// dropPendingRunsNoLock removes pending reducer incidents and persisted intent
// grace entries matching the supplied predicates. Callers hold m.mu.
func (m *Manager) dropPendingRunsNoLock(
	matchIncident func(reducer.Incident) bool,
	matchIntent func(string, IntentPendingState) bool,
) (droppedCore int, intentChanged bool) {
	if m.core != nil && matchIncident != nil {
		droppedCore = m.core.DropPendingMatching(matchIncident)
	}
	if matchIntent != nil {
		for key, pending := range m.intentPending {
			if matchIntent(key, pending) && m.clearIntentPendingNoLock(key) {
				intentChanged = true
			}
		}
	}
	return droppedCore, intentChanged
}

// dropOperationalPendingRunsNoLock drops non-independent pending reducer
// incidents and non-availability intent grace entries for resources matched by
// matchResource. Callers hold m.mu.
func (m *Manager) dropOperationalPendingRunsNoLock(matchResource func(resourceID, resourceType string) bool) (int, bool) {
	return m.dropPendingRunsNoLock(
		func(incident reducer.Incident) bool {
			return !isIndependentResourcePendingSpec(incident.ResourceID, incident.Key) &&
				matchResource(incident.ResourceID, incident.ResourceType)
		},
		func(_ string, pending IntentPendingState) bool {
			return pending.Signal != string(AlertIntentSignalAvailability) &&
				matchResource(pending.ResourceID, pending.ResourceType)
		},
	)
}

// clearDisabledSpecAlert resolves any active alert and forgets any pending
// confirmation or sustained-for run (plus pending intent) for a spec whose
// alerting policy is disabled.
func (m *Manager) clearDisabledSpecAlert(resourceID, specID, stateID, saveReason string) {
	m.clearDisabledSpecAlertWithResolution(resourceID, specID, stateID, nil, saveReason)
}

func (m *Manager) clearDisabledSpecAlertWithResolution(resourceID, specID, stateID string, resolution *AlertResolution, saveReason string) {
	m.clearAlertWithResolution(stateID, resolution)
	m.mu.Lock()
	now := m.policyNow()
	intentChanged := m.forgetSpecNoLock(resourceID, specID, stateID, now)
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

func (m *Manager) forgetMetricsAndConnectivity(resourceID string, metrics []string, saveReason string) {
	m.mu.Lock()
	now := m.policyNow()
	intentChanged := m.forgetSpecNoLock(resourceID, canonicalConnectivitySpecID(resourceID), canonicalConnectivityStateID(resourceID), now)
	for _, metric := range metrics {
		intentChanged = m.forgetSpecNoLock(resourceID, canonicalMetricSpecID(resourceID, metric), canonicalMetricStateID(resourceID, metric), now) || intentChanged
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
}

var guestUsageMetrics = []string{"cpu", "memory", "disk", "diskRead", "diskWrite", "networkIn", "networkOut"}

// interruptGuestMetricRuns drops pending sustained-for runs (and restarts any
// recovery runs) for a guest's top-level metrics and per-filesystem disks so a
// powered-off, paused, suspended, or disabled interval never counts toward a
// metric delay when the guest resumes.
func (m *Manager) interruptGuestMetricRuns(guestID, saveReason string) {
	if guestID == "" {
		return
	}
	m.mu.Lock()
	intentChanged := false
	for _, metric := range guestUsageMetrics {
		intentChanged = m.interruptMetricRunNoLock(guestID, canonicalMetricSpecID(guestID, metric), canonicalMetricStateID(guestID, metric)) || intentChanged
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync(saveReason)
	}
	m.interruptGuestFilesystemMetricRuns(guestID)
}

// InterruptUnreachableGuestMetricRuns does the same for a guest whose server
// does not answer. The guest's open alerts stay as they are.
func (m *Manager) InterruptUnreachableGuestMetricRuns(guestID string) {
	m.interruptGuestMetricRuns(guestID, "guest-unreachable")
}

// Failed/expired guest disk inventory can be empty. Interrupt the tracked
// identities, not only rows still present in the retained display snapshot.
// Match the same logical guest across node moves; do not resolve its alerts
// or mistake an unknown inventory for authoritative filesystem removal.
func (m *Manager) interruptGuestFilesystemMetricRuns(guestID string) {
	if guestID == "" {
		return
	}
	m.mu.Lock()
	resources := make(map[string]struct{})
	if m.core != nil {
		for _, resourceID := range m.core.PendingResourceIDs() {
			resources[resourceID] = struct{}{}
		}
	}
	for _, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "disk" {
			resources[alert.ResourceID] = struct{}{}
		}
	}
	for _, pending := range m.intentPending {
		if pending.Signal == MetricAlertIntentSignal("disk") {
			resources[pending.ResourceID] = struct{}{}
		}
	}
	intentChanged := false
	for resourceID := range resources {
		if !strings.HasPrefix(resourceID, guestID+"-disk-") && !guestDiskAlertBelongsToGuest(resourceID, guestID) {
			continue
		}
		if m.interruptMetricRunNoLock(resourceID, canonicalMetricSpecID(resourceID, "disk"), canonicalMetricStateID(resourceID, "disk")) {
			intentChanged = true
		}
	}
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("guest filesystem observation gap")
	}
}

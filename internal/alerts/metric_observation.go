package alerts

import (
	"strings"
	"time"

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
	for _, state := range m.mirrorStatesNoLock() {
		state.InterruptMetricRun(resourceID, specID)
	}
	return m.clearIntentPendingNoLock(trackingKey)
}

func (m *Manager) forgetSpecNoLock(resourceID, specID, trackingKey string, now time.Time) bool {
	for _, state := range m.mirrorStatesNoLock() {
		state.Forget(resourceID, specID, now)
	}
	return m.clearIntentPendingNoLock(trackingKey)
}

// clearDisabledSpecAlert resolves any active alert and forgets any pending
// confirmation or sustained-for run (plus pending intent) for a spec whose
// alerting policy is disabled.
func (m *Manager) clearDisabledSpecAlert(resourceID, specID, stateID, saveReason string) {
	m.clearAlert(stateID)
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
	for _, state := range m.mirrorStatesNoLock() {
		for _, resourceID := range state.PendingResourceIDs() {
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

package alerts

import (
	"time"

	"github.com/rs/zerolog/log"
)

// trackingMapCleanup periodically cleans up stale entries from tracking maps
// to prevent unbounded memory growth from deleted/decommissioned resources.
func (m *Manager) trackingMapCleanup() {
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.cleanupStaleMaps()
		case <-m.cleanupStop:
			return
		}
	}
}

// cleanupStaleMaps removes stale entries from tracking maps.
// Entries are considered stale if they haven't been updated in 24 hours
// and don't correspond to any active alert.
func (m *Manager) cleanupStaleMaps() {
	m.mu.Lock()

	now := time.Now()
	staleThreshold := StaleTrackingThreshold
	cleaned := 0

	cleaned += m.core.PruneStalePending(now.Add(-staleThreshold))
	// A native sensor's link identity is kept only while its run is pending.
	for resourceID := range m.hostNativeSensorPendingCtx {
		if !m.hostNativeSensorPendingNoLock(resourceID) {
			delete(m.hostNativeSensorPendingCtx, resourceID)
			cleaned++
		}
	}

	for alertID, history := range m.flappingHistory {
		if !m.hasActiveAlertNoLock(alertID) {
			if len(history) == 0 || now.Sub(history[len(history)-1]) > staleThreshold {
				delete(m.flappingHistory, alertID)
				delete(m.flappingActive, alertID)
				cleaned++
			}
		}
	}

	for alertID := range m.suppressedUntil {
		if m.expireSuppressionNoLock(alertID, now) {
			cleaned++
		}
	}

	for trackingKey, pending := range m.intentPending {
		if m.hasActiveAlertNoLock(trackingKey) {
			continue
		}
		if pending.LastObservedAt.IsZero() || now.Sub(pending.LastObservedAt) > staleThreshold {
			m.clearIntentPendingNoLock(trackingKey)
			cleaned++
		}
	}

	for containerID, record := range m.dockerRestartTracking {
		if record != nil && now.Sub(record.lastChecked) > staleThreshold {
			delete(m.dockerRestartTracking, containerID)
			cleaned++
		}
	}

	for containerID, firstSeen := range m.dockerUpdateFirstSeen {
		lastObserved := m.dockerUpdateLastObserved[containerID]
		if lastObserved.IsZero() {
			lastObserved = firstSeen
		}
		if now.Sub(lastObserved) > staleThreshold {
			delete(m.dockerUpdateFirstSeen, containerID)
			delete(m.dockerUpdateLastObserved, containerID)
			cleaned++
		}
	}
	for containerID, firstSeen := range m.dockerUpdateFirstSeenByIdentity {
		lastObserved := m.dockerUpdateLastObserved[containerID]
		if lastObserved.IsZero() {
			lastObserved = firstSeen
		}
		if now.Sub(lastObserved) > staleThreshold {
			m.forgetDockerUpdateIdentityNoLock(containerID)
			delete(m.dockerUpdateLastObserved, containerID)
			cleaned++
		}
	}

	for resourceID, snapshot := range m.smartCounterSnapshots {
		if snapshot.LastObserved.IsZero() || now.Sub(snapshot.LastObserved) > staleThreshold {
			delete(m.smartCounterSnapshots, resourceID)
			cleaned++
		}
	}

	rateLimitThreshold := RateLimitCleanupWindow
	for resourceID, times := range m.alertRateLimit {
		var recent []time.Time
		for _, t := range times {
			if now.Sub(t) < rateLimitThreshold {
				recent = append(recent, t)
			}
		}
		if len(recent) == 0 {
			delete(m.alertRateLimit, resourceID)
			cleaned++
		} else if len(recent) < len(times) {
			m.alertRateLimit[resourceID] = recent
		}
	}

	suppressWindow := time.Duration(m.config.SuppressionWindow) * time.Minute
	if suppressWindow <= 0 {
		suppressWindow = 5 * time.Minute
	}
	for alertID, alert := range m.recentAlerts {
		if now.Sub(alert.LastSeen) > suppressWindow {
			delete(m.recentAlerts, alertID)
			cleaned++
		}
	}

	for key, seen := range m.maintenanceRecoveries {
		if now.Sub(seen) > staleThreshold {
			delete(m.maintenanceRecoveries, key)
			cleaned++
		}
	}

	for alertID, record := range m.ackState {
		if !m.hasActiveAlertNoLock(alertID) {
			checkTime := record.inactiveAt
			if checkTime.IsZero() {
				checkTime = record.time
			}
			if now.Sub(checkTime) > staleThreshold {
				delete(m.ackState, alertID)
				cleaned++
			}
		}
	}
	for canonicalID, record := range m.ackStateByCanonical {
		// As with legacy records and Cleanup, an active incident owns its
		// acknowledgement until recovery starts the inactive-retention window.
		if m.hasActiveAlertTrackingKeyNoLock(canonicalID) {
			continue
		}
		checkTime := record.inactiveAt
		if checkTime.IsZero() {
			checkTime = record.time
		}
		if now.Sub(checkTime) > staleThreshold {
			delete(m.ackStateByCanonical, canonicalID)
			cleaned++
		}
	}

	staleAlerts := make([]string, 0)
	for storageKey, alert := range m.activeAlerts {
		alertID := effectiveAlertID(alert, storageKey)
		// A threshold alert holding below its trigger is still observed
		// even though LastSeen stays at its last breach.
		if alert != nil && now.Sub(alert.lastObservedAt()) > staleThreshold {
			staleAlerts = append(staleAlerts, alertID)
		}
	}
	type staleAlertDiagnostic struct {
		id           string
		clearedID    string
		resourceName string
		lastSeen     time.Time
	}
	var resolved []staleAlertDiagnostic
	for _, alertID := range staleAlerts {
		alert, exists := m.getActiveAlertNoLock(alertID)
		if !exists || alert == nil {
			continue
		}
		diagnostic := staleAlertDiagnostic{
			id: alertID, resourceName: alert.ResourceName, lastSeen: alert.LastSeen,
		}
		alert.Resolution = &AlertResolution{Reason: AlertResolutionNotChecked}
		if clearedID, cleared := m.resolveActiveAlertNoLock(alertID); cleared {
			diagnostic.clearedID = clearedID
			resolved = append(resolved, diagnostic)
			cleaned++
		}
	}

	if len(resolved) > 0 {
		m.saveActiveAlertsAsync("stale cleanup")
	}
	m.mu.Unlock()

	// Diagnostics must not make other resources wait on the log sink. Use
	// the fields captured before resolving, not live alert pointers.
	for _, alert := range resolved {
		log.Info().
			Str("alertID", alert.id).
			Str("resourceName", alert.resourceName).
			Time("lastSeen", alert.lastSeen).
			Dur("staleFor", now.Sub(alert.lastSeen)).
			Msg("Auto-resolving stale alert - resource no longer being monitored")
		logClearedAlert(alert.clearedID)
	}

	if len(resolved) > 0 {
		log.Info().
			Int("count", len(resolved)).
			Msg("Auto-resolved stale alerts")
	}

	if cleaned > 0 {
		log.Debug().
			Int("entriesCleaned", cleaned).
			Msg("Cleaned stale entries from alert tracking maps")
	}
}

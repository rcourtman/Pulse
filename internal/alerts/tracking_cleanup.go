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

	now := m.policyNow()
	staleThreshold := StaleTrackingThreshold
	cleaned := 0

	cleaned += m.core.PruneStalePending(now.Add(-staleThreshold))
	// A detector can reopen the same occurrence while the history still has it.
	cleaned += m.core.PruneClosed(now.AddDate(0, 0, -MaxHistoryDays), now.Add(-staleThreshold))
	// A native sensor's or disk temperature's link identity is kept only while its run is pending.
	for resourceID := range m.hostNativeSensorPendingCtx {
		if !m.hostNativeSensorPendingNoLock(resourceID) {
			delete(m.hostNativeSensorPendingCtx, resourceID)
			cleaned++
		}
	}
	for resourceID := range m.hostDiskTempPendingContexts {
		if !m.hostDiskTemperaturePendingNoLock(resourceID) {
			delete(m.hostDiskTempPendingContexts, resourceID)
			cleaned++
		}
	}

	cleaned += m.expireSuppressionsNoLock(now)
	cleaned += m.pruneFlappingHistoryNoLock(now, staleThreshold, nil)

	for trackingKey, pending := range m.intentPending {
		if !m.hasActiveAlertTrackingKeyNoLock(trackingKey) && (pending.LastObservedAt.IsZero() || now.Sub(pending.LastObservedAt) > staleThreshold) {
			m.clearIntentPendingNoLock(trackingKey)
			cleaned++
		}
	}

	cleaned += m.pruneStaleTrackersNoLock(now, staleThreshold, nil, nil)

	pruneDockerUpdates := func(entries map[string]time.Time, remove func(string)) {
		for id, firstSeen := range entries {
			lastObserved := m.dockerUpdateLastObserved[id]
			if lastObserved.IsZero() {
				lastObserved = firstSeen
			}
			if now.Sub(lastObserved) > staleThreshold {
				remove(id)
				delete(m.dockerUpdateLastObserved, id)
				cleaned++
			}
		}
	}
	pruneDockerUpdates(m.dockerUpdateFirstSeen, func(id string) { delete(m.dockerUpdateFirstSeen, id) })
	pruneDockerUpdates(m.dockerUpdateFirstSeenByIdentity, m.forgetDockerUpdateIdentityNoLock)

	cleaned += m.pruneAlertRateLimitNoLock(now, RateLimitCleanupWindow)
	cleaned += m.pruneRecentAlertsNoLock(now, true)

	for key, seen := range m.maintenanceRecoveries {
		if now.Sub(seen) > staleThreshold {
			delete(m.maintenanceRecoveries, key)
			cleaned++
		}
	}

	cleaned += m.pruneAckStateMapsNoLock(now, staleThreshold)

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

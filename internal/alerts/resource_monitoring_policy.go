package alerts

import (
	"strings"
	"time"
)

// alertIntentSignalForRecord maps every alert family onto the small canonical
// signal vocabulary consumed by per-resource monitoring policy. Unknown alert
// families deliberately remain the default signal so expected_offline cannot
// hide unrelated health, capacity, backup, or security problems.
func alertIntentSignalForRecord(alert *Alert) string {
	if alert == nil {
		return string(AlertIntentSignalDefault)
	}
	if quietHoursCategoryForAlert(alert) == "offline" {
		if strings.EqualFold(strings.TrimSpace(alert.Type), "resource-incident") {
			return string(AlertIntentSignalAvailability)
		}
		return string(AlertIntentSignalOffline)
	}
	return string(AlertIntentSignalDefault)
}

func (m *Manager) operatorSuppressionForAlertNoLock(alert *Alert, now time.Time) (bool, string) {
	decision := m.operatorDecisionForAlertNoLock(alert, now)
	return decision.Suppressed, decision.Reason
}

// Resolve the operator policy once so a delivery check uses the end of
// the same maintenance window that suppressed the alert.
func (m *Manager) operatorDecisionForAlertNoLock(alert *Alert, now time.Time) intentDecision {
	if m == nil || alert == nil {
		return intentDecision{}
	}
	if m.dockerContainerResourceMutedNoLock(alert.ResourceID) ||
		(alert.Resolution != nil && alert.Resolution.Reason == AlertResolutionContainerRuntimeMuted) {
		return intentDecision{Suppressed: true, Reason: "docker_runtime_container_mute"}
	}
	if m.operatorIntentResolver == nil {
		return intentDecision{}
	}
	resourceID := strings.TrimSpace(alert.ResourceID)
	if resourceID == "" {
		return intentDecision{}
	}
	operator, found := m.operatorIntentResolver(resourceID, now.UTC())
	if !found {
		return intentDecision{}
	}
	decision := intentDecision{}
	if operator.MaintenanceActiveAt(now) {
		decision = intentDecision{Suppressed: true, Reason: "operator_maintenance", EligibleAt: *operator.MaintenanceEndAt}
	} else {
		decision.Suppressed, decision.Reason = operator.suppressionForSignal(alertIntentSignalForRecord(alert))
	}
	// The rule is read only for an alert that would be held, so an ordinary
	// alert write costs nothing extra.
	if decision.Suppressed && m.alertIgnoresOperatorStateNoLock(alert) {
		return intentDecision{}
	}
	return decision
}

// alertIgnoresOperatorStateNoLock reports whether the saved rule for this
// alert's resource and signal says to alert during maintenance and muting.
func (m *Manager) alertIgnoresOperatorStateNoLock(alert *Alert) bool {
	signal := alertIntentSignalForRecord(alert)
	if signal == string(AlertIntentSignalDefault) && isMetricThresholdAlertType(alert.Type) {
		signal = MetricAlertIntentSignal(alert.Type)
	}
	return !m.resolveEffectiveIntentPolicyNoLock(alert.ResourceID, alertMetadataString(alert, "resourceType"), signal).HonorOperatorState
}

// ReconcileResourceOperatorState immediately resolves active alerts that the
// newly persisted resource policy suppresses. Detector writes are also gated
// in setActiveAlertNoLock, so resolved alerts cannot reappear while the policy
// remains active. The return value is the number of active records cleared.
func (m *Manager) ReconcileResourceOperatorState(resourceID string) int {
	resourceID = strings.TrimSpace(resourceID)
	if m == nil || resourceID == "" {
		return 0
	}

	now := m.policyNow().UTC()
	m.mu.Lock()
	alertIDs := make([]string, 0)
	for storageKey, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		candidate := strings.TrimSpace(alert.ResourceID)
		if candidate == "" {
			continue
		}
		matches := candidate == resourceID
		if !matches && m.resourceIntentResolver != nil {
			if canonicalID, found := m.resourceIntentResolver(candidate); found {
				matches = strings.TrimSpace(canonicalID) == resourceID
			}
		}
		if !matches {
			continue
		}
		if suppressed, _ := m.operatorSuppressionForAlertNoLock(alert, now); suppressed {
			alertIDs = append(alertIDs, effectiveAlertID(alert, storageKey))
		}
	}
	m.mu.Unlock()

	cleared := 0
	for _, alertID := range alertIDs {
		if m.ClearAlert(alertID) {
			cleared++
		}
	}
	return cleared
}

// ReconcileOperatorIntentState re-evaluates every active alert after a policy
// mutation. Maintenance scope can flow from a parent to any depth of
// descendants, so an exact-resource reconciliation is not sufficient when a
// host window starts, changes scope, or is cleared.
func (m *Manager) ReconcileOperatorIntentState() int {
	if m == nil {
		return 0
	}
	now := m.policyNow().UTC()
	m.mu.Lock()
	alertIDs := make([]string, 0)
	for storageKey, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		if suppressed, _ := m.operatorSuppressionForAlertNoLock(alert, now); suppressed {
			alertIDs = append(alertIDs, effectiveAlertID(alert, storageKey))
		}
	}
	m.mu.Unlock()

	cleared := 0
	for _, alertID := range alertIDs {
		if m.ClearAlert(alertID) {
			cleared++
		}
	}
	return cleared
}

package alerts

import (
	"fmt"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

func isPBSOffline(pbs models.PBSInstance) bool {
	status := strings.ToLower(strings.TrimSpace(pbs.Status))
	health := strings.ToLower(strings.TrimSpace(pbs.ConnectionHealth))
	return status == "offline" || health == "error" || health == "failed" || health == "unhealthy"
}

func (m *Manager) clearPBSMetricAlerts(pbsID string) {
	if strings.TrimSpace(pbsID) == "" {
		return
	}

	m.clearAlert(canonicalMetricStateID(pbsID, "cpu"))
	m.clearAlert(canonicalMetricStateID(pbsID, "memory"))
}

// CheckPBS checks PBS instance metrics against thresholds
func (m *Manager) CheckPBS(pbs models.PBSInstance) {
	m.mu.RLock()
	if !m.config.Enabled {
		m.mu.RUnlock()
		m.interruptAllRunsWhileDisabled()
		return
	}
	if allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("pbs"); allDisabled {
		m.mu.RUnlock()
		m.clearDisabledPBSAlerts(pbs, "all PBS alerts disabled", zerolog.InfoLevel)
		return
	}

	thresholds := m.resolveResourceThresholds("pbs", pbs.ID)
	_, disablePBSOffline := m.alertPolicyTypeSwitchesNoLock("pbs")
	m.mu.RUnlock()

	// Check override disable BEFORE offline detection to prevent spurious notifications
	if thresholds.Disabled {
		m.clearDisabledPBSAlerts(pbs, "PBS has alerts disabled", zerolog.DebugLevel)
		return
	}

	pbsOffline := isPBSOffline(pbs)

	if disablePBSOffline || thresholds.DisableConnectivity {
		// Clear pending offline confirmations and any existing offline alert
		// without suppressing online metric evaluation or offline metric clearing.
		m.clearDisabledSpecAlert(pbs.ID, canonicalConnectivitySpecID(pbs.ID), canonicalConnectivityStateID(pbs.ID), "pbs offline disabled")
	} else {
		// Check if PBS is offline first (similar to nodes)
		if pbsOffline {
			m.checkPBSOfflineWithThresholds(pbs, thresholds)
		} else {
			// Clear any existing offline alert if PBS is back online
			m.clearPBSOfflineAlert(pbs)
		}
	}

	// When PBS is offline/unhealthy, interrupt pending sustained-for metric
	// runs and clear stale metric alerts immediately so an outage never counts
	// toward a sustained-for timer on reconnect.
	if pbsOffline {
		metrics := []string{"cpu", "memory"}
		m.mu.Lock()
		intentChanged := false
		for _, metric := range metrics {
			intentChanged = m.interruptMetricRunNoLock(pbs.ID, canonicalMetricSpecID(pbs.ID, metric), canonicalMetricStateID(pbs.ID, metric)) || intentChanged
		}
		m.mu.Unlock()
		if intentChanged {
			m.saveActiveAlertsAsync("pbs offline")
		}
		m.clearPBSMetricAlerts(pbs.ID)
		return
	}

	input := &UnifiedResourceInput{
		ID:       pbs.ID,
		Type:     "pbs",
		Name:     pbs.Name,
		Node:     pbs.Host,
		Instance: pbs.Name,
	}
	// Endpoint failure is a missing observation, not merely a pause in metric
	// evaluation. Let the shared evaluator interrupt activation/recovery runs
	// and intent grace without changing an open alert's trusted evidence.
	// Connectivity above and full-outage precedence remain independent.
	if !pbs.NodeMetricsUnavailable {
		// PBS polling retains the native capacity ratio. Evaluate in the
		// same percentage points as History and the canonical PBS resource,
		// while keeping already-normalized inputs and validation intact.
		cpuPercent := pbs.CPU
		if cpuPercent > 0 && cpuPercent <= 1 {
			cpuPercent *= 100
		}
		input.CPU = &UnifiedResourceMetric{Percent: cpuPercent}
		input.Memory = &UnifiedResourceMetric{Percent: pbs.Memory}
	}
	m.evaluateUnifiedMetrics(input, thresholds, nil)
}

func (m *Manager) clearDisabledPBSAlerts(pbs models.PBSInstance, reason string, level zerolog.Level) {
	m.clearAlertsDisabledByPolicy([]policyAlertClear{
		{stateID: canonicalMetricStateID(pbs.ID, "cpu"), label: "CPU"},
		{stateID: canonicalMetricStateID(pbs.ID, "memory"), label: "Memory"},
		{stateID: canonicalConnectivityStateID(pbs.ID), label: "offline"},
	}, "pbs", pbs.Name, reason, level)
	m.forgetMetricsAndConnectivity(pbs.ID, []string{"cpu", "memory"}, reason)
}

// checkPBSOffline creates an alert for offline PBS instances
func (m *Manager) checkPBSOffline(pbs models.PBSInstance) {
	m.mu.RLock()
	thresholds := m.resolveResourceThresholds("pbs", pbs.ID)
	m.mu.RUnlock()
	m.checkPBSOfflineWithThresholds(pbs, thresholds)
}

// checkPBSOfflineWithThresholds evaluates one observation against the policy
// snapshot CheckPBS resolved when that observation began. A concurrent config
// update applies to the next observation instead of changing eligibility
// between this observation's pre-dispatch gate and lifecycle evaluation.
func (m *Manager) checkPBSOfflineWithThresholds(pbs models.PBSInstance, thresholds ThresholdConfig) {
	spec, err := buildCanonicalConnectivitySpec(pbs.ID, pbs.Name, unifiedresources.ResourceTypePBS, AlertLevelCritical, 3, thresholds.Disabled || thresholds.DisableConnectivity)
	if err != nil {
		log.Warn().
			Err(err).
			Str("pbs", pbs.Name).
			Str("pbsID", pbs.ID).
			Msg("Skipping invalid canonical PBS connectivity spec")
		return
	}

	_, _ = m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec:         spec,
		Evidence:     alertspecs.AlertEvidence{ObservedAt: time.Now(), Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false}},
		AlertID:      fmt.Sprintf("pbs-offline-%s", pbs.ID),
		AlertType:    "offline",
		ResourceID:   pbs.ID,
		ResourceName: pbs.Name,
		Node:         pbs.Host,
		Instance:     pbs.Name,
		Message:      fmt.Sprintf("PBS instance %s is offline", pbs.Name),
		Summary:      "Offline",
		Metadata: map[string]interface{}{
			"resourceType":     "pbs",
			"status":           pbs.Status,
			"connectionHealth": pbs.ConnectionHealth,
		},
		RateLimit:     true,
		DispatchAsync: true,
	})
}

// clearPBSOfflineAlert removes offline alert when PBS comes back online
func (m *Manager) clearPBSOfflineAlert(pbs models.PBSInstance) {
	m.clearResourceOfflineAlert(pbs.ID, pbs.Name, pbs.Host, "PBS", offlineRecoveryConfirmationsDefault)
}

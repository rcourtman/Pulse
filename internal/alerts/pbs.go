package alerts

import (
	"fmt"
	"regexp"
	"slices"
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

const (
	pbsDatastoreStateIncident = "pbs_datastore_state"
	pbsDatastoreErrorIncident = "pbs_datastore_error"
	// notifiedDatastoresKey names the datastores a server's datastore alert was
	// about when it was last sent. A datastore that fails later is not among
	// them, so its own offline alert still tells about it.
	notifiedDatastoresKey = "notifiedDatastores"
)

// failedPBSReadPattern finds the reads a degraded PBS connection reports.
var failedPBSReadPattern = regexp.MustCompile(`(\w+) failed on PBS`)

func isPBSServerIncident(alert *Alert, code string) bool {
	return alert != nil && alert.Type == "backup-posture-incident" && alertMetadataString(alert, "incidentCode") == code
}

// metadataStringList reads a list that is []interface{} once restored from disk.
func metadataStringList(alert *Alert, key string) []string {
	switch values := alert.Metadata[key].(type) {
	case []string:
		return values
	case []interface{}:
		list := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok {
				list = append(list, text)
			}
		}
		return list
	}
	return nil
}

// carryNotifiedPBSDatastores keeps notifiedDatastoresKey on the replacement
// metadata of a server's datastore alert. A message is sent when the alert
// opens and when it becomes critical, and names every datastore affected then.
func carryNotifiedPBSDatastores(alert, existing *Alert) {
	if !isPBSServerIncident(alert, pbsDatastoreStateIncident) {
		return
	}
	notified := slices.Clone(metadataStringList(alert, "affectedDatastores"))
	if existing != nil && (existing.Level == alert.Level || alert.Level != AlertLevelCritical) {
		told := metadataStringList(existing, notifiedDatastoresKey)
		notified = slices.DeleteFunc(notified, func(name string) bool { return !slices.Contains(told, name) })
	}
	alert.Metadata[notifiedDatastoresKey] = notified
}

// pbsDatastoreFailureToldNoLock reports whether an open critical alert of the
// PBS server already told about this datastore, or about any one when datastore
// is empty. Callers hold m.mu.
func (m *Manager) pbsDatastoreFailureToldNoLock(server, datastore string) bool {
	nativeID := "pbs-instance:" + server + ":" + pbsDatastoreStateIncident
	for _, alert := range m.activeAlerts {
		if !isPBSServerIncident(alert, pbsDatastoreStateIncident) || alert.Level != AlertLevelCritical ||
			alertMetadataString(alert, "incidentNativeID") != nativeID {
			continue
		}
		told := metadataStringList(alert, notifiedDatastoresKey)
		return len(told) > 0 && (datastore == "" || slices.Contains(told, datastore))
	}
	return false
}

// pbsDatastoreOfflineIsRepeat reports whether a datastore's offline alert would
// only repeat what its server's alert already said. An open one is kept.
func (m *Manager) pbsDatastoreOfflineIsRepeat(storage models.Storage) bool {
	server, isPBS := strings.CutPrefix(storage.Instance, "pbs-")
	if !isPBS || storage.Type != "pbs" {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return !m.hasActiveAlertNoLock(canonicalConnectivityStateID(storage.ID)) && m.pbsDatastoreFailureToldNoLock(server, storage.Name)
}

// pbsConnectionDegradedIsRepeat reports whether a PBS connection is degraded
// only because a datastore cannot be read, which its server's alert or the
// datastore's own offline alert already said. An open connection alert is kept.
func (m *Manager) pbsConnectionDegradedIsRepeat(snap ConnectionSnapshot) bool {
	if snap.Type != ConnectionTypePBS || snap.State != ConnectionStateDegraded {
		return false
	}
	datastoreRead := false
	for _, read := range failedPBSReadPattern.FindAllStringSubmatch(snap.StateReason, -1) {
		switch read[1] {
		case "pbs_datastore_status":
			datastoreRead = true
		case "pbs_namespace_discovery":
		default:
			return false
		}
	}
	if !datastoreRead {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.hasActiveAlertNoLock(canonicalDiscreteStateStateID(snap.ID, connectionDegradedStateKey)) {
		return false
	}
	if m.pbsDatastoreFailureToldNoLock(snap.Name, "") {
		return true
	}
	for _, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "offline" && alert.Instance == "pbs-"+snap.Name && alertMetadataResourceType(alert) == "storage" {
			return true
		}
	}
	return false
}

// dropRepeatedPBSDatastoreErrorsNoLock removes a server's datastore error
// incident when its datastore state incident names the same datastores. An
// error incident that is already open is kept, so it does not read as resolved.
// Callers hold m.mu.
func (m *Manager) dropRepeatedPBSDatastoreErrorsNoLock(desired map[string]*Alert) {
	for key, alert := range desired {
		if !isPBSServerIncident(alert, pbsDatastoreErrorIncident) || m.hasActiveAlertNoLock(key) {
			continue
		}
		for _, state := range desired {
			if !isPBSServerIncident(state, pbsDatastoreStateIncident) || state.ResourceID != alert.ResourceID {
				continue
			}
			down := metadataStringList(state, "affectedDatastores")
			if !slices.ContainsFunc(metadataStringList(alert, "affectedDatastores"), func(name string) bool { return !slices.Contains(down, name) }) {
				delete(desired, key)
			}
			break
		}
	}
}

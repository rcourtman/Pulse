package alerts

import (
	"strings"
	"time"
)

// kubernetesAbsenceConfirmations is how many reports in a row must leave a pod
// or node out before its alert closes. Agents report only pods with problems by
// default, and a restarting pod can look healthy for a moment.
const kubernetesAbsenceConfirmations = 3

const kubernetesConnectionPrefix = "kubernetes:"

type kubernetesAbsence struct {
	reports  int
	lastSeen time.Time
}

// KubernetesClusterReport describes the latest report behind an inventory.
type KubernetesClusterReport struct {
	Name string
	// ObservedAt is when the report arrived, or zero while it is not known
	// whether the lists below were complete. Such a pass changes no count.
	ObservedAt time.Time
	// PodsComplete and NodesComplete tell whether an object missing from the
	// report really was missing from what the agent looked at.
	PodsComplete  bool
	NodesComplete bool
}

// KubernetesInventory is what Pulse knows about Kubernetes objects.
type KubernetesInventory struct {
	// Resources maps each resource ID to its cluster ID.
	Resources map[string]string
	// Clusters holds the reporting clusters by ID.
	Clusters map[string]KubernetesClusterReport
	// Removed maps the ID of each cluster removed from Pulse to its name.
	Removed map[string]string
}

// clusterID returns the cluster an alert belongs to. An alert saved without one
// by an older version is matched by name, if just one cluster has that name.
func (i KubernetesInventory) clusterID(alert *Alert) string {
	if id, ok := strings.CutPrefix(alert.Connection, kubernetesConnectionPrefix); ok {
		return id
	}
	match := ""
	matches := 0
	for id, report := range i.Clusters {
		if report.Name == alert.Instance {
			match, matches = id, matches+1
		}
	}
	for id, name := range i.Removed {
		if _, reporting := i.Clusters[id]; !reporting && name == alert.Instance {
			match, matches = id, matches+1
		}
	}
	if matches != 1 {
		return ""
	}
	return match
}

func isKubernetesAlert(alert *Alert) bool {
	return alert != nil && metadataStringValue(alert.Metadata, alertPlatformTypeKey) == unifiedAlertPlatformType("pod")
}

// HasKubernetesAlerts reports whether any alert is about a Kubernetes object.
func (m *Manager) HasKubernetesAlerts() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, alert := range m.activeAlerts {
		if isKubernetesAlert(alert) {
			return true
		}
	}
	return false
}

// ReconcileKubernetesAlerts closes the alerts of pods and nodes that are gone
// from their cluster, and of clusters that were removed from Pulse. Nothing
// evaluates those again, so they would otherwise stay open.
func (m *Manager) ReconcileKubernetesAlerts(inventory KubernetesInventory) {
	closing := make(map[string]AlertResolutionReason)
	recorded := false

	m.mu.Lock()
	// Rebuilt from the open alerts, so a closed one leaves no count behind.
	absences := make(map[string]kubernetesAbsence)
	for storageKey, alert := range m.activeAlerts {
		if !isKubernetesAlert(alert) {
			continue
		}
		alertID := effectiveAlertID(alert, storageKey)
		if clusterID, present := inventory.Resources[alert.ResourceID]; present {
			if connection := kubernetesConnectionPrefix + clusterID; alert.Connection != connection {
				alert.Connection = connection
				recorded = true
			}
			continue
		}
		clusterID := inventory.clusterID(alert)
		if clusterID == "" {
			continue
		}
		report, reporting := inventory.Clusters[clusterID]
		if !reporting {
			if _, removed := inventory.Removed[clusterID]; removed {
				closing[alertID] = AlertResolutionKubernetesClusterRemoved
			}
			continue
		}

		absence, counting := m.kubernetesAbsences[alertID]
		if report.ObservedAt.IsZero() {
			if counting {
				absences[alertID] = absence
			}
			continue
		}

		complete := false
		switch alertMetadataResourceType(alert) {
		case strings.ToLower(unifiedAlertType("pod")):
			complete = report.PodsComplete
		case strings.ToLower(unifiedAlertType("k8s-node")):
			complete = report.NodesComplete
		}
		if !complete {
			continue
		}
		if report.ObservedAt.After(absence.lastSeen) {
			absence.reports++
			absence.lastSeen = report.ObservedAt
		}
		if absence.reports >= kubernetesAbsenceConfirmations {
			closing[alertID] = AlertResolutionKubernetesGone
			continue
		}
		absences[alertID] = absence
	}
	m.kubernetesAbsences = absences
	m.mu.Unlock()

	for alertID, reason := range closing {
		m.clearAlertWithResolution(alertID, &AlertResolution{Reason: reason})
	}
	if recorded || len(closing) > 0 {
		m.saveActiveAlertsAsync("kubernetes inventory")
	}
}

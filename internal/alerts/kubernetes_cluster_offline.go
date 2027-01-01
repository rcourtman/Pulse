package alerts

import (
	"fmt"
	"slices"
	"strings"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog/log"
)

// SilentKubernetesCluster is a cluster whose agent stopped reporting.
type SilentKubernetesCluster struct {
	ID   string
	Name string
	// HostAgents holds the IDs of the agents on the cluster's machines that went
	// quiet together with it. An offline alert of one covers the cluster too.
	HostAgents []string
	// HostAgentsPending is set while it is too early to tell whether such an
	// agent is gone.
	HostAgentsPending bool
}

// KubernetesClusterResourceID builds the reference of a cluster's own alerts. It
// is the ID of the cluster's resource, so links and overrides find it.
func KubernetesClusterResourceID(clusterID string) string {
	clusterID = strings.TrimSpace(clusterID)
	if clusterID == "" {
		return ""
	}
	return unifiedresources.SourceSpecificID(unifiedresources.ResourceTypeK8sCluster, unifiedresources.SourceK8s, clusterID)
}

// HandleKubernetesClusterOnline clears offline tracking and the offline alert of
// a cluster that reports.
func (m *Manager) HandleKubernetesClusterOnline(clusterID string) {
	if resourceID := KubernetesClusterResourceID(clusterID); resourceID != "" {
		m.clearOnlineConnectivityAlert(resourceID, "kubernetes cluster offline intent cleared")
	}
}

// HandleKubernetesClusterUnwatched closes the offline alert of a cluster that was
// removed, hidden or is being uninstalled. That is not a recovery.
func (m *Manager) HandleKubernetesClusterUnwatched(clusterID string, reason AlertResolutionReason) {
	resourceID := KubernetesClusterResourceID(clusterID)
	if resourceID == "" {
		return
	}
	m.clearDisabledSpecAlertWithResolution(resourceID, canonicalConnectivitySpecID(resourceID),
		canonicalConnectivityStateID(resourceID), &AlertResolution{Reason: reason}, "kubernetes cluster not watched")
}

// HoldSilentKubernetesClusterAlerts keeps the open alerts of a cluster that isn't
// reporting. Nothing checks its pods and nodes, but silence is no reason to close
// their alerts. What is turned off still ages out.
func (m *Manager) HoldSilentKubernetesClusterAlerts(clusterID string) {
	resourceID := KubernetesClusterResourceID(clusterID)
	if resourceID == "" {
		return
	}
	m.mu.RLock()
	allDisabled := !m.config.Enabled || m.config.DisableAllKubernetes
	offlineDisabled := m.kubernetesClusterOfflineDisabledNoLock(resourceID)
	m.mu.RUnlock()
	if allDisabled {
		return
	}
	connection := kubernetesConnectionPrefix + strings.TrimSpace(clusterID)
	m.holdAlerts(func(alert *Alert) bool {
		if !isKubernetesAlert(alert) {
			return false
		}
		if alert.ResourceID == resourceID && isConnectivityAlert(alert) {
			return !offlineDisabled
		}
		return alert.Connection == connection
	})
}

func (m *Manager) kubernetesClusterOfflineDisabledNoLock(resourceID string) bool {
	policy := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "k8s-cluster", ResourceID: resourceID})
	return policy.AllDisabled || policy.OfflineDisabled || policy.Thresholds.Disabled || policy.Thresholds.DisableConnectivity
}

// hostAgentOfflineNoLock reports whether an agent has an offline alert, or has
// one waiting for confirmation or its grace period.
func (m *Manager) hostAgentOfflineNoLock(agentID string) bool {
	resourceID := hostResourceID(agentID)
	if m.hasActiveAlertNoLock(canonicalConnectivityStateID(resourceID)) {
		return true
	}
	_, pending := m.core.Incident(resourceID, canonicalConnectivitySpecID(resourceID))
	return pending
}

// HandleKubernetesClusterOffline raises an alert when a cluster stops reporting.
func (m *Manager) HandleKubernetesClusterOffline(cluster SilentKubernetesCluster) {
	resourceID := KubernetesClusterResourceID(cluster.ID)
	if resourceID == "" {
		return
	}
	alertID := canonicalConnectivityStateID(resourceID)

	m.mu.RLock()
	enabled := m.config.Enabled
	disabled := m.kubernetesClusterOfflineDisabledNoLock(resourceID)
	open := m.hasActiveAlertNoLock(alertID)
	explained := cluster.HostAgentsPending || slices.ContainsFunc(cluster.HostAgents, m.hostAgentOfflineNoLock)
	m.mu.RUnlock()
	if !enabled {
		m.interruptAllRunsWhileDisabled()
		return
	}

	m.HoldSilentKubernetesClusterAlerts(cluster.ID)

	if disabled {
		m.clearDisabledSpecAlert(resourceID, canonicalConnectivitySpecID(resourceID), alertID, "kubernetes cluster offline disabled")
		return
	}
	if explained && !open {
		// The machine's alert tells of this outage. Confirmation starts over if
		// the machine returns and the cluster doesn't.
		m.clearOnlineConnectivityAlert(resourceID, "kubernetes cluster offline explained by its machine")
		return
	}

	spec, err := buildCanonicalConnectivitySpec(resourceID, cluster.Name, unifiedresources.ResourceTypeK8sCluster, AlertLevelCritical, 3, false)
	if err != nil {
		log.Warn().Err(err).Str("cluster", cluster.Name).Str("k8sClusterID", cluster.ID).
			Msg("Skipping invalid canonical kubernetes cluster connectivity spec")
		return
	}
	m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec:                 spec,
		Evidence:             alertspecs.AlertEvidence{ObservedAt: m.policyNow(), Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false}},
		PolicyDisabledNoLock: func() bool { return m.kubernetesClusterOfflineDisabledNoLock(resourceID) },
		AlertID:              alertID,
		AlertType:            "offline",
		ResourceID:           resourceID,
		ResourceName:         cluster.Name,
		Node:                 cluster.Name,
		Instance:             cluster.Name,
		// Pulse only knows that the reports stopped. The cluster may still run.
		Message: fmt.Sprintf("Kubernetes cluster '%s' stopped reporting", cluster.Name),
		Summary: "Stopped reporting",
		Metadata: map[string]interface{}{
			"resourceType":       "k8s-cluster",
			alertPlatformTypeKey: unifiedAlertPlatformType("k8s-cluster"),
			"clusterId":          cluster.ID,
			"clusterName":        cluster.Name,
		},
		AddToRecent:  true,
		AddToHistory: true,
		RateLimit:    true,
	})
}

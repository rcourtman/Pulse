package monitoring

import (
	"slices"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/mock"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// sameOutageSpread is how far apart a cluster and an agent on one of its machines
// can go quiet and still count as one outage.
const sameOutageSpread = 5 * time.Minute

// evaluateKubernetesClusterAlerts alerts on clusters that stopped reporting,
// including those not heard since Pulse started.
func (m *Monitor) evaluateKubernetesClusterAlerts(clusters []models.KubernetesAgentLiveness, now time.Time) {
	if m.alertManager == nil || mock.IsMockEnabled() {
		return
	}
	listed := make(map[string]struct{}, len(clusters))
	reporting := make(map[string]struct{}, len(clusters))
	var hosts map[string]hostAgentReport
	offline := func(id, name string, hostAgents []string, lastSeen time.Time) {
		if hosts == nil {
			hosts = m.hostAgentReports()
		}
		silent := alerts.SilentKubernetesCluster{ID: id, Name: name}
		for _, hostID := range hostAgents {
			host, known := hosts[hostID]
			if !known || host.lastSeen.Sub(lastSeen).Abs() > sameOutageSpread {
				continue
			}
			silent.HostAgents = append(silent.HostAgents, hostID)
			// An agent's own window is longer than a cluster's. Two missed
			// reports show that it may be gone too. After a restart it gets a
			// whole window to report.
			silence := now.Sub(host.lastSeen)
			if (silence > 2*host.interval && silence <= host.window) ||
				(host.lastSeen.Before(m.startTime) && now.Sub(m.startTime) <= host.window) {
				silent.HostAgentsPending = true
			}
		}
		m.alertManager.HandleKubernetesClusterOffline(silent)
	}

	for _, cluster := range clusters {
		listed[cluster.ID] = struct{}{}
		switch {
		case cluster.Unwatched:
			m.alertManager.HandleKubernetesClusterUnwatched(cluster.ID, alerts.AlertResolutionNoLongerMonitored)
			if !cluster.Current {
				m.alertManager.HoldSilentKubernetesClusterAlerts(cluster.ID)
			}
		case cluster.Current:
			reporting[cluster.Name] = struct{}{}
			m.alertManager.HandleKubernetesClusterOnline(cluster.ID)
		default:
			saved, _ := m.kubernetesReportOwnerStore.Get(cluster.ID)
			offline(cluster.ID, cluster.Name, saved.HostAgents, cluster.LastSeen)
		}
	}

	for _, saved := range m.kubernetesReportOwnerStore.Named() {
		if _, known := listed[saved.HostID]; known || now.Sub(saved.LastReceivedAt) > unreportedDockerHostRetention {
			continue
		}
		// A reinstalled agent can report its cluster under a new ID.
		if _, known := reporting[saved.Name]; known {
			continue
		}
		// The silence may be Pulse's own: it was not running to hear a report.
		if window := kubernetesAgentReportLease.Window(saved.IntervalSeconds); now.Sub(saved.LastReceivedAt) <= window || now.Sub(m.startTime) <= window {
			continue
		}
		offline(saved.HostID, saved.Name, saved.HostAgents, saved.LastReceivedAt)
	}
}

type hostAgentReport struct {
	lastSeen         time.Time
	interval, window time.Duration
}

// hostAgentReports returns when each host agent last reported, including those
// not heard since Pulse started.
func (m *Monitor) hostAgentReports() map[string]hostAgentReport {
	reports := make(map[string]hostAgentReport)
	add := func(id string, lastSeen time.Time, intervalSeconds int) {
		window := hostAgentHealthWindow(intervalSeconds)
		reports[id] = hostAgentReport{
			lastSeen: lastSeen,
			window:   window,
			interval: window / hostOfflineGraceMultiplier,
		}
	}
	for _, entry := range m.hostContinuityEntriesForAlerts() {
		add(entry.HostID, entry.LastSeen, entry.IntervalSeconds)
	}
	for id, host := range m.state.HostAgentHeartbeats() {
		add(id, host.LastSeen, host.IntervalSeconds)
	}
	return reports
}

// hostAgentsOfKubernetesCluster returns the IDs of the host agents on the
// cluster's nodes, and of the one in the same process as the cluster's agent,
// which can run outside the cluster.
func (m *Monitor) hostAgentsOfKubernetesCluster(cluster models.KubernetesCluster) []string {
	ids := unifiedresources.HostAgentsOnKubernetesNodes(cluster, m.state.GetHosts())
	for _, entry := range m.hostContinuityEntriesForAlerts() {
		if sameAgent(entry, cluster) && !slices.Contains(ids, entry.HostID) {
			ids = append(ids, entry.HostID)
		}
	}
	return ids
}

func sameAgent(entry config.HostContinuityEntry, cluster models.KubernetesCluster) bool {
	agentID := strings.TrimSpace(cluster.AgentID)
	return agentID != "" && entry.TokenID == cluster.TokenID &&
		(entry.AgentReportedID == agentID || entry.MachineID == agentID || entry.HostID == agentID)
}

// stopAwaitingKubernetesCluster closes the offline alert of a cluster that is
// being uninstalled, and keeps a restart from raising it again.
func (m *Monitor) stopAwaitingKubernetesCluster(clusterID string) {
	if saved, known := m.kubernetesReportOwnerStore.Get(clusterID); known {
		saved.Name, saved.HostAgents = "", nil
		_ = m.kubernetesReportOwnerStore.Upsert(saved)
	}
	if m.alertManager != nil {
		m.alertManager.HandleKubernetesClusterUnwatched(clusterID, alerts.AlertResolutionNoLongerMonitored)
	}
}

package monitoring

import (
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// syncAlertsToState copies the latest alert manager data into the shared state snapshot.
// This keeps WebSocket broadcasts aligned with in-memory acknowledgement updates.
func (m *Monitor) syncAlertsToState() {
	m.projectAlertState(true)
}

// Periodic polling still prunes and copies alert state, but need not log the
// same acknowledged and resolved snapshots on every cycle. Those messages
// can block both poll-cycle slots at a slow Debug sink. Keep the diagnostics
// on explicit syncs and keep the Docker prune diagnostic on actual changes.
func (m *Monitor) projectAlertState(logSnapshot bool) {
	if m.pruneStaleDockerAlerts() {
		if logging.IsLevelEnabled(zerolog.DebugLevel) {
			log.Debug().Msg("pruned stale docker alerts during sync")
		}
	}

	modelAlerts := m.activeAlertsSnapshot()
	if logSnapshot && logging.IsLevelEnabled(zerolog.DebugLevel) {
		for _, alert := range modelAlerts {
			if alert.Acknowledged {
				log.Debug().Str("alertID", alert.ID).Interface("ackTime", alert.AckTime).Msg("syncing acknowledged alert")
			}
		}
	}
	m.state.UpdateActiveAlerts(modelAlerts)

	recentlyResolved := m.alertManager.GetRecentlyResolved()
	if logSnapshot && len(recentlyResolved) > 0 && logging.IsLevelEnabled(zerolog.DebugLevel) {
		log.Debug().Int("count", len(recentlyResolved)).Msg("syncing recently resolved alerts")
	}
	m.state.UpdateRecentlyResolved(recentlyResolved)
}

// SyncAlertState is the exported wrapper used by APIs that mutate alerts outside the poll loop.
func (m *Monitor) SyncAlertState() {
	m.syncAlertsToState()
}

func (m *Monitor) activeAlertsSnapshot() []models.Alert {
	if m == nil {
		return nil
	}
	if m.alertManager == nil {
		if m.state == nil {
			return nil
		}
		return m.state.GetSnapshot().ActiveAlerts
	}

	activeAlerts := m.alertManager.GetActiveAlerts()
	modelAlerts := make([]models.Alert, 0, len(activeAlerts))
	for _, alert := range activeAlerts {
		modelAlerts = append(modelAlerts, models.Alert{
			ID:              alert.ID,
			Type:            alert.Type,
			Level:           string(alert.Level),
			ResourceID:      alert.ResourceID,
			ResourceName:    alert.ResourceName,
			Node:            alert.Node,
			NodeDisplayName: alert.NodeDisplayName,
			Instance:        alert.Instance,
			Message:         alert.Message,
			Summary:         alert.Summary,
			Value:           alert.Value,
			Threshold:       alert.Threshold,
			StartTime:       alert.StartTime,
			Acknowledged:    alert.Acknowledged,
			AckTime:         alert.AckTime,
			AckUser:         alert.AckUser,
			// GetActiveAlerts returns deep clones, so the map and the live
			// metric status are already private.
			Metadata:     alert.Metadata,
			MetricStatus: alert.MetricStatus,
		})
	}
	return modelAlerts
}

func (m *Monitor) recentlyResolvedAlertsSnapshot() []models.ResolvedAlert {
	if m == nil {
		return nil
	}
	if m.alertManager == nil {
		if m.state == nil {
			return nil
		}
		return m.state.GetSnapshot().RecentlyResolved
	}

	return m.alertManager.GetRecentlyResolved()
}

// syncUnifiedResourceAlertsToState evaluates resources read under scope. A
// mock-mode flip since that read refuses every remaining step, so a snapshot
// of the mode the monitor left can neither open or resolve alerts nor rewrite
// persisted identities and links in the mode it entered.
func (m *Monitor) syncUnifiedResourceAlertsToState(resources []unifiedresources.Resource, scope mockModeScope) {
	if m == nil || m.alertManager == nil {
		return
	}

	// Alert intent resolves through the published registry with saved hosts
	// overlaid, under the alert manager's lock. Build that overlay for the new
	// generation here, outside the lock, so its lookups need not.
	m.operatorIntentIdentity.Load().refresh()

	// Resource publication can make persisted canonical policy resolvable for
	// restored native-ID alerts that preceded the first observation at startup.
	scope.run(func() { m.alertManager.ReconcileOperatorIntentState() })
	scope.run(func() { m.migrateAlertIdentities(resources) })
	scope.run(func() { m.migrateAvailabilityLinksToCanonicalIDs(resources) })

	// Metrics go one resource per fenced call, as
	// CheckUnifiedResourceMetricsWithCapacityTrends would iterate them, so a
	// mode change waits for one resource's evaluation rather than the estate's.
	capacityTrends := m.unifiedStorageCapacityTrends(resources, time.Now())
	for _, resource := range resources {
		input, ok := alerts.UnifiedResourceInputFromResource(resource)
		if !ok {
			continue
		}
		scope.run(func() { m.alertManager.CheckUnifiedResourceWithCapacityTrend(input, capacityTrends[input.ID]) })
	}
	m.closeAlertsOfGoneKubernetesObjects(resources, scope)
	scope.run(func() { m.alertManager.SyncPackageUpdateAlerts(resources) })
	scope.run(func() { m.alertManager.SyncUnifiedResourceIncidents(resources) })
	m.syncAlertsToState()
}

// kubernetesDefaultPodLimit is how many pods an agent reports by default. An
// older agent does not say that it left pods out, so a list of exactly this
// length counts as cut off.
const kubernetesDefaultPodLimit = 200

// closeAlertsOfGoneKubernetesObjects tells the alert manager which clusters'
// inventories resources holds, so that alerts about pods and nodes those no
// longer contain, or about clusters that were removed from Pulse, can close.
func (m *Monitor) closeAlertsOfGoneKubernetesObjects(resources []unifiedresources.Resource, scope mockModeScope) {
	if m.state == nil || !m.alertManager.HasKubernetesAlerts() {
		return
	}
	inventory := alerts.KubernetesInventory{Resources: make(map[string]string), Removed: make(map[string]string)}
	reports := make(map[string]alerts.KubernetesClusterReport)
	hasNodes := make(map[string]bool)
	for i := range resources {
		data := resources[i].Kubernetes
		if data == nil || data.ClusterID == "" {
			continue
		}
		inventory.Resources[unifiedresources.CanonicalResourceID(resources[i].ID)] = data.ClusterID
		if data.NodeUID != "" {
			hasNodes[data.ClusterID] = true
		}
		if resources[i].Type == unifiedresources.ResourceTypeK8sCluster {
			reports[data.ClusterID] = alerts.KubernetesClusterReport{Name: data.ClusterName, ObservedAt: resources[i].LastSeen}
		}
	}
	for _, cluster := range m.state.GetKubernetesClusters() {
		report, ok := reports[cluster.ID]
		if !ok {
			continue
		}
		// The state can already hold a newer report than resources does, and
		// what that one left out says nothing about this one.
		if !report.ObservedAt.Equal(cluster.LastSeen) {
			report.ObservedAt = time.Time{}
		}
		report.PodsComplete = !cluster.PodsTruncated
		// Every cluster has nodes, so a list without any was not read.
		report.NodesComplete = hasNodes[cluster.ID]
		reports[cluster.ID] = report
	}
	inventory.Clusters = reports
	for _, cluster := range m.state.GetRemovedKubernetesClusters() {
		name := cluster.DisplayName
		if name == "" {
			name = cluster.Name
		}
		inventory.Removed[cluster.ID] = name
	}
	scope.run(func() { m.alertManager.ReconcileKubernetesAlerts(inventory) })
}

// repeatedFailureLogInterval spaces messages about a lasting failure that every
// poll or request meets again.
const repeatedFailureLogInterval = 10 * time.Minute

// migrateAlertIdentities persists the alert identity migration that resources
// make resolvable.
func (m *Monitor) migrateAlertIdentities(resources []unifiedresources.Resource) {
	config := m.alertManager.GetConfig()
	migrationPlan := alerts.PlanAlertIdentityMigration(config, resources)
	if migrationPlan.UnsupportedVersion {
		log.Warn().
			Int("configVersion", migrationPlan.FromVersion).
			Int("supportedVersion", alerts.CurrentAlertIdentitySchemaVersion).
			Msg("alert identity config uses a newer schema; leaving persisted identities untouched")
	} else if alerts.ApplyAlertIdentityMigration(&config, migrationPlan) {
		if m.configPersist == nil {
			log.Warn().
				Int("fromVersion", migrationPlan.FromVersion).
				Int("toVersion", migrationPlan.ToVersion).
				Int("removedOverrides", len(migrationPlan.RemovedOverrideKeys)).
				Int("addedOverrides", len(migrationPlan.AddedOverrideKeys)).
				Int("deferredOverrides", len(migrationPlan.Deferred)).
				Msg("cannot persist planned alert identity migration without config persistence")
		} else if err := m.configPersist.SaveAlertConfig(config); err != nil {
			// Every poll tries again until the file can be written. The error
			// names a new temporary file each time, so it is not in the key.
			if logging.FirstWithin(repeatedFailureLogInterval, "alert identity migration "+m.configPersist.DataDir()) {
				log.Error().
					Err(err).
					Int("fromVersion", migrationPlan.FromVersion).
					Int("toVersion", migrationPlan.ToVersion).
					Msg("failed to persist planned alert identity migration")
			}
		} else {
			m.alertManager.UpdateConfig(config)
			log.Info().
				Int("fromVersion", migrationPlan.FromVersion).
				Int("toVersion", migrationPlan.ToVersion).
				Int("removedOverrides", len(migrationPlan.RemovedOverrideKeys)).
				Int("addedOverrides", len(migrationPlan.AddedOverrideKeys)).
				Int("deferredOverrides", len(migrationPlan.Deferred)).
				Msg("persisted alert identity migration plan")
		}
	}
}

// pruneStaleDockerAlerts removes Docker alerts of hosts that were removed from
// Pulse. A host that is only missing from state is not one of them: after a
// restart or a reload every host is, until its agent reports, and the alerts of
// one whose agent died must not close as recovered.
func (m *Monitor) pruneStaleDockerAlerts() bool {
	// Do not build an inventory view or scan Docker hosts just to decide
	// that non-Docker alerts don't need orphan cleanup.
	if !m.alertManager.HasDockerAlertCleanupCandidates() {
		return false
	}

	// The inventory is the fixture read view in mock mode. A prune that read
	// it must not remove Docker alerts the other mode raised after a switch.
	// Only the hosts' IDs matter, so the view may predate the last metric ticks.
	scope := m.mockModeFence.begin()
	readState := m.currentModeStructureReadState()
	if readState == nil {
		return false
	}

	hosts := readState.DockerHosts()
	knownHosts := make(map[string]struct{}, len(hosts)*2)
	for _, host := range hosts {
		hostID := strings.TrimSpace(host.ID())
		if hostID != "" {
			knownHosts[hostID] = struct{}{}
		}
		if sourceID := strings.TrimSpace(host.HostSourceID()); sourceID != "" {
			knownHosts[sourceID] = struct{}{}
		}
	}

	cleared := false
	for _, host := range m.alertManager.OrphanedDockerAlertHosts(knownHosts) {
		if !m.dockerHostWasRemoved(host.ID) {
			continue
		}
		if !scope.run(func() { m.alertManager.HandleDockerHostRemoved(host) }) {
			return cleared
		}
		cleared = true
	}

	return cleared
}

// dockerHostWasRemoved reports whether someone removed this Docker host, or the
// machine whose agent reported it.
func (m *Monitor) dockerHostWasRemoved(hostID string) bool {
	if _, _, removed := m.lookupRemovedDockerHost([]string{hostID}); removed {
		return true
	}
	_, removed := m.lookupRemovedHostAgent(hostID, "", "", "")
	return removed
}

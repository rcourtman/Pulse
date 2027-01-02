package monitoring

import (
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
)

// consolidateDuplicateClusters detects and merges duplicate cluster instances.
// When multiple PVE instances belong to the same Proxmox cluster (determined by ClusterName),
// they should be merged into a single instance with all endpoints combined.
// It also removes standalone PVE instances whose configured endpoint is already
// represented by a cluster endpoint. This prevents duplicate polling upstream.
func (m *Monitor) consolidateDuplicateClusters() {
	if m == nil || m.config == nil || len(m.config.PVEInstances) < 2 {
		return
	}

	if !m.normalizePVEConfigState() {
		return
	}

	// Persist the consolidated configuration
	if err := m.updateSavedPVEInstances(func([]config.PVEInstance) bool { return false }); err != nil {
		log.Error().Err(err).Msg("failed to persist cluster consolidation")
	}
}

// updateSavedPVEInstances applies a poll's own finding to the saved
// connections and normalises the result. The monitor's list may be older than
// the file while a settings edit is being applied, so it is never saved whole.
// It takes the persistence lock: call it without m.mu.
func (m *Monitor) updateSavedPVEInstances(change func([]config.PVEInstance) bool) error {
	m.mu.RLock()
	persistence := m.persistence
	m.mu.RUnlock()
	if persistence == nil {
		return nil
	}
	return persistence.UpdateNodesConfig(func(saved *config.NodesConfig) bool {
		changed := change(saved.PVEInstances)
		instances, consolidated := config.ConsolidatePVEInstances(saved.PVEInstances)
		saved.PVEInstances = instances
		identified := config.EnsurePVEClusterNodeIdentities(saved.PVEInstances)
		return changed || consolidated || identified
	})
}

func (m *Monitor) normalizePVEConfigState() bool {
	if m == nil || m.config == nil {
		return false
	}

	// Work on copies: polls read the endpoint lists without holding the lock.
	var before, instances []config.PVEInstance
	var consolidated, identityChanged bool
	m.EditConfig(func() {
		before = slices.Clone(m.config.PVEInstances)
		working := make([]config.PVEInstance, len(before))
		for i := range before {
			working[i] = before[i].DeepCopy()
		}
		instances, consolidated = config.ConsolidatePVEInstances(working)
		identityChanged = config.EnsurePVEClusterNodeIdentities(instances)
		if consolidated {
			m.config.PVEInstances = instances
		} else if identityChanged {
			// API handlers hold pointers into this list while they edit it.
			copy(m.config.PVEInstances, instances)
		}
	})

	for _, old := range before {
		name := strings.TrimSpace(old.Name)
		if !slices.ContainsFunc(instances, func(kept config.PVEInstance) bool {
			return strings.TrimSpace(kept.Name) == name
		}) {
			m.retirePVEInstanceRuntime(name)
		}
	}
	return consolidated || identityChanged
}

func (m *Monitor) retirePVEInstanceRuntime(instanceName string) {
	instanceName = strings.TrimSpace(instanceName)
	if m == nil || instanceName == "" {
		return
	}
	m.removePVEInstanceRuntimeState(instanceName)
	if m.alertManager != nil {
		// The connection that now polls the cluster raises its own.
		m.alertManager.CheckReplicationJobs(instanceName, nil, nil)
	}

	// The publication fence orders state removal, not diagnostic I/O.
	// A blocked sink here must not stall guest or backup work on other PVE connections.
	log.Info().
		Str("instance", instanceName).
		Msg("Retired consolidated PVE instance from runtime state")
}

func (m *Monitor) removePVEInstanceRuntimeState(instanceName string) {
	m.pveGuestPublicationMu.Lock()
	defer m.pveGuestPublicationMu.Unlock()
	m.retireGuestMemoryCache(instanceName)

	if m.taskQueue != nil {
		m.taskQueue.Remove(InstanceTypePVE, instanceName)
	}
	if m.deadLetterQueue != nil {
		m.deadLetterQueue.Remove(InstanceTypePVE, instanceName)
	}

	key := schedulerKey(InstanceTypePVE, instanceName)

	m.mu.Lock()
	m.cancelPVEGuestPollLocked(instanceName)
	m.cancelPVEBackupPollLocked(instanceName)
	m.discardPVEBackupTaskCacheLocked(instanceName)
	if poll := m.pveReplicationPolls[instanceName]; poll != nil {
		poll.cancel()
		delete(m.pveReplicationPolls, instanceName)
	}
	delete(m.pveClients, instanceName)
	delete(m.lastClusterCheck, instanceName)
	delete(m.lastPhysicalDiskPoll, instanceName)
	delete(m.lastPVEBackupPoll, instanceName)
	delete(m.pveBackupInventoryReady, instanceName)
	delete(m.pveIgnoredGuests, instanceName)
	delete(m.pveBackupTemplateSubjects, instanceName)
	delete(m.backupPermissionWarnings, instanceName)
	delete(m.authFailures, instanceName)
	delete(m.authFailures, string(InstanceTypePVE)+"-"+instanceName)
	delete(m.lastAuthAttempt, instanceName)
	delete(m.lastAuthAttempt, string(InstanceTypePVE)+"-"+instanceName)
	delete(m.circuitBreakers, key)
	delete(m.failureCounts, key)
	delete(m.lastOutcome, key)
	delete(m.instanceInfoCache, key)
	delete(m.pollStatusMap, key)
	delete(m.dlqInsightMap, key)
	for nodeID := range m.nodeLastOnline {
		if strings.HasPrefix(nodeID, instanceName+"-") {
			delete(m.nodeLastOnline, nodeID)
		}
	}
	for nodeID := range m.nodePendingUpdatesCache {
		if strings.HasPrefix(nodeID, instanceName+"-") {
			delete(m.nodePendingUpdatesCache, nodeID)
		}
	}
	for membershipKey := range m.pveMembershipMisses {
		if strings.HasPrefix(membershipKey, strings.ToLower(strings.TrimSpace(instanceName))+"\x00") {
			delete(m.pveMembershipMisses, membershipKey)
		}
	}
	m.mu.Unlock()

	m.diagMu.Lock()
	for key, snapshot := range m.nodeSnapshots {
		if snapshot.Instance == instanceName {
			delete(m.nodeSnapshots, key)
		}
	}
	for key, snapshot := range m.guestSnapshots {
		if snapshot.Instance == instanceName {
			delete(m.guestSnapshots, key)
		}
	}
	m.diagMu.Unlock()

	m.guestMetadataLimiterMu.Lock()
	for key := range m.guestMetadataInFlight {
		if guestMetadataCacheBelongsToInstance(key, instanceName) {
			m.invalidateGuestMetadataFetchLocked(key)
		}
	}
	m.guestMetadataMu.Lock()
	for key := range m.guestMetadataCache {
		if guestMetadataCacheBelongsToInstance(key, instanceName) {
			delete(m.guestMetadataCache, key)
		}
	}
	m.guestMetadataMu.Unlock()

	for key := range m.guestMetadataLimiter {
		if guestMetadataCacheBelongsToInstance(key, instanceName) {
			delete(m.guestMetadataLimiter, key)
		}
	}
	for key := range m.guestMetadataLastAccess {
		if guestMetadataCacheBelongsToInstance(key, instanceName) {
			delete(m.guestMetadataLastAccess, key)
		}
	}
	m.guestMetadataLimiterMu.Unlock()

	if m.state != nil {
		m.state.UpdateNodesForInstance(instanceName, []models.Node{})
		m.state.UpdateVMsForInstance(instanceName, []models.VM{})
		m.state.UpdateContainersForInstance(instanceName, []models.Container{})
		m.state.UpdateStorageForInstance(instanceName, []models.Storage{})
		m.state.UpdatePhysicalDisks(instanceName, []models.PhysicalDisk{})
		m.state.UpdateCephClustersForInstance(instanceName, []models.CephCluster{})
		m.state.UpdateBackupTasksForInstance(instanceName, []models.BackupTask{})
		m.state.UpdateStorageBackupsForInstance(instanceName, []models.StorageBackup{})
		m.state.UpdatePBSGuestConfirmationsForInstance(instanceName, nil)
		m.state.UpdateGuestSnapshotsForInstance(instanceName, []models.GuestSnapshot{})
		m.state.UpdateReplicationJobsForInstance(instanceName, []models.ReplicationJob{})
	}
	m.removeProviderConnectionHealth(InstanceTypePVE, instanceName)
}

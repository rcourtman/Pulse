package alerts

import (
	"fmt"
	"slices"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// CheckStorage checks storage against thresholds
func (m *Manager) CheckStorage(storage models.Storage) {
	m.CheckStorageWithCapacityTrend(storage, CapacityTrendObservation{})
}

// CheckStorageWithCapacityTrend evaluates static storage policy and optional
// predictive evidence as one canonical capacity lifecycle.
func (m *Manager) CheckStorageWithCapacityTrend(storage models.Storage, trend CapacityTrendObservation) {
	m.mu.RLock()
	if !m.config.Enabled {
		m.mu.RUnlock()
		m.interruptAllRunsWhileDisabled()
		return
	}
	resourceIDs := storageAlertResourceIDs(storage)
	if allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("storage"); allDisabled {
		m.mu.RUnlock()
		m.clearDisabledStorageAlerts(storage, resourceIDs, "all storage alerts disabled", true)
		return
	}

	thresholds := m.resolveStorageThresholdsNoLock(storage)
	m.mu.RUnlock()

	if thresholds.Disabled {
		m.clearDisabledStorageAlerts(storage, resourceIDs, "storage alerts disabled", false)
		return
	}

	m.clearStorageAliasAlerts(storage)

	connectivityStatus := strings.ToLower(strings.TrimSpace(storage.Status))
	lost := m.storageStoppedBeingActive(storage, connectivityStatus)
	if thresholds.DisableConnectivity {
		for _, resourceID := range resourceIDs {
			m.clearDisabledSpecAlert(resourceID, canonicalConnectivitySpecID(resourceID), canonicalConnectivityStateID(resourceID), "storage offline disabled")
		}
	} else if connectivityStatus == "offline" || connectivityStatus == "unavailable" || lost {
		if m.pbsDatastoreOfflineIsRepeat(storage) {
			m.interruptStorageConnectivityRun(storage.ID)
		} else {
			m.checkStorageOffline(storage)
		}
	} else if connectivityStatus != "" && connectivityStatus != "unknown" && !(connectivityStatus == "inactive" && storageExpectedActive(storage)) {
		// Clear any existing offline alert if storage is back online
		m.clearStorageOfflineAlert(storage)
	} else {
		m.interruptStorageConnectivityRun(storage.ID)
	}
	// Missing connectivity evidence must not count as a healthy observation.
	// Capacity and pool health below remain independently observable.

	// Check usage if storage has valid data (even if not currently active on this node)
	// In clusters, storage may show as inactive on nodes where it's not currently mounted
	// but we still want to alert on high usage
	log.Debug().
		Str("storage", storage.Name).
		Str("id", storage.ID).
		Float64("usage", storage.Usage).
		Str("status", storage.Status).
		Float64("trigger", thresholds.Usage.Trigger).
		Float64("clear", thresholds.Usage.Clear).
		Msg("Checking storage thresholds")

	// Static and forecast decisions both need an observed capacity, not just
	// a positive percentage left beside unavailable/contradictory byte counts.
	// Share filesystem admission while retaining storage's stricter empty-store
	// confirmation: a default zero must not resolve an existing incident.
	_, observed := unifiedresources.DiskUsagePercent(models.Disk{Total: storage.Total, Used: storage.Used, Usage: storage.Usage})
	confirmedEmpty := storage.Usage == 0 && storage.Total > 0 && storage.Used == 0 && storage.Free == storage.Total
	if !liveHysteresisThreshold(thresholds.Usage) {
		// Explicit usage-policy disablement is not telemetry recovery. Release
		// through the disabled evaluator even when capacity is unavailable or
		// nonfinite; connectivity and pool health keep their separate policies.
		policyOnly := storage
		policyOnly.Usage = 0
		m.evaluateStorageCapacity(policyOnly, thresholds, CapacityTrendObservation{})
	} else if connectivityStatus != "offline" && connectivityStatus != "unavailable" && observed && (storage.Usage > 0 || confirmedEmpty) {
		m.evaluateStorageCapacity(storage, thresholds, trend)
	} else {
		m.interruptMetricRunIDs(storage.ID, canonicalMetricSpecID(storage.ID, "usage"), canonicalMetricStateID(storage.ID, "usage"))
	}

	// Check ZFS pool status if this is ZFS storage. Pools that could not be read
	// have neither recovered nor gone, so their alerts stay as they are.
	if storage.ZFSUnread {
		return
	}
	if storage.ZFSPool != nil {
		m.checkZFSPoolHealth(storage)
	} else {
		m.clearStorageZFSAlerts(storage)
	}
}

// storageActivity is what one storage's polls said about being active.
type storageActivity struct {
	seenActive   bool
	lastInactive time.Time
}

// storageExpectedActive reports whether Proxmox should keep this storage active
// on the node that reported it. A shared storage's nodes are its reporters.
func storageExpectedActive(storage models.Storage) bool {
	return storage.Enabled && (storage.Shared || len(storage.Nodes) == 0 || slices.Contains(storage.Nodes, storage.Node))
}

// storageStoppedBeingActive reports whether this poll found a storage inactive
// that Proxmox should have active (storageExpectedActive) and that was
// active earlier in this run of Pulse or already has an open alert. Storage that
// was never seen active may be left unmounted on purpose. A row kept from an
// earlier poll is no new evidence.
func (m *Manager) storageStoppedBeingActive(storage models.Storage, status string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	activity := m.storageActivity[storage.ID]
	if status != "inactive" {
		if status == "available" && storage.Active {
			m.storageActivity[storage.ID] = storageActivity{seenActive: true}
		}
		return false
	}
	if !storageExpectedActive(storage) {
		return false
	}
	if !storage.LastSeen.IsZero() && storage.LastSeen.Equal(activity.lastInactive) {
		return false
	}
	if !activity.seenActive && !m.hasActiveAlertNoLock(canonicalConnectivityStateID(storage.ID)) {
		return false
	}
	activity.lastInactive = storage.LastSeen
	m.storageActivity[storage.ID] = activity
	return true
}

func (m *Manager) clearDisabledStorageAlerts(storage models.Storage, resourceIDs []string, reason string, logPolicy bool) {
	if logPolicy {
		clears := make([]policyAlertClear, 0, 2*len(resourceIDs))
		for _, resourceID := range resourceIDs {
			clears = append(clears,
				policyAlertClear{stateID: canonicalMetricStateID(resourceID, "usage"), label: "usage"},
				policyAlertClear{stateID: canonicalConnectivityStateID(resourceID), label: "offline"},
			)
		}
		m.clearAlertsDisabledByPolicy(clears, "storage", storage.Name, reason, zerolog.InfoLevel)
	} else {
		for _, resourceID := range resourceIDs {
			m.clearAlert(canonicalMetricStateID(resourceID, "usage"))
			m.clearAlert(canonicalConnectivityStateID(resourceID))
		}
	}
	for _, resourceID := range resourceIDs {
		m.forgetMetricsAndConnectivity(resourceID, []string{"usage"}, reason)
	}
	m.clearStorageZFSAlerts(storage)
}

// A missing status is not a healthy poll, nor another outage confirmation.
// Preserve a firing occurrence while restarting both consecutive-observation
// runs and any pending intent grace. Capacity remains independently observable.
func (m *Manager) interruptStorageConnectivityRun(resourceID string) {
	m.mu.Lock()
	if m.core != nil {
		m.core.InterruptDiscreteRun(resourceID, canonicalConnectivitySpecID(resourceID))
	}
	intentChanged := m.clearIntentPendingNoLock(canonicalConnectivityStateID(resourceID))
	m.mu.Unlock()
	if intentChanged {
		m.saveActiveAlertsAsync("storage connectivity observation gap")
	}
}

// clearStorageZFSAlerts removes ZFS pool/device alerts for a storage. Without
// a retained device set, all ZFS alerts for the storage are cleared (detached
// pool or disabled storage); with one, only zfs-device alerts absent from
// retainedDevices are cleared so replaced/removed disks do not leave stale
// alerts (#1731).
func (m *Manager) clearStorageZFSAlerts(storage models.Storage, retained ...map[string]struct{}) {
	var retainedDevices map[string]struct{}
	if len(retained) > 0 {
		retainedDevices = retained[0]
	}
	storageID := strings.TrimSpace(storage.ID)
	if storageID == "" {
		return
	}
	compositePrefix := storageID + "/zfs-pool:"

	var clearedIDs []string
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		for _, publicID := range clearedIDs {
			logClearedAlert(publicID)
		}
	}()
	for alertID, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		switch alert.Type {
		case "zfs-pool-state", "zfs-pool-errors":
			if retainedDevices != nil {
				continue
			}
		case "zfs-device":
		default:
			continue
		}
		resourceID := strings.TrimSpace(alert.ResourceID)
		if resourceID != storageID && !strings.HasPrefix(resourceID, compositePrefix) {
			continue
		}
		if retainedDevices != nil {
			if _, keep := retainedDevices[resourceID]; keep {
				continue
			}
			if deviceName := metadataStringValue(alert.Metadata, "device_name"); deviceName != "" {
				if _, keep := retainedDevices[deviceName]; keep {
					continue
				}
			}
		}
		if publicID, cleared := m.resolveActiveAlertNoLock(alertID); cleared {
			clearedIDs = append(clearedIDs, publicID)
		}
	}
}

// SyncStorageAlertsForInstance clears storage-related alerts whose underlying
// storage is no longer in the current inventory for an instance. This handles a
// storage disappearing or changing identity between polls; without it the alert
// stays visible until the generic multi-day stale-alert cleanup fires.
//
// Matching is by alert ResourceID (every v6 storage alert sets ResourceID =
// storage.ID, regardless of the composite alert-state key) so it is robust to
// the alert-key format. The sweep is conservative: it only touches alerts the
// instance owns that are recognised as storage-inventory alerts, and a live
// storage keeps its alert because its ResourceID is in the valid set. Ceph pool
// alias IDs are treated as valid so a deduped multi-source pool keeps its alert.
func (m *Manager) SyncStorageAlertsForInstance(instanceName string, storages []models.Storage) {
	instanceName = strings.TrimSpace(instanceName)
	if instanceName == "" {
		return
	}

	validResourceIDs := make(map[string]struct{}, len(storages)*2)
	for _, storage := range storages {
		if strings.TrimSpace(storage.Instance) != instanceName {
			continue
		}
		if id := strings.TrimSpace(storage.ID); id != "" {
			validResourceIDs[id] = struct{}{}
		}
		for _, aliasID := range storage.AliasIDs {
			if id := strings.TrimSpace(aliasID); id != "" {
				validResourceIDs[id] = struct{}{}
			}
		}
	}

	// Log completed resolutions after releasing the shared alert lock.
	var clearedIDs []string
	var removedResources map[string]struct{}
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged && len(clearedIDs) == 0 {
			m.saveActiveAlertsAsync("storage inventory sync")
		}
		for _, publicID := range clearedIDs {
			logClearedAlert(publicID)
		}
	}()

	for alertID, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		if strings.TrimSpace(alert.Instance) != instanceName {
			continue
		}
		if !isStorageInventoryAlert(alert) {
			continue
		}
		// Ceph pool storage alerts (id "<instance>-ceph-pool-<name>") are raised
		// and cleared by the separate Ceph poll path, and Ceph pools are not in
		// the `storages` inventory passed here. Never clear them, or they would
		// flap (cleared every storage poll, re-raised every Ceph poll).
		if strings.Contains(alert.ResourceID, "-ceph-pool-") {
			continue
		}
		resourceID := strings.TrimSpace(alert.ResourceID)
		if _, exists := validResourceIDs[resourceID]; exists {
			continue
		}
		// Health assessment alerts (ZFS pool/device) carry a composite
		// spec resource ID that extends the base storage ID with
		// "/zfs-pool:…".  Match those by checking whether the prefix
		// before the first "/" is a valid storage ID so they are not
		// erroneously cleared every poll cycle.
		if idx := strings.Index(resourceID, "/"); idx > 0 {
			if _, exists := validResourceIDs[resourceID[:idx]]; exists {
				continue
			}
		}
		if publicID, cleared := m.resolveActiveAlertNoLock(alertID); cleared {
			clearedIDs = append(clearedIDs, publicID)
			if removedResources == nil {
				removedResources = make(map[string]struct{})
			}
			removedResources[resourceID] = struct{}{}
			delete(m.storageActivity, resourceID)
			if baseID, _, hasSub := strings.Cut(resourceID, "/"); hasSub {
				if _, exists := validResourceIDs[baseID]; !exists {
					delete(m.storageActivity, baseID)
				}
			}
		}
	}
	if len(removedResources) > 0 {
		_, intentChanged = m.dropOperationalPendingRunsNoLock(func(resourceID, _ string) bool {
			_, gone := removedResources[resourceID]
			return gone
		})
	}
}

// isStorageInventoryAlert reports whether an alert belongs to the storage
// inventory, so it should be cleared when its storage leaves the inventory.
// Gated on the storage resourceType metadata that v6 stamps on storage alerts
// plus the ZFS pool/offline alert types; anything else is left untouched.
func isStorageInventoryAlert(alert *Alert) bool {
	if alert == nil || isIndependentResourceAlert(alert) {
		return false
	}
	if resourceType := alertMetadataResourceType(alert); resourceType != "" {
		return resourceType == "storage"
	}
	switch alert.Type {
	case "storage", "usage", "zfs-pool-state", "zfs-pool-errors", "zfs-device", "offline":
		return true
	}
	return false
}

func (m *Manager) clearStorageAliasAlerts(storage models.Storage) {
	for i, resourceID := range storageAlertResourceIDs(storage) {
		if i == 0 {
			continue
		}
		m.clearAlert(canonicalMetricStateID(resourceID, "usage"))
		m.clearAlert(canonicalConnectivityStateID(resourceID))
		m.forgetMetricsAndConnectivity(resourceID, []string{"usage"}, "storage alias cleared")
	}
}

func (m *Manager) activeZFSErrors(id string) (total, damaged float64, exists bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if alert, ok := m.getActiveAlertNoLock(id); ok && alert != nil {
		damaged, _ = metadataFloatValue(alert.Metadata, "data_errors")
		return alert.Value, damaged, true
	}
	return 0, 0, false
}

// checkZFSPoolHealth checks ZFS pool for errors and degraded state
func (m *Manager) checkZFSPoolHealth(storage models.Storage) {
	pool := storage.ZFSPool
	if pool == nil {
		return
	}

	// A pool without a scan or status line is one whose details could not be
	// read. Its state is known, its error counts and devices are not.
	detailsRead := pool.DetailsRead || pool.Scan != "" || pool.Status != ""

	poolResourceName := fmt.Sprintf("%s (%s)", storage.Name, pool.Name)
	poolAssessment := storagehealth.AssessZFSPool(*pool)

	// Check pool state (DEGRADED, FAULTED, etc.)
	stateAlertID := fmt.Sprintf("zfs-pool-state-%s", storage.ID)
	// Pool and device alerts are raised under "<storage>/zfs-pool:..." ids,
	// which name nothing the resource registry can open. storageResourceId
	// names the storage the pool belongs to, so the Alerts overview can open
	// it on the Storage page.
	stateMetadata := map[string]interface{}{
		"pool_name":         pool.Name,
		"pool_state":        pool.State,
		"storageResourceId": storage.ID,
	}
	stateReasons := filterStorageHealthReasonsByCodes(poolAssessment.Reasons, zfsPoolAssessmentCodes)
	stateResult, _ := m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
		SpecID:         storage.ID + "/zfs-pool:" + sanitizeHostComponent(pool.Name) + "-state",
		Signal:         "zfs-pool",
		Codes:          zfsPoolAssessmentCodes,
		Reasons:        stateReasons,
		AlertID:        stateAlertID,
		AlertType:      "zfs-pool-state",
		SpecResourceID: storage.ID + "/zfs-pool:" + sanitizeHostComponent(pool.Name),
		ResourceID:     storage.ID,
		ResourceName:   poolResourceName,
		ResourceType:   unifiedresources.ResourceTypeStorage,
		Node:           storage.Node,
		Instance:       storage.Instance,
		Metadata:       stateMetadata,
	})
	if stateResult.Transition != nil && stateResult.Transition.Kind == alertspecs.EvaluationTransitionActivated {
		log.Warn().
			Str("pool", pool.Name).
			Str("state", pool.State).
			Str("node", storage.Node).
			Msg("ZFS pool is not healthy")
	}

	// Check for read/write/checksum errors and damaged data
	totalErrors := pool.ReadErrors + pool.WriteErrors + pool.ChecksumErrors + pool.DataErrors
	errorsAlertID := fmt.Sprintf("zfs-pool-errors-%s", storage.ID)
	errorsSpecResourceID := storage.ID + "/zfs-pool:" + sanitizeHostComponent(pool.Name)
	errorsSpecID := errorsSpecResourceID + "-errors"
	stateID := buildCanonicalStateID(errorsSpecResourceID, errorsSpecID)
	existingValue, damaged, exists := m.activeZFSErrors(stateID)
	// A partial detail reply must neither clear damage nor replace it with
	// an I/O-only alert. Device evaluation below remains independent.
	switch {
	case damaged > 0 && pool.DataErrors == 0 && !pool.DataErrorsRead:
		m.holdAlert(stateID)
	case totalErrors > 0:
		// ZFS keeps its counts until somebody clears them. The pool was checked
		// and still has errors, so the cleanup of alerts nothing checks may not
		// close this one and let the next poll send it again.
		m.holdAlert(stateID)
		if !exists || float64(totalErrors) > existingValue || (damaged > 0) != (pool.DataErrors > 0) {
			errorMetadata := map[string]interface{}{
				"pool_name":         pool.Name,
				"read_errors":       pool.ReadErrors,
				"write_errors":      pool.WriteErrors,
				"checksum_errors":   pool.ChecksumErrors,
				"data_errors":       pool.DataErrors,
				"storageResourceId": storage.ID,
			}
			errorReasons := filterStorageHealthReasonsByCodes(poolAssessment.Reasons, zfsPoolErrorAssessmentCodes)
			result, _ := m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
				SpecID:         errorsSpecID,
				Signal:         "zfs-pool-errors",
				Codes:          zfsPoolErrorAssessmentCodes,
				Reasons:        errorReasons,
				AlertID:        errorsAlertID,
				AlertType:      "zfs-pool-errors",
				SpecResourceID: errorsSpecResourceID,
				ResourceID:     storage.ID,
				ResourceName:   poolResourceName,
				ResourceType:   unifiedresources.ResourceTypeStorage,
				Node:           storage.Node,
				Instance:       storage.Instance,
				Metadata:       errorMetadata,
				MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
					message := fmt.Sprintf(
						"ZFS pool '%s' has errors: %d read, %d write, %d checksum",
						pool.Name, pool.ReadErrors, pool.WriteErrors, pool.ChecksumErrors,
					)
					if pool.DataErrors > 0 {
						message += fmt.Sprintf(", %d data errors (files may be damaged)", pool.DataErrors)
					}
					return message, float64(totalErrors), 0
				},
			})
			if result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated {
				log.Error().
					Str("pool", pool.Name).
					Int64("read_errors", pool.ReadErrors).
					Int64("write_errors", pool.WriteErrors).
					Int64("checksum_errors", pool.ChecksumErrors).
					Str("node", storage.Node).
					Msg("ZFS pool has I/O errors")
			}
		}
	case detailsRead:
		m.clearAlert(stateID)
	}

	// Check individual devices for errors
	seenDevices := make(map[string]struct{}, len(pool.Devices)*2)
	for _, device := range pool.Devices {
		alertID := fmt.Sprintf("zfs-device-%s-%s", storage.ID, device.Name)
		deviceSpecResourceID := storage.ID + "/zfs-pool:" + sanitizeHostComponent(pool.Name) + "/device:" + sanitizeHostComponent(device.Name)
		seenDevices[deviceSpecResourceID] = struct{}{}
		if deviceName := strings.TrimSpace(device.Name); deviceName != "" {
			seenDevices[deviceName] = struct{}{}
		}
		if zfsDeviceRepeatsOthers(pool, device) {
			// One left open by an older version still ends when it recovers.
			if _, open := m.activeAlertValue(buildCanonicalStateID(deviceSpecResourceID, deviceSpecResourceID+"-health")); !open {
				continue
			}
		}
		deviceAssessment := zfsDeviceAssessment(device)
		metadata := map[string]interface{}{
			"pool_name":         pool.Name,
			"device_name":       device.Name,
			"device_state":      device.State,
			"read_errors":       device.ReadErrors,
			"write_errors":      device.WriteErrors,
			"checksum_errors":   device.ChecksumErrors,
			"storageResourceId": storage.ID,
		}
		result, _ := m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
			SpecID:         deviceSpecResourceID + "-health",
			Signal:         "zfs-device",
			Codes:          zfsDeviceAssessmentCodes,
			Reasons:        deviceAssessment.Reasons,
			AlertID:        alertID,
			AlertType:      "zfs-device",
			SpecResourceID: deviceSpecResourceID,
			ResourceID:     storage.ID,
			ResourceName:   formatZFSDeviceResourceName(storage.Name, pool.Name, device.Name),
			ResourceType:   unifiedresources.ResourceTypeStorage,
			Node:           storage.Node,
			Instance:       storage.Instance,
			Metadata:       metadata,
			MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
				return strings.Join(storageHealthReasonSummaries(deviceAssessment.Reasons), "; "), float64(device.ReadErrors + device.WriteErrors + device.ChecksumErrors), 0
			},
		})
		if result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated {
			log.Warn().
				Str("pool", pool.Name).
				Str("device", device.Name).
				Str("state", device.State).
				Int64("errors", device.ReadErrors+device.WriteErrors+device.ChecksumErrors).
				Str("node", storage.Node).
				Msg("ZFS device has issues")
		}
	}
	// Proxmox lists only the devices that have a problem, so a pool that is
	// healthy again has none.
	recovered := strings.EqualFold(strings.TrimSpace(pool.State), "ONLINE") && detailsRead
	if len(pool.Devices) > 0 || recovered {
		m.clearStorageZFSAlerts(storage, seenDevices)
	}
}

// zfsDeviceRepeatsOthers reports whether a device row says nothing of its own:
// the pool's row in its device tree, or a mirror or RAID group that is degraded
// only because of a disk in it, which has its own row.
func zfsDeviceRepeatsOthers(pool *models.ZFSPool, device models.ZFSDevice) bool {
	name := strings.TrimSpace(device.Name)
	if name == strings.TrimSpace(pool.Name) {
		return true
	}
	if !isZFSDiskGroup(device) || !strings.EqualFold(strings.TrimSpace(device.State), "DEGRADED") ||
		device.ReadErrors+device.WriteErrors+device.ChecksumErrors > 0 {
		return false
	}
	return slices.ContainsFunc(pool.Devices, func(other models.ZFSDevice) bool {
		return !isZFSDiskGroup(other) && strings.TrimSpace(other.Name) != strings.TrimSpace(pool.Name) && len(zfsDeviceAssessment(other).Reasons) > 0
	})
}

func isZFSDiskGroup(device models.ZFSDevice) bool {
	switch device.Type {
	case "mirror", "vdev", "special-group", "spare-group":
		return true
	default:
		return strings.HasPrefix(device.Type, "raidz")
	}
}

func formatZFSDeviceResourceName(storageName, poolName, deviceName string) string {
	storageName = strings.TrimSpace(storageName)
	if storageName == "" {
		storageName = "storage"
	}

	parts := make([]string, 0, 2)
	if poolName = strings.TrimSpace(poolName); poolName != "" {
		parts = append(parts, poolName)
	}
	if deviceName = strings.TrimSpace(deviceName); deviceName != "" {
		parts = append(parts, deviceName)
	}
	if len(parts) == 0 {
		return storageName
	}
	return fmt.Sprintf("%s (%s)", storageName, strings.Join(parts, ", "))
}

// checkStorageOffline creates an alert for offline/unavailable storage
func (m *Manager) checkStorageOffline(storage models.Storage) {
	alertID := fmt.Sprintf("storage-offline-%s", storage.ID)

	m.mu.RLock()
	thresholds := m.resolveStorageThresholdsNoLock(storage)
	m.mu.RUnlock()
	spec, err := buildCanonicalConnectivitySpec(storage.ID, storage.Name, unifiedresources.ResourceTypeStorage, AlertLevelWarning, 2, thresholds.Disabled || thresholds.DisableConnectivity)
	if err != nil {
		log.Warn().
			Err(err).
			Str("storage", storage.Name).
			Str("storageID", storage.ID).
			Msg("Skipping invalid canonical storage connectivity spec")
		return
	}

	message := fmt.Sprintf("Storage %s on node %s is unavailable", storage.Name, storage.Node)
	summary := fmt.Sprintf("Unavailable on node %s", storage.Node)
	if storage.Node == "" || storage.Node == "cluster" {
		// Shared storage belongs to the whole cluster.
		message, summary = fmt.Sprintf("Storage %s is unavailable", storage.Name), "Unavailable"
	}
	_, _ = m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec:         spec,
		Evidence:     alertspecs.AlertEvidence{ObservedAt: m.policyNow(), Connectivity: &alertspecs.ConnectivityEvidence{Signal: "status", Connected: false}},
		AlertID:      alertID,
		AlertType:    "offline",
		ResourceID:   storage.ID,
		ResourceName: storage.Name,
		Node:         storage.Node,
		Instance:     storage.Instance,
		Message:      message,
		Summary:      summary,
		Metadata: map[string]interface{}{
			"resourceType": "storage",
			"status":       storage.Status,
		},
		RateLimit:     true,
		DispatchAsync: true,
	})
}

// clearStorageOfflineAlert removes offline alert when storage comes back online
func (m *Manager) clearStorageOfflineAlert(storage models.Storage) {
	m.clearResourceOfflineAlert(storage.ID, storage.Name, storage.Node, "Storage", offlineRecoveryConfirmationsStorage)
}

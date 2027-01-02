package alerts

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/reducer"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/logging"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// UpdateConfig applies an owned copy of the alert configuration. The caller
// retains its maps, slices and thresholds for encoding or further edits; only
// another explicit update may change the running alert policy.
func (m *Manager) UpdateConfig(config AlertConfig) {
	var diagnostics alertConfigDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		diagnostics.emit()
	}()
	diagnostics = m.updateConfigLocked(config.Clone())
}

// LockConfigEdits serializes changes that read the configuration, apply it and
// save it to disk, so that no writer saves or applies a copy from before
// another one's change. It is taken before every other lock of the manager. A
// nil manager has nothing to serialize.
func (m *Manager) LockConfigEdits() (unlock func()) {
	if m == nil {
		return func() {}
	}
	m.configEditMu.Lock()
	return m.configEditMu.Unlock
}

// TryLockConfigEdits is LockConfigEdits for background work, which leaves its
// change for later when an edit is in progress.
func (m *Manager) TryLockConfigEdits() (unlock func(), ok bool) {
	if !m.configEditMu.TryLock() {
		return nil, false
	}
	return m.configEditMu.Unlock, true
}

// ErrConfigSnapshot reports an update that was applied but could not be copied
// for the caller.
var ErrConfigSnapshot = errors.New("snapshot applied alert configuration")

// ApplyConfigUpdate applies a client's JSON update to the stored
// configuration: keys the update carries replace their settings and the rest
// keep their stored values (see alertconfig.ApplyAlertConfigUpdate). Reading,
// merging and applying under one lock keeps two partial updates from
// reverting each other's settings. It returns a snapshot of the applied
// config that the caller owns, so persisting it cannot write into the live
// config's maps.
func (m *Manager) ApplyConfigUpdate(update []byte) (AlertConfig, error) {
	var diagnostics alertConfigDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		diagnostics.emit()
	}()
	config, err := alertconfig.ApplyAlertConfigUpdate(m.config, update)
	if err != nil {
		return AlertConfig{}, err
	}
	diagnostics = m.updateConfigLocked(config)
	snapshot, err := alertconfig.CloneAlertConfig(m.config)
	if err != nil {
		return AlertConfig{}, fmt.Errorf("%w: %w", ErrConfigSnapshot, err)
	}
	return snapshot, nil
}

// Capture only owned fields while reconciling under m.mu. A stalled log
// writer must not keep a different resource from evaluating an alert.
type alertConfigDiagnostics struct {
	packageEvents  notificationPolicyDiagnostics
	normalization  func()
	report         bool
	activation     string
	enabled        bool
	guestDefaults  ThresholdConfig
	resolutions    []alertConfigResolutionDiagnostic
	recoveryClears []string
	policyClears   []string
}

func (d alertConfigDiagnostics) emit() {
	d.packageEvents.emit()
	if d.normalization != nil {
		d.normalization()
	}
	for _, id := range d.policyClears {
		logClearedAlert(id)
	}
	logClearedRecoveryAlerts(d.recoveryClears)
	if !d.report {
		return
	}
	if d.activation != "" {
		log.Info().Msg(d.activation)
	}
	log.Info().
		Bool("enabled", d.enabled).
		Interface("guestDefaults", d.guestDefaults).
		Msg("Alert configuration updated")
	for _, resolution := range d.resolutions {
		resolution.emit()
	}
}

func (m *Manager) updateConfigLocked(config AlertConfig) alertConfigDiagnostics {
	// Clients and rollback-era config writers may not know about the additive
	// identity schema marker. Never lower a version already held by this
	// process; an older binary can still omit it on disk and the migration will
	// safely rerun after a later upgrade.
	if config.IdentitySchemaVersion < m.config.IdentitySchemaVersion {
		config.IdentitySchemaVersion = m.config.IdentitySchemaVersion
	}

	// Preserve activation state/time when clients update the config without including it.
	// This avoids unintentionally resetting alerts to pending review when saving thresholds.
	if config.ActivationState == "" && m.config.ActivationState != "" {
		config.ActivationState = m.config.ActivationState
		if config.ActivationTime == nil && m.config.ActivationTime != nil {
			config.ActivationTime = m.config.ActivationTime
		}
	}

	// Normalize and capture diagnostics without writing under m.mu. Keep
	// merging partial edits and publishing the repaired policy atomic.
	quietHoursLoc, logNormalization := alertconfig.NormalizeForRuntime(&config)

	// Migration logic for activation state (backward compatibility)
	activation := m.migrateActivationState(&config)

	m.config = config
	m.quietHoursLoc = quietHoursLoc
	normalizeOverrides(m.config.Overrides)
	m.reconcileHostAgentNodeLinksNoLock()

	diagnostics := alertConfigDiagnostics{
		normalization: logNormalization,
		report:        logging.IsLevelEnabled(zerolog.InfoLevel),
	}
	if !m.config.SnapshotAlertsEnabled() {
		diagnostics.recoveryClears = m.clearUnretainedRecoveryAlertsLocked("snapshot-age", "", nil)
	}
	if !m.config.BackupAlertsEnabled() {
		diagnostics.recoveryClears = append(diagnostics.recoveryClears,
			m.clearUnretainedRecoveryAlertsLocked("backup-age", "", nil)...)
	}

	m.retirePackageAlertsNoLock("package-policy-changed", &diagnostics.packageEvents, func(_ string, a *Alert) bool {
		return m.packageAlertAllowedNoLock(a)
	})
	diagnostics.policyClears = m.reconcileMutedDockerContainersNoLock()
	diagnostics.policyClears = append(diagnostics.policyClears, m.applyGlobalOfflineSettingsLocked()...)

	if diagnostics.report {
		diagnostics.activation = activation
		diagnostics.enabled = config.Enabled
		diagnostics.guestDefaults = config.GuestDefaults.Clone()
	}

	if !m.config.Enabled {
		// Global alert pause is a gap in continuous evaluation, not continuous
		// breach or recovery. Drop every pending activation, confirmation, and
		// intent-grace run and restart firing recovery windows immediately so
		// pausing and re-enabling between polls never reuses stale timing.
		if m.interruptAllRunsNoLock() {
			m.saveActiveAlertsAsync("alerts disabled globally")
		}
	} else {
		// Pending-only runs have no active alert to re-evaluate. Disabling and
		// re-enabling a policy between reports must not reuse stale grace or
		// confirmation counts.
		pendingChanged := m.reevaluateHostDiskTemperaturePendingNoLock()
		pendingChanged = m.reevaluateHostNativeSensorPendingNoLock() || pendingChanged
		if m.dropDisabledPendingRunsNoLock() || pendingChanged {
			m.saveActiveAlertsAsync("policy disabled pending runs")
		}
	}

	// Re-evaluate active alerts against new thresholds
	diagnostics.resolutions = m.reevaluateActiveAlertsLocked()
	m.pruneHostSMARTDiskAbsencesNoLock()
	m.pruneHostRAIDAbsencesNoLock()
	return diagnostics
}

// migrateActivationState handles backward compatibility for activation state
// and returns its diagnostic, if any, for emission after releasing m.mu.
func (m *Manager) migrateActivationState(config *AlertConfig) string {
	if config.ActivationState == "" {
		// Determine if this is an existing installation or new.
		// Existing installations have active alerts already.
		isExistingInstall := len(m.activeAlerts) > 0 || len(config.Overrides) > 0
		if isExistingInstall {
			// Existing install: auto-activate to preserve behavior.
			config.ActivationState = ActivationActive
			now := time.Now()
			config.ActivationTime = &now
			return "migrating existing installation to active alert state"
		} else {
			// New install: start in pending review.
			config.ActivationState = ActivationPending
			return "new installation: alerts pending activation"
		}
	}
	return ""
}

// normalizeOverrides normalizes all threshold overrides.
func normalizeOverrides(overrides map[string]ThresholdConfig) {
	normalized := make(map[string]ThresholdConfig, len(overrides))
	priorityByKey := make(map[string]int, len(overrides))
	for id, override := range overrides {
		// An unset powered-off severity means "follow the global default".
		// Normalizing it here would stamp every override with an explicit
		// "warning" and silently downgrade guests whose global default is
		// critical, so only normalize values the user actually set.
		if override.PoweredOffSeverity != "" {
			override.PoweredOffSeverity = NormalizePoweredOffSeverity(override.PoweredOffSeverity)
		}
		if override.Usage != nil {
			override.Usage = ensureHysteresisThreshold(override.Usage)
		}
		normalizedKey := id
		if ident, ok := parseCanonicalGuestKey(id); ok {
			if stableKey := clusteredGuestOverrideKey(ident); stableKey != "" {
				normalizedKey = stableKey
			}
		}
		priority := 0
		if normalizedKey == id {
			priority = 1
		}
		if existingPriority, exists := priorityByKey[normalizedKey]; exists && existingPriority > priority {
			continue
		}
		priorityByKey[normalizedKey] = priority
		normalized[normalizedKey] = override
	}
	clear(overrides)
	maps.Copy(overrides, normalized)
}

// applyGlobalOfflineSettingsLocked clears tracking and active alerts for globally disabled offline detectors.
// Caller must hold m.mu and emit clear diagnostics after unlocking.
func (m *Manager) applyGlobalOfflineSettingsLocked() []string {
	var cleared []string
	_, nodesOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("node")
	_, pbsOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("pbs")
	_, pmgOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("pmg")
	_, agentsOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("agent")
	_, guestsOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("vm")
	dockerHostsDisabled, dockerHostsOfflineDisabled := m.alertPolicyTypeSwitchesNoLock("docker-host")
	dockerHostsOfflineDisabled = dockerHostsOfflineDisabled || dockerHostsDisabled
	containersDisabled, _ := m.alertPolicyTypeSwitchesNoLock("app-container")
	containersDisabled = containersDisabled || dockerHostsDisabled
	servicesDisabled, _ := m.alertPolicyTypeSwitchesNoLock("docker-service")
	servicesDisabled = servicesDisabled || dockerHostsDisabled
	kubernetesDisabled, _ := m.alertPolicyTypeSwitchesNoLock("k8s-node")
	truenasDisabled, _ := m.alertPolicyTypeSwitchesNoLock("truenas-system")
	vmwareDisabled, _ := m.alertPolicyTypeSwitchesNoLock("vmware-host")

	if nodesOfflineDisabled || pbsOfflineDisabled || pmgOfflineDisabled || agentsOfflineDisabled ||
		guestsOfflineDisabled || dockerHostsOfflineDisabled || containersDisabled || servicesDisabled ||
		kubernetesDisabled || truenasDisabled || vmwareDisabled {
		var toResolve []string
		for storageKey, alert := range m.activeAlerts {
			if alert == nil || isIndependentResourceAlert(alert) {
				continue
			}
			id := effectiveAlertID(alert, storageKey)
			resourceType := alertMetadataString(alert, "resourceType")
			isConn := alert.CanonicalKind == string(alertspecs.AlertSpecKindConnectivity)
			primaryType := alertPrimaryResourceType(alert)
			switch {
			case nodesOfflineDisabled && ((isConn && resourceType == "node") ||
				(alert.Type == "connectivity" && (strings.HasPrefix(alert.ID, "node-offline-") || strings.HasPrefix(storageKey, "node-offline-")))),
				pbsOfflineDisabled && isConn && resourceType == "pbs",
				pmgOfflineDisabled && ((isConn && resourceType == "pmg") || strings.HasPrefix(id, "pmg-offline-")),
				agentsOfflineDisabled && ((isConn && (resourceType == "agent" || alert.Type == HostOfflineAlertType)) || alert.Type == ExternalProbeUnavailableAlertType),
				guestsOfflineDisabled && alert.CanonicalKind == string(alertspecs.AlertSpecKindPoweredState),
				dockerHostsOfflineDisabled && ((isConn && resourceType == "docker-host") || alert.Type == "docker-host-offline"),
				containersDisabled && (strings.HasPrefix(id, "docker-container-") || isDockerContainerAlert(alert)),
				servicesDisabled && (strings.HasPrefix(id, "docker-service-") || isDockerServiceAlert(alert)),
				primaryType != "" && ((kubernetesDisabled && isUnifiedKubernetesAlertType(primaryType)) ||
					(truenasDisabled && isUnifiedTrueNASAlertType(primaryType)) ||
					(vmwareDisabled && isUnifiedVMwareAlertType(primaryType))):
				toResolve = append(toResolve, storageKey)
			}
		}
		cleared = m.resolveConfigClearsNoLock(cleared, toResolve...)
	}

	resetDockerUpdateTracking := func() {
		m.dockerUpdateFirstSeen = make(map[string]time.Time)
		m.dockerUpdateFirstSeenByIdentity = make(map[string]time.Time)
		clear(m.dockerUpdateIdentityOwner)
		m.dockerUpdateLastObserved = make(map[string]time.Time)
	}
	if containersDisabled {
		m.dockerRestartTracking = make(map[string]*dockerRestartRecord)
		resetDockerUpdateTracking()
	} else if m.config.DockerDefaults.UpdateAlertDelayHours < 0 {
		cleared = m.clearDockerContainerUpdateAlertsLocked(cleared)
		resetDockerUpdateTracking()
	}
	return cleared
}

func alertPolicyFamilySwitchKey(resourceType string) string {
	keys := CanonicalResourceTypeKeys(alertconfig.CanonicalAlertResourceType(resourceType))
	if len(keys) == 0 {
		return ""
	}
	switch keys[0] {
	case "guest", "oci-container":
		return "vm"
	case hostDiskAlertResourceType, hostStorageAlertResourceType, hostSensorAlertResourceType:
		return "agent"
	default:
		return keys[0]
	}
}

func signalPolicyResourceType(metadata map[string]interface{}, specType string) string {
	if connType := ConnectionType(strings.TrimSpace(metadataStringValue(metadata, "connectionType"))); isPlatformConnectionType(connType) {
		return connectionPolicyThresholdType(connType)
	}
	if typeKey := alertPolicyFamilySwitchKey(metadataStringValue(metadata, "resourceType")); typeKey != "" {
		return typeKey
	}
	return alertPolicyFamilySwitchKey(specType)
}

func isOfflinePendingSpec(resourceID, subKey string) bool {
	return subKey == canonicalConnectivitySpecID(resourceID) ||
		subKey == canonicalPoweredStateSpecID(resourceID) ||
		subKey == canonicalDiscreteStateSpecID(resourceID, connectionDegradedStateKey) ||
		subKey == canonicalDiscreteStateSpecID(resourceID, externalProbeUnavailableStateKey) ||
		subKey == canonicalDiscreteStateSpecID(resourceID, "runtime-state")
}

func pendingAlertTypeKey(incident reducer.Incident) string {
	if typeKey := alertPolicyFamilySwitchKey(incident.ResourceType); typeKey != "" {
		return typeKey
	}
	if incident.Key == canonicalPoweredStateSpecID(incident.ResourceID) {
		return "vm"
	}
	if strings.HasPrefix(incident.ResourceID, "agent:") {
		return "agent"
	}
	if host, child, ok := dockerAlertResourcePath(&Alert{ResourceID: incident.ResourceID}); ok {
		if child == "" && host != "" {
			return "docker-host"
		}
		if strings.HasPrefix(child, "service/") {
			return "docker-service"
		}
		return "app-container"
	}
	if strings.HasPrefix(strings.TrimSpace(incident.ResourceID), "docker-service:") {
		return "docker-service"
	}
	return ""
}

var canonicalPendingMetricNames = map[string]string{
	"cpu": "cpu", "memory": "memory", "disk": "disk",
	"diskread": "diskRead", "diskwrite": "diskWrite",
	"networkin": "networkIn", "networkout": "networkOut",
	"temperature": "temperature", "disktemperature": "diskTemperature", "disk_temperature": "diskTemperature",
	"usage": "usage",
}

func (m *Manager) anyOverrideMatchingNoLock(prefix string, match func(ThresholdConfig) bool) bool {
	for id, override := range m.config.Overrides {
		if (prefix == "" || strings.HasPrefix(id, prefix)) && !override.Disabled && match(override) {
			return true
		}
	}
	return false
}

func (m *Manager) anyOverrideEnablesMetricNoLock(metric, prefix string) bool {
	return m.anyOverrideMatchingNoLock(prefix, func(override ThresholdConfig) bool {
		return liveHysteresisThreshold(getThresholdForMetric(override, metric))
	})
}

func (m *Manager) pendingPolicyDisabledNoLock(resourceID, typeKey, metric string, isOffline bool) bool {
	if typeKey != "" {
		if allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock(typeKey); allDisabled || (offlineDisabled && isOffline) {
			return true
		}
		switch typeKey {
		case "agent":
			bareHostID, _, _ := strings.Cut(stripHostResourcePrefix(resourceID), "/")
			linkedNodeID := m.hostAgentNodeLinks[bareHostID].nodeID
			thresholds := m.resolveHostThresholdsNoLock(bareHostID, linkedNodeID, "", "")
			if thresholds.Disabled || (isOffline && thresholds.DisableConnectivity) {
				return true
			}
			if metric != "" && metric != "diskTemperature" && !isHostNativeSensorResourceID(resourceID) {
				if metric == "disk" && isHostFilesystemResourceID(resourceID) {
					return !m.hostDiskUsageEnabledNoLock(resourceID, thresholds)
				}
				if !liveHysteresisThreshold(getThresholdForMetric(thresholds, metric)) {
					_, hasMachine := m.machineOverrideNoLock(bareHostID)
					return hasMachine || linkedNodeID != "" || !m.anyOverrideEnablesMetricNoLock(metric, "")
				}
			}
		case "vm", "system-container":
			guestID, diskKey, isFilesystem := strings.Cut(resourceID, "-disk-")
			thresholds := m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: typeKey, ResourceID: guestID}).Thresholds
			if thresholds.Disabled || (isOffline && thresholds.DisableConnectivity) {
				return true
			}
			if metric != "" {
				if isFilesystem && metric == "disk" {
					th, disabled := m.guestDiskUsageThresholdNoLock(nil, guestID, diskKey, thresholds.Disk)
					if disabled {
						return true
					}
					thresholds.Disk = th
				}
				if !liveHysteresisThreshold(getThresholdForMetric(thresholds, metric)) && !slices.ContainsFunc(m.config.CustomRules, func(r CustomAlertRule) bool {
					return r.Enabled && !r.Thresholds.Disabled && liveHysteresisThreshold(getThresholdForMetric(r.Thresholds, metric))
				}) {
					return true
				}
			}
		case "docker-host":
			if override, ok := m.lookupDockerHostOverrideNoLock("", resourceID); ok && (override.Disabled || (isOffline && override.DisableConnectivity)) {
				return true
			}
		case "app-container":
			if m.config.DisableAllDockerHosts {
				return true
			}
			hostID, child, found := dockerAlertResourcePath(&Alert{ResourceID: resourceID})
			containerName, containerID := "", child
			if name, isNameRef := strings.CutPrefix(child, dockerNameReferencePrefix); isNameRef {
				containerName, containerID = name, ""
			}
			if found && child != "" && matchesDockerIgnoredPrefix(containerName, containerID, m.config.DockerIgnoredContainerPrefixes) {
				return true
			}
			override, ok := m.lookupDockerContainerOverrideNoLock(hostID, containerName, resourceID)
			if ok && override.Disabled {
				return true
			}
			hostPrefix := ""
			if found && hostID != "" {
				hostPrefix = "docker:" + hostID + "/"
			}
			if isOffline {
				if disableState, _ := m.dockerContainerStatePolicyNoLock(override, ok); disableState &&
					(ok || !m.anyOverrideMatchingNoLock(hostPrefix, func(ov ThresholdConfig) bool {
						return !ov.DisableConnectivity && ov.PoweredOffSeverity != ""
					})) {
					return true
				}
			}
			if metric != "" {
				thresholds := m.dockerContainerDefaultThresholdsNoLock()
				if ok {
					thresholds = m.applyThresholdOverride(thresholds, override)
				}
				if !liveHysteresisThreshold(getThresholdForMetric(thresholds, metric)) && (ok || !m.anyOverrideEnablesMetricNoLock(metric, hostPrefix)) {
					return true
				}
			}
		case "proxmox-disk":
			if metric == "diskTemperature" && !liveHysteresisThreshold(m.proxmoxDiskTemperatureThresholdNoLock("", true)) {
				return true
			}
		case "docker-service":
			if m.config.DisableAllDockerHosts {
				return true
			}
		case "pmg":
		default:
			thresholds := m.effectiveAlertPolicyNoLock(alertPolicyQuery{
				TypeKey: typeKey, ResourceID: resourceID, DiskTypeUnknown: typeKey == "truenas-disk",
			}).Thresholds
			if thresholds.Disabled || (isOffline && thresholds.DisableConnectivity) {
				return true
			}
			if metric != "" && !liveHysteresisThreshold(getThresholdForMetric(thresholds, metric)) {
				if _, ok := m.thresholdOverrideForResourceNoLock(resourceID); typeKey != "storage" || ok || !m.anyOverrideEnablesMetricNoLock(metric, "") {
					return true
				}
			}
		}
	}
	override, ok := m.thresholdOverrideForResourceNoLock(resourceID)
	return ok && (override.Disabled || (isOffline && override.DisableConnectivity))
}

// availabilityResourceDisabledNoLock reports whether a resource's own policy
// switches alerts off for availability checks, ignoring family-wide switches.
func (m *Manager) availabilityResourceDisabledNoLock(resourceID, resourceType string) bool {
	if override, ok := m.thresholdOverrideForResourceNoLock(resourceID); ok && override.Disabled {
		return true
	}
	switch typeKey := alertPolicyFamilySwitchKey(resourceType); typeKey {
	case "vm", "system-container":
		return m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: typeKey, ResourceID: resourceID}).Thresholds.Disabled
	case "agent":
		bareHostID, _, _ := strings.Cut(stripHostResourcePrefix(resourceID), "/")
		linkedNodeID := m.hostAgentNodeLinks[bareHostID].nodeID
		return m.resolveHostThresholdsNoLock(bareHostID, linkedNodeID, "", "").Disabled
	case "app-container":
		hostID, child, _ := dockerAlertResourcePath(&Alert{ResourceID: resourceID})
		containerName := ""
		if name, isNameRef := strings.CutPrefix(child, dockerNameReferencePrefix); isNameRef {
			containerName = name
		}
		override, ok := m.lookupDockerContainerOverrideNoLock(hostID, containerName, resourceID)
		return ok && override.Disabled
	}
	return false
}

// dropDisabledPendingRunsNoLock discards pending reducer confirmations and
// intent grace belonging to disabled resource, metric, or offline policies so
// toggling a switch off and back on between polls never reuses stale runs.
// Caller must hold m.mu.
func (m *Manager) dropDisabledPendingRunsNoLock() bool {
	intentChanged := false
	for key, pending := range m.intentPending {
		if pending.Signal == string(AlertIntentSignalAvailability) {
			if m.availabilityResourceDisabledNoLock(pending.ResourceID, pending.ResourceType) {
				intentChanged = m.clearIntentPendingNoLock(key) || intentChanged
			}
			continue
		}
		isOffline := pending.Signal == string(AlertIntentSignalOffline)
		metric := ""
		if raw, ok := strings.CutPrefix(pending.Signal, "metric."); ok {
			metric = canonicalPendingMetricNames[strings.ToLower(strings.TrimSpace(raw))]
		}
		disabled := false
		if strings.EqualFold(strings.TrimSpace(pending.ResourceType), "connection") {
			disabled = m.connectionDegradedPendingDisabledNoLock(pending.ResourceID, "")
		} else {
			disabled = m.pendingPolicyDisabledNoLock(pending.ResourceID, alertPolicyFamilySwitchKey(pending.ResourceType), metric, isOffline)
		}
		if disabled {
			intentChanged = m.clearIntentPendingNoLock(key) || intentChanged
		}
	}
	for storageKey := range m.unifiedIncidentConfirmations {
		meta, hasMeta := m.unifiedIncidentPendingMeta[storageKey]
		resourceID := meta.resourceID
		if resourceID == "" {
			resourceID, _, _ = strings.Cut(storageKey, canonicalStateSeparator)
		}
		disabled := false
		if hasMeta && meta.isAvailability {
			disabled = m.availabilityResourceDisabledNoLock(resourceID, meta.typeKey)
		} else if meta.typeKey == "app-container" && m.dockerContainerResourceMutedNoLock(resourceID) {
			disabled = true
		} else {
			disabled = m.pendingPolicyDisabledNoLock(resourceID, meta.typeKey, "", false)
		}
		if disabled {
			m.clearUnifiedIncidentPendingNoLock(storageKey)
		}
	}
	if m.core == nil {
		return intentChanged
	}
	m.core.DropPendingMatching(func(incident reducer.Incident) bool {
		if incident.Key == canonicalDiscreteStateSpecID(incident.ResourceID, connectionDegradedStateKey) {
			return m.connectionDegradedPendingDisabledNoLock(incident.ResourceID, incident.ResourceType)
		}
		if isIndependentResourcePendingSpec(incident.ResourceID, incident.Key) {
			return false
		}
		switch {
		case strings.HasSuffix(incident.Key, "-backup-age"):
			return !m.config.BackupAlertsEnabled() || !hasEffectiveBackupThresholds(m.config.BackupDefaults, m.config.Overrides)
		case strings.Contains(incident.Key, "/snapshot:"):
			return !m.config.SnapshotAlertsEnabled()
		case incident.Key == incident.ResourceID+"-restart-loop" && (m.config.DockerDefaults.RestartCount <= 0 || m.config.DockerDefaults.RestartWindow <= 0),
			incident.Key == incident.ResourceID+"-memory-limit" && m.config.DockerDefaults.MemoryWarnPct <= 0 && m.config.DockerDefaults.MemoryCriticalPct <= 0,
			incident.Key == incident.ResourceID+"-image-update" && m.config.DockerDefaults.UpdateAlertDelayHours < 0:
			return true
		}
		typeKey := pendingAlertTypeKey(incident)
		if typeKey == "pmg" && pmgSpecDisabledByDefaults(incident.Key, m.config.PMGDefaults) {
			return true
		}
		metric := ""
		if raw, ok := strings.CutPrefix(incident.Key, "metric-threshold:"); ok {
			metric = canonicalPendingMetricNames[strings.ToLower(strings.TrimSpace(raw))]
		}
		return m.pendingPolicyDisabledNoLock(incident.ResourceID, typeKey, metric, isOfflinePendingSpec(incident.ResourceID, incident.Key))
	})
	return intentChanged
}

// resolveConfigClearsNoLock settles the original alert occurrences while
// policy is locked, retaining only public IDs for later diagnostics.
func (m *Manager) resolveConfigClearsNoLock(cleared []string, alertIDs ...string) []string {
	for _, id := range alertIDs {
		if publicID, ok := m.resolveActiveAlertNoLock(id); ok {
			cleared = append(cleared, publicID)
		}
	}
	return cleared
}

// dockerAlertResourcePath splits the alert's resource ID after the "docker:"
// scheme into the host and the child path, matching the IDs built by
// DockerHostResourceID ("<host>"), DockerContainerResourceID
// ("<host>/<container ID>" or "<host>/name:<name>") and
// DockerServiceResourceID ("<host>/service/<service ID>" or
// "<host>/service/name:<name>"). child is empty for a host's own alert. A
// name can contain anything, so callers classify by the first segment of
// child, never by searching the whole path. Canonical alerts are stored under
// "<resourceID>::<specID>" state IDs, so the legacy "docker-container-" /
// "docker-service-" alert-ID prefixes never match them.
func dockerAlertResourcePath(alert *Alert) (host, child string, ok bool) {
	if alert == nil {
		return "", "", false
	}
	path, found := strings.CutPrefix(strings.TrimSpace(alert.ResourceID), "docker:")
	if !found {
		return "", "", false
	}
	host, child, _ = strings.Cut(path, "/")
	return host, child, true
}

// Docker host and Swarm service alerts share the scheme with containers.
func (m *Manager) dockerContainerResourceMutedNoLock(resourceID string) bool {
	if len(m.config.DockerMutedContainerHosts) == 0 {
		return false
	}
	hostID, child, ok := dockerAlertResourcePath(&Alert{ResourceID: resourceID})
	return ok && child != "" && !strings.HasPrefix(child, "service/") && m.config.DockerMutedContainerHosts[hostID]
}

// A mute affects existing and future containers, including pending-only
// confirmation windows. A subsequent unmute starts a new observation window.
func (m *Manager) reconcileMutedDockerContainersNoLock() []string {
	if len(m.config.DockerMutedContainerHosts) == 0 {
		return nil
	}
	var cleared []string
	changed := false
	for key, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) {
			continue
		}
		muted := m.dockerContainerResourceMutedNoLock(alert.ResourceID)
		if !muted {
			hostID := alertMetadataString(alert, "hostId")
			muted = m.config.DockerMutedContainerHosts[hostID] && isLegacyDockerHostContainerAlert(alert, models.DockerHost{ID: hostID})
		}
		if muted {
			alert.Resolution = &AlertResolution{Reason: AlertResolutionContainerRuntimeMuted}
			m.clearDockerContainerUpdateStateLocked(alert)
			cleared = m.resolveConfigClearsNoLock(cleared, key)
			changed = true
		}
	}
	if droppedCore, intentChanged := m.dropOperationalPendingRunsNoLock(func(resourceID, _ string) bool {
		return m.dockerContainerResourceMutedNoLock(resourceID)
	}); droppedCore > 0 || intentChanged {
		changed = true
	}
	for id := range m.dockerRestartTracking {
		if m.dockerContainerResourceMutedNoLock(id) {
			delete(m.dockerRestartTracking, id)
		}
	}
	for id := range m.dockerUpdateFirstSeen {
		if m.dockerContainerResourceMutedNoLock(id) {
			delete(m.dockerUpdateFirstSeen, id)
			delete(m.dockerUpdateLastObserved, id)
		}
	}
	for key, hostID := range m.dockerUpdateIdentityOwner {
		if m.config.DockerMutedContainerHosts[hostID] {
			m.forgetDockerUpdateIdentityNoLock(key)
		}
	}
	if changed {
		m.saveActiveAlertsAsync("Docker container alerts muted on runtime")
	}
	return cleared
}

func isDockerContainerAlert(alert *Alert) bool {
	_, child, ok := dockerAlertResourcePath(alert)
	return ok && child != "" && !strings.HasPrefix(child, "service/")
}

func isDockerServiceAlert(alert *Alert) bool {
	if alert != nil && strings.HasPrefix(strings.TrimSpace(alert.ResourceID), "docker-service:") {
		return true
	}
	_, child, ok := dockerAlertResourcePath(alert)
	return ok && strings.HasPrefix(child, "service/")
}

func alertPrimaryResourceType(alert *Alert) string {
	keys := CanonicalResourceTypeKeys(alertMetadataString(alert, "resourceType"))
	primary := ""
	if len(keys) > 0 {
		primary = keys[0]
	}
	if isUnifiedModernPlatformAlertType(primary) || alert == nil {
		return primary
	}
	switch strings.ToLower(alertMetadataString(alert, "incidentProvider")) {
	case string(ConnectionTypeTrueNAS):
		return "truenas-system"
	case string(ConnectionTypeVMware):
		return "vmware-host"
	}
	switch platformAlertOwner(alert).Platform {
	case ConnectionTypeTrueNAS:
		return "truenas-system"
	case ConnectionTypeVMware:
		return "vmware-host"
	}
	return primary
}

func isConnectivityAlert(alert *Alert) bool {
	if alert == nil {
		return false
	}
	return alert.CanonicalKind == string(alertspecs.AlertSpecKindConnectivity) ||
		alert.Type == "connectivity" || alert.Type == "offline" ||
		alert.Type == HostOfflineAlertType || alert.Type == "docker-host-offline"
}

func isPMGAlert(alert *Alert, alertID, resourceTypeMeta string) bool {
	if resourceTypeMeta == "pmg" || strings.HasPrefix(alertID, "pmg-offline-") {
		return true
	}
	switch alert.Type {
	case "queue-depth", "queue-total", "queue-deferred", "queue-hold", "message-age":
		return true
	}
	return strings.HasPrefix(alert.Type, "quarantine-") || strings.HasPrefix(alert.Type, "anomaly-")
}

func dockerAlertNumericValue(alert *Alert, metadataKey string) float64 {
	if alert.Value > 0 {
		return alert.Value
	}
	if metadataKey != "" {
		if value, ok := metadataFloatValue(alert.Metadata, metadataKey); ok && value > 0 {
			return value
		}
	}
	return 0
}

func dockerSeverityThresholdResolved(alert *Alert, warn, crit int, metadataKey string) bool {
	if warn <= 0 && crit <= 0 {
		return true
	}
	value := dockerAlertNumericValue(alert, metadataKey)
	return value > 0 && (warn <= 0 || value < float64(warn)) && (crit <= 0 || value < float64(crit))
}

func isDockerContainerSpecialAlertType(alertType string) bool {
	switch alertType {
	case "docker-container-health", "docker-container-state",
		"docker-container-restart-loop", "docker-container-oom-kill",
		"docker-container-memory-limit":
		return true
	}
	return false
}

func (m *Manager) guestAlertSuppressedByPolicyNoLock(alert *Alert, resourceID string, requireExplicitTagsForWhitelist bool) bool {
	if alert == nil || (alert.Type == "backup-age" && metadataBoolValue(alert.Metadata, "orphaned")) {
		return false
	}
	guestID := strings.TrimSpace(resourceID)
	if identity, ok := parseGuestAlertIdentity(guestID); ok && strings.HasPrefix(identity.resourceSuffix, "-disk-") {
		guestID = strings.TrimSuffix(guestID, identity.resourceSuffix)
	}
	policy := m.resolveGuestAlertPolicyNoLock(guestSnapshotFromAlert(alert, guestID))
	if policy.SuppressionReason == "" {
		return false
	}
	if requireExplicitTagsForWhitelist && policy.SuppressionReason == "tag-whitelist" {
		_, hasTags := alert.Metadata["tags"]
		return hasTags
	}
	return true
}

func (m *Manager) reevaluateResourcePolicyNoLock(typeKey string, thresholds ThresholdConfig, alert *Alert, metricType string) (*HysteresisThreshold, bool, bool) {
	allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock(typeKey)
	if allDisabled || thresholds.Disabled {
		return nil, true, true
	}
	if isConnectivityAlert(alert) {
		return nil, offlineDisabled || thresholds.DisableConnectivity, true
	}
	return getThresholdForMetric(thresholds, metricType), false, false
}

type alertConfigResolutionReason uint8

const (
	configBelowClear alertConfigResolutionReason = iota
	configBelowTrigger
	configResolved
)

type alertConfigResolutionDiagnostic struct {
	alertID   string
	reason    alertConfigResolutionReason
	value     float64
	threshold float64 // the original threshold for a clear, or the new trigger
	clear     float64
}

func (d alertConfigResolutionDiagnostic) emit() {
	switch d.reason {
	case configBelowClear:
		log.Info().
			Str("alertID", d.alertID).
			Float64("value", d.value).
			Float64("oldThreshold", d.threshold).
			Float64("newClearThreshold", d.clear).
			Msg("Resolving alert due to threshold change")
	case configBelowTrigger:
		log.Info().
			Str("alertID", d.alertID).
			Float64("value", d.value).
			Float64("newTrigger", d.threshold).
			Float64("newClear", d.clear).
			Msg("Resolving alert - value now below trigger threshold after config change")
	case configResolved:
		log.Info().
			Str("alertID", d.alertID).
			Msg("Alert auto-resolved after configuration change")
	}
}

// reevaluateActiveAlertsLocked re-evaluates all active alerts against the current configuration.
// The caller holds m.mu and emits the returned diagnostics after unlocking.
func (m *Manager) reevaluateActiveAlertsLocked() []alertConfigResolutionDiagnostic {
	if len(m.activeAlerts) == 0 {
		return nil
	}

	var diagnostics []alertConfigResolutionDiagnostic
	report := logging.IsLevelEnabled(zerolog.InfoLevel)
	alertsToResolve := make([]string, 0)
	resolve := func(storageKey string) { alertsToResolve = append(alertsToResolve, storageKey) }
	levelChanged := false

	for storageKey, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		alertID := effectiveAlertID(alert, storageKey)
		backfillCanonicalIdentity(alert)
		if alert.Type == packageUpdateAlert || IsRequestedAlertType(alert.Type) || IsSystemAlert(alert) {
			// Package alerts retire silently on policy changes, Patrol requested
			// alerts carry their own limit, and system alerts report Pulse health.
			continue
		}
		if alert.Type == "docker-container-update" || strings.HasPrefix(alertID, "docker-container-update-") {
			if m.shouldResolveDockerContainerUpdateAlertLocked(alert) {
				resolve(storageKey)
			}
			continue
		}
		resourceID, metricType := alert.ResourceID, alert.Type
		if resourceID == "" || metricType == "" {
			parts := strings.Split(alertID, "-")
			if len(parts) < 2 {
				continue
			}
			metricType = parts[len(parts)-1]
			resourceID = strings.Join(parts[:len(parts)-1], "-")
		}

		resourceTypeMeta := alertconfig.CanonicalAlertResourceType(alertMetadataString(alert, "resourceType"))
		resourceTypeKeys := CanonicalResourceTypeKeys(resourceTypeMeta)
		primaryResourceType := alertPrimaryResourceType(alert)

		if connectionType, ok := connectionTypeFromAlert(alert); ok {
			if m.connectionDegradedPolicyDisabledNoLock(resourceID, metadataStringValue(alert.Metadata, "policyResourceID"), connectionType) {
				resolve(storageKey)
			}
			continue
		}

		if availabilityCheckOfAlert(alert) != "" {
			if m.availabilityResourceDisabledNoLock(resourceID, resourceTypeMeta) ||
				(slices.Contains(resourceTypeKeys, "guest") && m.resolveGuestAlertThresholdsNoLock(alert, resourceID).Disabled) ||
				(slices.Contains(resourceTypeKeys, "agent") && m.resolveHostAlertThresholdsNoLock(alert, resourceID).Disabled) {
				resolve(storageKey)
			}
			continue
		}

		if alert.Type == "snapshot-age" || alert.Type == "backup-age" {
			// Backup and snapshot posture alerts have their own global switches
			// (BackupDefaults / SnapshotDefaults), independent of DisableAllGuests.
			guestThresholds := m.resolveGuestAlertThresholdsNoLock(alert, resourceID)
			if guestThresholds.Disabled ||
				m.guestAlertSuppressedByPolicyNoLock(alert, resourceID, true) ||
				(alert.Type == "snapshot-age" && !snapshotAlertStillTriggered(alert, m.resolvedSnapshotAlertConfigNoLock(guestThresholds))) ||
				(alert.Type == "backup-age" && !backupAlertStillTriggered(alert, m.resolvedBackupAlertConfigNoLock(guestThresholds))) {
				resolve(storageKey)
			}
			continue
		}

		var threshold *HysteresisThreshold
		isNodeResource := primaryResourceType == "node" ||
			(primaryResourceType == "" && !strings.Contains(resourceID, ":") && (alert.Instance == "Node" || alert.Instance == alert.Node))
		isStorageResource := slices.Contains(resourceTypeKeys, "storage") ||
			alert.Instance == "Storage" || strings.Contains(alert.ResourceID, ":storage/")

		switch {
		case isPMGAlert(alert, alertID, resourceTypeMeta):
			allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock("pmg")
			override, hasOverride := m.thresholdOverrideForResourceNoLock(resourceID)
			if allDisabled || (hasOverride && override.Disabled) ||
				(isConnectivityAlert(alert) && (offlineDisabled || (hasOverride && override.DisableConnectivity))) ||
				pmgAlertResolvedByDefaults(alert, m.config.PMGDefaults) {
				resolve(storageKey)
			}
			continue

		case isUnifiedModernPlatformAlertType(primaryResourceType):
			if m.unifiedPlatformAlertsDisabledNoLock(primaryResourceType) {
				resolve(storageKey)
				continue
			}
			query := alertPolicyQuery{TypeKey: primaryResourceType, ResourceID: resourceID}
			if primaryResourceType == "truenas-disk" {
				// Judge the alert against its disk type's threshold; an alert
				// without a recorded disk type uses the lowest per-type trigger.
				diskType, known := alert.Metadata["diskType"].(string)
				query.DiskType, query.DiskTypeUnknown = diskType, !known
			}
			thresholds := m.effectiveAlertPolicyNoLock(query).Thresholds
			if thresholds.Disabled {
				resolve(storageKey)
				continue
			}
			threshold = getThresholdForMetric(thresholds, metricType)

		case primaryResourceType == proxmoxDiskResourceType:
			// Proxmox disk temperature alerts use the disk temperature policy.
			if metricType != proxmoxDiskTemperatureMetric {
				continue
			}
			diskType, known := alert.Metadata["diskType"].(string)
			threshold = m.proxmoxDiskTemperatureThresholdNoLock(diskType, !known)

		case slices.Contains(resourceTypeKeys, "agent") ||
			alert.Type == HostOfflineAlertType || alert.Type == ExternalProbeUnavailableAlertType:
			allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock("agent")
			thresholds := m.resolveHostAlertThresholdsNoLock(alert, resourceID)
			if allDisabled || thresholds.Disabled {
				resolve(storageKey)
				continue
			}
			if isConnectivityAlert(alert) || alert.Type == ExternalProbeUnavailableAlertType {
				if offlineDisabled || thresholds.DisableConnectivity {
					resolve(storageKey)
				}
				continue
			}
			if isHostSMARTRiskAlertType(metricType) {
				smartThresholds, crcMinimumDelta := hostSMARTRiskThresholds(thresholds)
				if hostSMARTRiskRulesOff(alert, smartThresholds, crcMinimumDelta) {
					resolve(storageKey)
				}
				continue
			}
			threshold = getThresholdForMetric(thresholds, metricType)

		case resourceTypeMeta == "docker-host" || alert.Type == "docker-host-offline":
			allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock("docker-host")
			override, hasOverride := m.lookupDockerHostOverrideNoLock(alertMetadataString(alert, "hostId"), resourceID)
			if allDisabled || (hasOverride && override.Disabled) ||
				(isConnectivityAlert(alert) && (offlineDisabled || (hasOverride && override.DisableConnectivity))) {
				resolve(storageKey)
			}
			continue

		case resourceTypeMeta == "docker-service" || isDockerServiceAlert(alert) || strings.HasPrefix(alertID, "docker-service-"):
			allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("docker-service")
			override, hasOverride := m.thresholdOverrideForResourceNoLock(resourceID)
			isUpdateState := alert.CanonicalSpecID == canonicalDiscreteStateSpecID(resourceID, "update-state")
			if allDisabled || m.config.DisableAllDockerHosts || (hasOverride && override.Disabled) ||
				(!isUpdateState && dockerSeverityThresholdResolved(alert, m.config.DockerDefaults.ServiceWarnGapPct, m.config.DockerDefaults.ServiceCritGapPct, "percentMissing")) {
				resolve(storageKey)
			}
			continue

		case resourceTypeMeta == "app-container" || isDockerContainerAlert(alert) || isDockerContainerSpecialAlertType(alert.Type):
			if allDisabled, _ := m.alertPolicyTypeSwitchesNoLock("app-container"); allDisabled || m.config.DisableAllDockerHosts {
				resolve(storageKey)
				continue
			}
			containerName := strings.TrimSpace(alert.ResourceName)
			if containerName == "" {
				containerName = alertMetadataString(alert, "containerName")
			}
			containerID := strings.ToLower(alertMetadataString(alert, "containerId"))
			hostID := alertMetadataString(alert, "hostId")
			if matchesDockerIgnoredPrefix(strings.ToLower(containerName), containerID, m.config.DockerIgnoredContainerPrefixes) {
				resolve(storageKey)
				continue
			}
			override, hasOverride := m.lookupDockerContainerOverrideNoLock(hostID, containerName, resourceID)
			if hasOverride && override.Disabled {
				resolve(storageKey)
				continue
			}
			switch alert.Type {
			case "docker-container-state":
				if disableState, severity := m.dockerContainerStatePolicyNoLock(override, hasOverride); disableState {
					resolve(storageKey)
				} else if alert.Level != severity {
					alert.Level = severity
					m.setActiveRecoveryAlert(alert, storageKey)
					levelChanged = true
				}
				continue
			case "docker-container-restart-loop":
				restarts := dockerAlertNumericValue(alert, "recentRestarts")
				if m.config.DockerDefaults.RestartCount <= 0 || m.config.DockerDefaults.RestartWindow <= 0 ||
					(restarts > 0 && restarts <= float64(m.config.DockerDefaults.RestartCount)) {
					resolve(storageKey)
				}
				continue
			case "docker-container-memory-limit":
				if dockerSeverityThresholdResolved(alert, m.config.DockerDefaults.MemoryWarnPct, m.config.DockerDefaults.MemoryCriticalPct, "limitPercent") {
					resolve(storageKey)
				}
				continue
			case "docker-container-health", "docker-container-oom-kill":
				continue
			}
			thresholds := m.dockerContainerDefaultThresholdsNoLock()
			if hasOverride {
				thresholds = m.applyThresholdOverride(thresholds, override)
			}
			threshold = getThresholdForMetric(thresholds, metricType)

		case isNodeResource, isStorageResource, resourceTypeMeta == "pbs" || alert.Instance == "PBS":
			typeKey, thresholds := "pbs", ThresholdConfig{}
			switch {
			case isNodeResource:
				typeKey, thresholds = "node", m.resolveResourceThresholds("node", resourceID)
			case isStorageResource:
				typeKey = "storage"
				thresholds = m.effectiveAlertPolicyNoLock(alertPolicyQuery{TypeKey: "storage", ResourceID: resourceID, StorageAliases: storagePolicyAliases(alert)}).Thresholds
			default:
				thresholds = m.resolveResourceThresholds("pbs", resourceID)
			}
			var resolved, done bool
			if threshold, resolved, done = m.reevaluateResourcePolicyNoLock(typeKey, thresholds, alert, metricType); done {
				if resolved {
					resolve(storageKey)
				}
				continue
			}

		case primaryResourceType == "" || slices.Contains(resourceTypeKeys, "guest"):
			allDisabled, offlineDisabled := m.alertPolicyTypeSwitchesNoLock("vm")
			guestThresholds := m.resolveGuestAlertThresholdsNoLock(alert, resourceID)
			if allDisabled || guestThresholds.Disabled || m.guestAlertSuppressedByPolicyNoLock(alert, resourceID, false) {
				resolve(storageKey)
				continue
			}
			if alert.Type == "powered-off" {
				if offlineDisabled || guestThresholds.DisableConnectivity {
					resolve(storageKey)
				} else if severity := NormalizePoweredOffSeverity(guestThresholds.PoweredOffSeverity); alert.Level != severity {
					alert.Level = severity
					m.setActiveRecoveryAlert(alert, storageKey)
					levelChanged = true
				}
				continue
			}
			threshold = getThresholdForMetric(guestThresholds, metricType)

		default:
			if override, ok := m.thresholdOverrideForResourceNoLock(resourceID); ok && override.Disabled {
				resolve(storageKey)
			}
			continue
		}

		// Provider-owned incidents and other non-metric alerts are not threshold
		// observations. An unrelated config save must leave their lifecycle and
		// acknowledgement state intact; only their evaluator (or an explicit
		// resource-disable policy handled above) can resolve them.
		if !isMetricThresholdAlertType(metricType) {
			continue
		}

		// The override may be stored under the resource's registry ID, which
		// cannot be matched yet. The next observation judges the alert.
		if m.overrideIdentityPendingNoLock(resourceID) {
			continue
		}

		if threshold == nil || threshold.Trigger <= 0 {
			resolve(storageKey)
			continue
		}

		// A forecast alert is open because the storage is about to fill, while
		// usage is still below the threshold. Only the forecast can clear it.
		if alertMetadataString(alert, capacityAlertOriginKey) == capacityAlertOriginForecast {
			continue
		}

		// buildCanonicalMetricSpec keeps a clear level only below the trigger,
		// and without one the evaluator keeps firing at the trigger itself.
		clearThreshold := threshold.Clear
		hasRecoveryBand := clearThreshold > 0 && clearThreshold < threshold.Trigger

		// While usage is between the trigger and the clear level, alert.Value is
		// the last breach. A raised trigger is judged by the current reading, or
		// the alert stays open below a trigger it never reached. Raised means
		// above the trigger that reading was held against, so neither an unrelated
		// save nor a level that came with a new node link ends the hold.
		value := alert.Value
		if status := alert.MetricStatus; status != nil && status.Value < value && threshold.Trigger > status.Trigger {
			value = status.Value
		}

		if hasRecoveryBand && value <= clearThreshold {
			resolve(storageKey)
			if report {
				diagnostics = append(diagnostics, alertConfigResolutionDiagnostic{
					alertID: alertID, reason: configBelowClear, value: value, threshold: alert.Threshold, clear: clearThreshold,
				})
			}
		} else if value < threshold.Trigger {
			resolve(storageKey)
			if report {
				diagnostics = append(diagnostics, alertConfigResolutionDiagnostic{
					alertID: alertID, reason: configBelowTrigger, value: value, threshold: threshold.Trigger, clear: clearThreshold,
				})
			}
		}
	}

	for _, storageKey := range alertsToResolve {
		if publicID, ok := m.resolveActiveAlertNoLock(storageKey); ok && report {
			diagnostics = append(diagnostics, alertConfigResolutionDiagnostic{alertID: publicID, reason: configResolved})
		}
	}

	if levelChanged {
		m.saveActiveAlertsAsync("config update")
	}
	return diagnostics
}

// GetConfig returns a copy of the alert configuration that the caller owns.
// Callers encode, persist and edit it outside m.mu, and UpdateConfig
// normalizes the maps it is handed in place, so a copy that shared the live
// config's maps let a save or a re-apply write them while evaluation read
// them, which Go aborts as a concurrent map write.
func (m *Manager) GetConfig() AlertConfig {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.config.Clone()
}

func clonePtr[T any](value *T) *T {
	if value == nil {
		return nil
	}
	clone := *value
	return &clone
}

func cloneThreshold(threshold *HysteresisThreshold) *HysteresisThreshold {
	return clonePtr(threshold)
}

func copyPtr[T any](dst **T, src *T) {
	if src != nil {
		*dst = clonePtr(src)
	}
}

func copyThreshold(dst **HysteresisThreshold, src *HysteresisThreshold) {
	if src != nil {
		*dst = ensureHysteresisThreshold(clonePtr(src))
	}
}

func (m *Manager) applyThresholdOverride(base ThresholdConfig, override ThresholdConfig) ThresholdConfig {
	result := base

	if override.Disabled {
		result.Disabled = true
	}
	if override.DisableConnectivity {
		result.DisableConnectivity = true
	} else if override.PoweredOffSeverity != "" {
		// An override carrying an explicit powered-off severity is that row's
		// offline control set to warning/critical, so it re-enables
		// connectivity alerts over a disabled default. A per-row "off" is
		// stored as DisableConnectivity=true and takes the branch above.
		result.DisableConnectivity = false
	}
	if override.PoweredOffSeverity != "" {
		result.PoweredOffSeverity = NormalizePoweredOffSeverity(override.PoweredOffSeverity)
	}

	copyThreshold(&result.CPU, override.CPU)
	copyThreshold(&result.Memory, override.Memory)
	copyThreshold(&result.Disk, override.Disk)
	copyThreshold(&result.DiskRead, override.DiskRead)
	copyThreshold(&result.DiskWrite, override.DiskWrite)
	copyThreshold(&result.NetworkIn, override.NetworkIn)
	copyThreshold(&result.NetworkOut, override.NetworkOut)
	copyThreshold(&result.Temperature, override.Temperature)
	copyThreshold(&result.DiskTemperature, override.DiskTemperature)
	copyPtr(&result.SMARTHealthFailure, override.SMARTHealthFailure)
	copyPtr(&result.SMARTReallocated, override.SMARTReallocated)
	copyPtr(&result.SMARTPending, override.SMARTPending)
	copyPtr(&result.SMARTUncorrectable, override.SMARTUncorrectable)
	copyPtr(&result.SMARTMediaErrors, override.SMARTMediaErrors)
	copyPtr(&result.SMARTCRCErrorDelta, override.SMARTCRCErrorDelta)
	copyPtr(&result.SMARTLifeWarning, override.SMARTLifeWarning)
	copyPtr(&result.SMARTLifeCritical, override.SMARTLifeCritical)
	copyPtr(&result.SMARTSpareWarning, override.SMARTSpareWarning)
	copyPtr(&result.SMARTSpareCritical, override.SMARTSpareCritical)
	copyThreshold(&result.Usage, override.Usage)
	if override.Backup != nil {
		backup := override.Backup.Clone()
		result.Backup = &backup
	}
	copyPtr(&result.Snapshot, override.Snapshot)

	if override.Note != nil {
		note := strings.TrimSpace(*override.Note)
		if note == "" {
			result.Note = nil
		} else {
			noteCopy := note
			result.Note = &noteCopy
		}
	}

	return result
}

// ensureHysteresisThreshold ensures a threshold has hysteresis configured.
func ensureHysteresisThreshold(threshold *HysteresisThreshold) *HysteresisThreshold {
	if threshold == nil {
		return nil
	}
	if threshold.Clear <= 0 {
		threshold.Clear = threshold.Trigger - 5.0 // Default 5% margin
	}
	return threshold
}

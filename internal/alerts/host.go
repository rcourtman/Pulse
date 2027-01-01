package alerts

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/fsfilters"
	"github.com/rs/zerolog/log"
)

const HostOfflineAlertType = "host-offline"

type smartCounterSnapshot struct {
	Serial        string
	WWN           string
	UDMACRCErrors int64
	LastObserved  time.Time
}

// isAnotherDisk reports whether the snapshot was taken from a different disk.
// An identity missing from either side proves nothing.
func (s smartCounterSnapshot) isAnotherDisk(disk models.HostDiskSMART) bool {
	if serial := strings.TrimSpace(disk.Serial); serial != "" && s.Serial != "" {
		return !strings.EqualFold(serial, s.Serial)
	}
	wwn := strings.TrimSpace(disk.WWN)
	return wwn != "" && s.WWN != "" && !strings.EqualFold(wwn, s.WWN)
}

func hostResourceID(hostID string) string {
	trimmed := strings.TrimSpace(hostID)
	if trimmed == "" {
		return "agent:unknown"
	}
	return fmt.Sprintf("agent:%s", trimmed)
}

// Every alert CheckHost raises about something other than the machine itself
// (a filesystem, disk, array or custom sensor) targets a child resource ID,
// and the alert card's monitoring policy writes to that ID. These alerts
// name their own type so the card does not describe retiring the machine.
// Each type keeps "agent" among its alert policy keys
// (config.CanonicalResourceTypeKeys), so agent thresholds and switches still
// govern them.
const (
	hostDiskAlertResourceType    = "agent-disk"    // filesystems, disk temperatures, SMART disks
	hostStorageAlertResourceType = "agent-storage" // RAID and Unraid arrays
	hostSensorAlertResourceType  = "agent-sensor"  // custom sensors
)

func hostBaseMetadata(host models.Host) map[string]interface{} {
	baseMetadata := map[string]interface{}{
		"resourceType":       "agent",
		alertPlatformTypeKey: string(unifiedresources.SourceAgent),
		"hostId":             host.ID,
		"hostname":           host.Hostname,
		"displayName":        host.DisplayName,
		"platform":           host.Platform,
		"osName":             host.OSName,
		"osVersion":          host.OSVersion,
		"agentVersion":       host.AgentVersion,
		"architecture":       host.Architecture,
	}
	if linkedNodeID := strings.TrimSpace(host.LinkedNodeID); linkedNodeID != "" {
		baseMetadata["linkedNodeId"] = linkedNodeID
	}
	if linkedVMID := strings.TrimSpace(host.LinkedVMID); linkedVMID != "" {
		baseMetadata["linkedVmId"] = linkedVMID
	}
	if linkedContainerID := strings.TrimSpace(host.LinkedContainerID); linkedContainerID != "" {
		baseMetadata["linkedContainerId"] = linkedContainerID
	}
	if len(host.Tags) > 0 {
		baseMetadata["tags"] = append([]string(nil), host.Tags...)
	}
	return baseMetadata
}

// hostChildAlertMetadata clones a host's base alert metadata for an alert
// about something the agent reports rather than the machine itself.
func hostChildAlertMetadata(base map[string]interface{}, resourceType string) map[string]interface{} {
	metadata := cloneMetadata(base)
	metadata["resourceType"] = resourceType
	return metadata
}

func stripHostResourcePrefix(resourceID string) string {
	trimmed := strings.TrimSpace(resourceID)
	trimmed = strings.TrimPrefix(trimmed, "agent:")
	return strings.TrimSpace(trimmed)
}

func hostBaseName(host models.Host) string {
	if name := strings.TrimSpace(host.DisplayName); name != "" {
		return name
	}
	if name := strings.TrimSpace(host.Hostname); name != "" {
		return name
	}
	if host.ID != "" {
		return host.ID
	}
	return "Agent"
}

func hostDisplayName(host models.Host) string {
	base := hostBaseName(host)

	// When a host agent is linked to a Proxmox node/VM/container, qualify its
	// name so its alerts are not confused with the linked resource's alerts.
	if strings.TrimSpace(host.LinkedNodeID) != "" ||
		strings.TrimSpace(host.LinkedVMID) != "" ||
		strings.TrimSpace(host.LinkedContainerID) != "" {
		if strings.EqualFold(base, "Agent") {
			return "Host Agent"
		}
		if !strings.Contains(strings.ToLower(base), "host agent") {
			return fmt.Sprintf("%s (Host Agent)", base)
		}
	}

	return base
}

func hostInstanceName(host models.Host) string {
	if platform := strings.TrimSpace(host.Platform); platform != "" {
		return platform
	}
	if osName := strings.TrimSpace(host.OSName); osName != "" {
		return osName
	}
	return "Agent"
}

// resolveHostThresholdsNoLock resolves the effective thresholds for a host agent.
// Explicit host-agent overrides win. Otherwise, linked node/guest overrides are
// inherited so the host agent follows the logical resource it augments.
// Callers must hold m.mu when reading config through this helper.
func (m *Manager) resolveHostThresholdsNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID string) ThresholdConfig {
	base := m.defaultThresholdsForResourceType("agent")

	if override, exists := m.hostThresholdOverrideNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID); exists {
		return m.applyThresholdOverride(base, override)
	}

	return base
}

// machineOverrideNoLock looks up the machine's own row before link inheritance.
func (m *Manager) machineOverrideNoLock(hostID string) (ThresholdConfig, bool) {
	if hostID = strings.TrimSpace(hostID); hostID != "" {
		// Prefer the Machine-scoped key ("agent:<hostID>") before legacy bare
		// keys so Machine and Docker host overrides stay independent when both
		// share a bare host ID (#7546).
		bareID := stripHostResourcePrefix(hostID)
		if bareID != "" {
			if override, exists := m.config.Overrides[hostResourceID(bareID)]; exists {
				return override, true
			}
		}
		if override, exists := m.thresholdOverrideForResourceNoLock(hostID); exists {
			return override, true
		}
		if bareID != "" && bareID != hostID {
			if override, exists := m.thresholdOverrideForResourceNoLock(bareID); exists {
				return override, true
			}
		}
	}
	return ThresholdConfig{}, false
}

// CPU and memory are handed to the reporting agent individually. An unrelated
// machine edit must not hide the node limit when CheckNode releases that metric.
// Other policies (including per-filesystem and guest settings) keep whole-row
// precedence. Callers must hold m.mu.
func (m *Manager) hostThresholdOverrideNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID string) (ThresholdConfig, bool) {
	machine, hasMachine := m.machineOverrideNoLock(hostID)
	if hasMachine && (machine.Disabled || (machine.CPU != nil && machine.Memory != nil)) {
		return machine, true
	}
	if linkedNodeID = strings.TrimSpace(linkedNodeID); linkedNodeID != "" {
		if node, ok := m.thresholdOverrideForResourceNoLock(linkedNodeID); ok {
			if !hasMachine {
				return node, true
			}
			if !node.Disabled {
				machine.CPU = cmp.Or(machine.CPU, node.CPU)
				machine.Memory = cmp.Or(machine.Memory, node.Memory)
			}
		}
	}
	if hasMachine {
		return machine, true
	}

	if linkedVMID = strings.TrimSpace(linkedVMID); linkedVMID != "" {
		if override, exists := lookupGuestOverride(m.config.Overrides, nil, linkedVMID); exists {
			return override, true
		}
	}

	if linkedContainerID = strings.TrimSpace(linkedContainerID); linkedContainerID != "" {
		if override, exists := lookupGuestOverride(m.config.Overrides, nil, linkedContainerID); exists {
			return override, true
		}
	}

	return ThresholdConfig{}, false
}

// resolveHostAlertThresholdsNoLock resolves thresholds for persisted host-agent alerts.
// Alert metadata carries the link context needed to inherit node/guest overrides.
// Callers must hold m.mu when reading config through this helper.
func (m *Manager) resolveHostAlertThresholdsNoLock(alert *Alert, resourceID string) ThresholdConfig {
	hostID := stripHostResourcePrefix(resourceID)
	if idx := strings.Index(hostID, "/"); idx >= 0 {
		hostID = hostID[:idx]
	}

	linkedNodeID := ""
	linkedVMID := ""
	linkedContainerID := ""
	if alert != nil {
		if metadataHostID := metadataStringValue(alert.Metadata, "hostId"); metadataHostID != "" {
			hostID = metadataHostID
		}
		linkedNodeID = metadataStringValue(alert.Metadata, "linkedNodeId")
		linkedVMID = metadataStringValue(alert.Metadata, "linkedVmId")
		linkedContainerID = metadataStringValue(alert.Metadata, "linkedContainerId")
	}

	thresholds := m.resolveHostThresholdsNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID)
	// A disk temperature alert is judged against the per-type threshold
	// CheckHost evaluates for that disk, so a config save does not resolve an
	// alert the next report would raise again.
	if alert != nil && alert.Type == "diskTemperature" {
		override, exists := m.hostThresholdOverrideNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID)
		overridden := exists && override.DiskTemperature != nil
		if diskType, known := alert.Metadata["diskType"].(string); known || overridden {
			thresholds.DiskTemperature = m.hostDiskTemperatureThresholdNoLock(thresholds.DiskTemperature, overridden, diskType)
		} else {
			// Alerts persisted before CheckHost recorded diskType carry no
			// disk type until their next firing evaluation.
			thresholds.DiskTemperature = m.lowestHostDiskTemperatureThresholdNoLock(thresholds.DiskTemperature)
		}
	}
	// A native sensor alert is judged by its own override's temperature alone,
	// as CheckHost judges it, never by the host's or a linked node's CPU
	// temperature threshold. A removed or disabled override resolves it.
	if alert != nil && isHostNativeSensorResourceID(resourceID) {
		thresholds.Temperature = m.hostNativeSensorThresholdNoLock(strings.TrimSpace(resourceID))
	}
	// A filesystem alert is judged by the threshold CheckHost evaluates that
	// filesystem against, so a config save does not resolve an alert its
	// override or per-type fill threshold still holds. A disabled filesystem
	// resolves with no threshold, as CheckHost clears it.
	if alert != nil && alert.Type == "disk" && isHostFilesystemResourceID(resourceID) {
		override, exists := m.hostThresholdOverrideNoLock(hostID, linkedNodeID, linkedVMID, linkedContainerID)
		thresholds.Disk, _ = m.hostDiskUsageThresholdNoLock(strings.TrimSpace(resourceID), metadataStringValue(alert.Metadata, "device"), thresholds.Disk, exists && override.Disk != nil)
	}
	return thresholds
}

// isHostFilesystemResourceID reports whether resourceID names one agent
// filesystem ("agent:<host>/disk:<label>") rather than the host itself.
func isHostFilesystemResourceID(resourceID string) bool {
	_, child, ok := strings.Cut(stripHostResourcePrefix(resourceID), "/")
	return ok && strings.HasPrefix(child, "disk:")
}

// Used only when a caller has no configured alert manager.
var factoryHostFilesystemPolicy = &Manager{config: DefaultAlertConfig()}

// HostFilesystemPolicy returns the resource ID and fill threshold used by CheckHost.
// Reading it does not advance the alert's activation or recovery timers.
func (m *Manager) HostFilesystemPolicy(host models.Host, disk models.Disk) (string, float64) {
	if m == nil {
		m = factoryHostFilesystemPolicy
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	disabled, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	thresholds := m.resolveHostThresholdsNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	id, _ := hostDiskResourceID(host, disk)
	if !m.config.Enabled || disabled || thresholds.Disabled {
		return id, 0
	}
	override, exists := m.hostThresholdOverrideNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	threshold, _ := m.hostDiskUsageThresholdNoLock(id, disk.Device, thresholds.Disk, exists && override.Disk != nil)
	if threshold == nil {
		return id, 0
	}
	return id, threshold.Trigger
}

// hostDiskUsageThresholdNoLock resolves the usage threshold one agent
// filesystem is judged by: the filesystem's own override, then an explicit
// host or inherited disk override, then the fill threshold for its hardware
// type while the host's disk alerting is on, then the host's disk threshold. disabled reports an override that switches the
// filesystem's alerts off, and then the threshold is nil. CheckHost and
// config-save reevaluation both resolve through it. An override or per-type
// threshold is returned as an owned copy, so normalizing it never writes into
// the live config. Callers must hold m.mu.
func (m *Manager) hostDiskUsageThresholdNoLock(diskResourceID, device string, hostDisk *HysteresisThreshold, hostDiskOverridden bool) (threshold *HysteresisThreshold, disabled bool) {
	if override, ok := m.config.Overrides[diskResourceID]; ok {
		if override.Disabled {
			return nil, true
		}
		if override.Disk != nil {
			return ensureHysteresisThreshold(cloneThreshold(override.Disk)), false
		}
	}
	if !hostDiskOverridden && hostDisk != nil && hostDisk.Trigger > 0 {
		if hwType := inferDiskHardwareType(device); hwType != "" {
			if byType, ok := m.config.DiskFillByType[hwType]; ok {
				return &byType, false
			}
		}
	}
	return hostDisk, false
}

func sanitizeHostComponent(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return "unknown"
	}

	var builder strings.Builder
	lastHyphen := false
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
			builder.WriteRune(r)
			lastHyphen = false
		case r >= '0' && r <= '9':
			builder.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen {
				builder.WriteRune('-')
				lastHyphen = true
			}
		}
	}

	sanitized := strings.Trim(builder.String(), "-")
	if sanitized == "" {
		return "unknown"
	}
	return sanitized
}

// sanitizeRAIDDevice sanitizes RAID device names for use in resource IDs.
func sanitizeRAIDDevice(device string) string {
	// Remove /dev/ prefix if present
	device = strings.TrimPrefix(device, "/dev/")
	return sanitizeHostComponent(device)
}

func hostDiskResourceIDWithPrefix(host models.Host, disk models.Disk, resourcePrefix string) (string, string) {
	label := strings.TrimSpace(disk.Mountpoint)
	if label == "" {
		label = strings.TrimSpace(disk.Device)
	}
	if label == "" {
		label = "disk"
	}
	resourceID := fmt.Sprintf("%s/disk:%s", resourcePrefix, sanitizeHostComponent(label))
	resourceName := fmt.Sprintf("%s (%s)", hostDisplayName(host), label)
	return resourceID, resourceName
}

func hostDiskResourceID(host models.Host, disk models.Disk) (string, string) {
	return hostDiskResourceIDWithPrefix(host, disk, hostResourceID(host.ID))
}

func hostSMARTDiskResourceID(host models.Host, disk models.HostDiskSMART) (string, string) {
	label := strings.TrimSpace(strings.TrimPrefix(disk.Device, "/dev/"))
	if label == "" {
		label = strings.TrimSpace(disk.Serial)
	}
	if label == "" {
		label = strings.TrimSpace(disk.WWN)
	}
	if label == "" {
		label = strings.TrimSpace(disk.Model)
	}
	if label == "" {
		label = "smart-disk"
	}

	resourceID := fmt.Sprintf("%s/disk:%s", hostResourceID(host.ID), sanitizeHostComponent(label))
	resourceName := fmt.Sprintf("%s (%s)", hostDisplayName(host), label)
	return resourceID, resourceName
}

// CheckHost evaluates host agent telemetry for alerts.
func (m *Manager) CheckHost(host models.Host) {
	if host.ID == "" {
		return
	}

	// Cache display name so host alerts show the user-configured name.
	m.UpdateNodeDisplayName("", host.Hostname, host.DisplayName)

	// Fresh telemetry marks the host as online and clears offline tracking.
	m.HandleHostOnline(host)

	// Apply the link outcome in report order, including disabled exits.
	reportSeq := m.beginHostAgentReport(host.ID)

	m.mu.RLock()
	alertsEnabled := m.config.Enabled
	disableAllAgents, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	thresholds := m.resolveHostThresholdsNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	// An explicit disk temperature override (host or inherited linked-resource)
	// beats the per-type defaults in DiskTempByType.
	diskTempOverridden := false
	diskOverridden := false
	if override, exists := m.hostThresholdOverrideNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID); exists {
		diskTempOverridden = override.DiskTemperature != nil
		diskOverridden = override.Disk != nil
	}
	m.mu.RUnlock()

	// While this agent evaluates nothing, its linked node keeps its own usage
	// alerts; the link is registered below once the evaluated metrics are known.
	if !alertsEnabled {
		m.applyHostAgentNodeLink(hostAgentNodeLink{agentID: host.ID}, reportSeq)
		m.interruptAllRunsWhileDisabled()
		return
	}

	if disableAllAgents || thresholds.Disabled {
		m.applyHostAgentNodeLink(hostAgentNodeLink{agentID: host.ID}, reportSeq)
		m.clearHostEvaluationAlerts(host.ID)
		return
	}

	resourceID := hostResourceID(host.ID)
	resourceName := hostDisplayName(host)
	nodeName := strings.TrimSpace(host.Hostname)
	instanceName := hostInstanceName(host)

	baseMetadata := hostBaseMetadata(host)
	m.syncHostCustomSensorAlerts(host, nodeName, instanceName, baseMetadata)
	m.syncHostNativeSensorAlerts(host, nodeName, instanceName, baseMetadata)

	cpuEvaluated := false
	if thresholds.CPU != nil {
		cpuMetadata := cloneMetadata(baseMetadata)
		cpuMetadata["metric"] = "cpu"
		cpuMetadata["cpuUsagePercent"] = host.CPUUsage
		if host.CPUCount > 0 {
			cpuMetadata["cpuCount"] = host.CPUCount
		}
		spec, err := buildCanonicalMetricSpec(resourceID, resourceName, unifiedresources.ResourceTypeAgent, "cpu", thresholds.CPU)
		if err != nil {
			log.Warn().
				Err(err).
				Str("resourceID", resourceID).
				Str("host", resourceName).
				Msg("Skipping invalid canonical host CPU metric spec")
		} else {
			cpuEvaluated = m.checkMetricWithCanonicalSpec(spec, resourceName, nodeName, instanceName, "agent", host.CPUUsage, thresholds.CPU, &metricOptions{Metadata: cpuMetadata})
		}
	} else {
		m.releaseHostUsageMetric(resourceID, resourceName, nodeName, instanceName, unifiedresources.ResourceTypeAgent, "agent", "cpu")
	}

	memoryEvaluated := false
	if thresholds.Memory != nil {
		memMetadata := cloneMetadata(baseMetadata)
		memMetadata["metric"] = "memory"
		memMetadata["memoryUsagePercent"] = host.Memory.Usage
		if host.Memory.Total > 0 {
			memMetadata["memoryTotalBytes"] = host.Memory.Total
			memMetadata["memoryUsedBytes"] = host.Memory.Used
			memMetadata["memoryFreeBytes"] = host.Memory.Free
		}
		spec, err := buildCanonicalMetricSpec(resourceID, resourceName, unifiedresources.ResourceTypeAgent, "memory", thresholds.Memory)
		if err != nil {
			log.Warn().
				Err(err).
				Str("resourceID", resourceID).
				Str("host", resourceName).
				Msg("Skipping invalid canonical host memory metric spec")
		} else if !host.Memory.HasKnownUsage() && !spec.Disabled {
			m.interruptMetricRun(spec)
		} else {
			memoryEvaluated = m.checkMetricWithCanonicalSpec(spec, resourceName, nodeName, instanceName, "agent", host.Memory.Usage, thresholds.Memory, &metricOptions{Metadata: memMetadata})
		}
	} else if thresholds.Memory == nil {
		m.releaseHostUsageMetric(resourceID, resourceName, nodeName, instanceName, unifiedresources.ResourceTypeAgent, "agent", "memory")
	}

	if thresholds.DiskTemperature != nil && thresholds.DiskTemperature.Trigger > 0 {
		// Each disk is judged on the temperature it shows: its SMART row's
		// reading, or the one the host's Unraid inventory reports for it when
		// the agent's probe returned none, and the inventory's reading for a
		// disk only the inventory lists.
		readings := unifiedresources.HostDiskTemperatureReadings(host)
		seenDiskTemps := make(map[string]struct{}, len(readings))
		excludedDiskTemps := make(map[string]struct{})
		judgedDiskTemps := make(map[string]judgedHostDiskTemperature, len(readings))
		judgedOrder := make([]string, 0, len(readings))
		for _, disk := range readings {
			tempResourceID := hostDiskTemperatureResourceID(host.ID, disk.Device)
			// A disk the agent's --disk-exclude patterns match is out of
			// monitoring, so the Unraid inventory's reading raises nothing
			// for it either.
			if disk.UnraidOnly && fsfilters.MatchesDeviceExclude(disk.Device, host.DiskExclude) {
				excludedDiskTemps[tempResourceID] = struct{}{}
				continue
			}
			// A listed disk in standby, or without a current temperature after
			// a failed probe, is still present. Its alert holds until a fresh
			// reading resolves it instead of clearing and re-raising.
			seenDiskTemps[tempResourceID] = struct{}{}
			if !disk.Collected() {
				continue
			}
			m.mu.RLock()
			threshold := m.hostDiskTemperatureThresholdNoLock(thresholds.DiskTemperature, diskTempOverridden, disk.DiskType)
			m.mu.RUnlock()
			// Sources that disagree on a disk's identity can show two disks
			// on one device. Its alert judges the reading that stands highest
			// against its own disk type's threshold.
			candidate := judgedHostDiskTemperature{reading: disk, threshold: threshold}
			if judged, ok := judgedDiskTemps[tempResourceID]; !ok {
				judgedOrder = append(judgedOrder, tempResourceID)
			} else if !candidate.outranks(judged) {
				continue
			}
			judgedDiskTemps[tempResourceID] = candidate
		}
		for _, tempResourceID := range judgedOrder {
			disk := judgedDiskTemps[tempResourceID].reading
			effectiveTempThreshold := judgedDiskTemps[tempResourceID].threshold

			tempResourceName := fmt.Sprintf("%s (%s Temp)", hostDisplayName(host), disk.Device)

			diskTempMetadata := hostChildAlertMetadata(baseMetadata, hostDiskAlertResourceType)
			diskTempMetadata["metric"] = "diskTemperature"
			diskTempMetadata["device"] = disk.Device
			diskTempMetadata["temperature"] = disk.Temperature
			diskTempMetadata["model"] = disk.Model
			diskTempMetadata["diskType"] = disk.DiskType
			spec, err := buildCanonicalMetricSpec(tempResourceID, tempResourceName, unifiedresources.ResourceType("agent-disk"), "diskTemperature", effectiveTempThreshold)
			if err != nil {
				log.Warn().
					Err(err).
					Str("resourceID", tempResourceID).
					Str("host", resourceName).
					Str("device", disk.Device).
					Msg("Skipping invalid canonical host disk temperature metric spec")
				m.interruptHostDiskTemperatureRun(tempResourceID)
				continue
			}

			m.checkMetricWithCanonicalSpec(spec, tempResourceName, nodeName, disk.Device, "agent", float64(disk.Temperature), effectiveTempThreshold, &metricOptions{Metadata: diskTempMetadata})
			m.rememberHostDiskTemperaturePending(host, models.HostDiskSMART{Type: disk.DiskType}, tempResourceID)
		}
		// A present disk without any collected source interrupts pending timing.
		// Another usable source for the same device keeps its run continuous.
		for tempResourceID := range seenDiskTemps {
			if _, observed := judgedDiskTemps[tempResourceID]; !observed {
				m.interruptHostDiskTemperatureRun(tempResourceID)
			}
		}
		// An excluded disk's alert from before the exclusion resolves now,
		// whatever the SMART list holds, unless another listed disk shares it.
		for tempResourceID := range seenDiskTemps {
			delete(excludedDiskTemps, tempResourceID)
		}
		m.clearHostDiskTemperatureResources(excludedDiskTemps)
		// An empty SMART list means collection failed or is unsupported for
		// this report, not that every disk left, so existing alerts are held.
		if len(host.Sensors.SMART) > 0 {
			// A disk missing from consecutive non-empty reports was removed,
			// replaced or renamed, so no later reading will resolve its alert.
			m.cleanupHostDiskTemperatureAlerts(host.ID, seenDiskTemps)
		} else {
			m.interruptHostDiskTemperatureRunsExcept(host.ID, seenDiskTemps)
		}
	} else {
		// Disk temperature alerting is off for this host, so no later reading
		// will resolve an alert it raised while it was on.
		m.clearHostDiskTemperatureAlerts(host.ID)
	}

	seenDisks := make(map[string]struct{}, len(host.Disks))
	// A linked node's disk metric is this agent's summary filesystem (root when
	// reported), so the agent owns it only while it evaluates that filesystem.
	summaryDiskResourceID := ""
	if summary, ok := models.SummaryDisk(host.Disks); ok {
		summaryDiskResourceID, _ = hostDiskResourceID(host, summary)
	} else if host.LinkedNodeID != "" {
		// SummaryDisk needs capacity. A still-listed filesystem whose
		// capacity disappeared retains its established identity, not a
		// usable reading, so its held alert still prevents a node duplicate.
		m.mu.RLock()
		previous := m.hostAgentNodeLinks[host.ID]
		m.mu.RUnlock()
		if previous.nodeID == host.LinkedNodeID {
			for _, disk := range host.Disks {
				if id, _ := hostDiskResourceID(host, disk); id == previous.summaryDiskResourceID {
					summaryDiskResourceID = id
					break
				}
			}
		}
	}
	evaluatesSummaryDisk := false
	summaryDiskLive := false
	if host.LinkedNodeID != "" && !m.linkedNodeDisksUnpolled(host.LinkedNodeID) {
		// The node's disk poll merges this agent's SMART rows and alerts on
		// them. Preserve its ownership even when this report carries no list.
		m.clearHostSMARTDiskAlerts(host.ID)
	} else {
		var seenSMARTDisks map[string]struct{}
		if len(host.Sensors.SMART) > 0 {
			seenSMARTDisks = make(map[string]struct{}, len(host.Sensors.SMART))
			for _, disk := range host.Sensors.SMART {
				diskResourceID, diskName := hostSMARTDiskResourceID(host, disk)
				seenSMARTDisks[diskResourceID] = struct{}{}
				m.syncHostSMARTDiskRiskAlerts(host, disk, diskResourceID, diskName, nodeName, instanceName, baseMetadata, thresholds)
			}
		}
		m.cleanupHostSMARTDiskAlerts(host.ID, seenSMARTDisks, thresholds)
	}

	filesystemID := func(disk models.Disk) string {
		id, _ := hostDiskResourceID(host, disk)
		return id
	}
	for _, disk := range worstPerSharedID(host.Disks, filesystemID, func(a, b models.Disk) bool {
		id := filesystemID(a)
		return m.hostFilesystemStanding(id, a, thresholds.Disk, diskOverridden).
			outranks(m.hostFilesystemStanding(id, b, thresholds.Disk, diskOverridden))
	}) {
		diskResourceID, diskName := hostDiskResourceID(host, disk)
		seenDisks[diskResourceID] = struct{}{}

		m.mu.RLock()
		effectiveDiskThreshold, diskDisabled := m.hostDiskUsageThresholdNoLock(diskResourceID, disk.Device, thresholds.Disk, diskOverridden)
		m.mu.RUnlock()
		if diskDisabled {
			m.releaseHostUsageMetric(diskResourceID, diskName, nodeName, instanceName, unifiedresources.ResourceType("agent-disk"), "agent-disk", "disk")
			continue
		}

		// Skip if no threshold configured (nil)
		// We DO NOT skip if Trigger <= 0 because we need to call checkMetric to clear any existing alerts.
		if effectiveDiskThreshold == nil {
			m.releaseHostUsageMetric(diskResourceID, diskName, nodeName, instanceName, unifiedresources.ResourceType("agent-disk"), "agent-disk", "disk")
			continue
		}

		diskMetadata := hostChildAlertMetadata(baseMetadata, hostDiskAlertResourceType)
		diskMetadata["metric"] = "disk"
		diskMetadata["mountpoint"] = disk.Mountpoint
		diskMetadata["device"] = disk.Device
		diskMetadata["diskType"] = disk.Type
		diskMetadata["diskUsagePercent"] = disk.Usage
		if disk.Total > 0 {
			diskMetadata["diskTotalBytes"] = disk.Total
			diskMetadata["diskUsedBytes"] = disk.Used
			diskMetadata["diskFreeBytes"] = disk.Free
		}
		spec, err := buildCanonicalMetricSpec(diskResourceID, diskName, unifiedresources.ResourceType("agent-disk"), "disk", effectiveDiskThreshold)
		if err != nil {
			log.Warn().
				Err(err).
				Str("resourceID", diskResourceID).
				Str("host", resourceName).
				Str("mountpoint", disk.Mountpoint).
				Msg("Skipping invalid canonical host disk metric spec")
			continue
		}

		evaluated := false
		if _, observed := unifiedresources.DiskUsagePercent(disk); !observed && !spec.Disabled {
			// An unavailable listed filesystem neither recovers an incident
			// nor completes activation/recovery timing across the gap.
			m.interruptMetricRun(spec)
		} else {
			evaluated = m.checkMetricWithCanonicalSpec(spec, diskName, nodeName, instanceName, "agent-disk", disk.Usage, effectiveDiskThreshold, &metricOptions{Metadata: diskMetadata})
		}
		if diskResourceID == summaryDiskResourceID {
			summaryDiskLive = liveHysteresisThreshold(effectiveDiskThreshold)
			evaluatesSummaryDisk = evaluated
		}
	}

	m.reconcileHostFilesystemObservationGaps(host, seenDisks)
	if len(host.Disks) > 0 {
		// A non-empty replacement inventory retains its existing removal
		// semantics. An empty report cannot establish every disk's removal.
		m.cleanupHostDiskAlerts(host, seenDisks)
	} else if host.LinkedNodeID != "" {
		// Retain only the already-established summary identity, not a new
		// reading, while its open alert still owns the linked node's disk.
		m.mu.RLock()
		previous := m.hostAgentNodeLinks[host.ID]
		m.mu.RUnlock()
		if previous.nodeID == host.LinkedNodeID {
			summaryDiskResourceID = previous.summaryDiskResourceID
			summaryDiskLive = previous.disk
		}
	}

	// The linked node releases the usage metrics this agent covers and keeps
	// the rest, so deduplication never leaves the machine unmonitored. A metric
	// is covered while the current config lets the agent evaluate it and the
	// agent either evaluated it this report or still holds an alert or run for
	// it: a missing reading or a warming evaluation window then keeps the
	// agent's alert as the single source instead of opening a node duplicate,
	// while an agent with no usable evidence and nothing open hands the metric
	// to the node.
	m.applyHostAgentNodeLink(hostAgentNodeLink{
		agentID:               host.ID,
		agentName:             resourceName,
		nodeID:                host.LinkedNodeID,
		cpu:                   liveHysteresisThreshold(thresholds.CPU) && (cpuEvaluated || m.hostAgentMetricOpen(resourceID, "cpu")),
		memory:                liveHysteresisThreshold(thresholds.Memory) && (memoryEvaluated || m.hostAgentMetricOpen(resourceID, "memory")),
		disk:                  summaryDiskLive && (evaluatesSummaryDisk || m.hostAgentMetricOpen(summaryDiskResourceID, "disk")),
		summaryDiskResourceID: summaryDiskResourceID,
	}, reportSeq)

	if host.Unraid != nil {
		m.resetHostUnraidAbsences(host.ID)
		m.syncHostUnraidStorageAlert(host, nodeName, instanceName, resourceName, baseMetadata)
	} else {
		m.reconcileMissingHostUnraid(host)
	}

	// Clear vendor-managed system-array alerts even when host state has already
	// been normalized to exclude them.
	m.clearVendorManagedHostRAIDAlerts(host)

	// Check RAID arrays for degraded or failed state
	if len(host.RAID) > 0 {
		for _, array := range worstPerSharedID(host.RAID,
			func(array models.HostRAIDArray) string { return sanitizeRAIDDevice(array.Device) },
			func(a, b models.HostRAIDArray) bool { return hostRAIDArrayRank(a) > hostRAIDArrayRank(b) },
		) {
			// Skip vendor-managed system arrays that are not customer-facing storage pools.
			if storagehealth.IsVendorManagedSystemRAIDArray(host, array) {
				// Still clear any existing alerts for these devices
				raidSpecResourceID := fmt.Sprintf("%s/raid:%s", hostResourceID(host.ID), sanitizeRAIDDevice(array.Device))
				m.clearAlert(buildCanonicalStateID(raidSpecResourceID, raidSpecResourceID+"-health"))
				continue
			}

			raidResourceID := fmt.Sprintf("host-%s-raid-%s", host.ID, sanitizeRAIDDevice(array.Device))
			raidName := fmt.Sprintf("%s - %s (%s)", resourceName, array.Device, array.Level)
			raidSpecResourceID := fmt.Sprintf("%s/raid:%s", hostResourceID(host.ID), sanitizeRAIDDevice(array.Device))

			raidMetadata := hostChildAlertMetadata(baseMetadata, hostStorageAlertResourceType)
			raidMetadata["metric"] = "raid"
			raidMetadata["raidDevice"] = array.Device
			raidMetadata["raidLevel"] = array.Level
			raidMetadata["raidState"] = array.State
			if array.RequiredDevices > 0 {
				raidMetadata["raidRequiredDevices"] = array.RequiredDevices
			}
			raidMetadata["raidTotalDevices"] = array.TotalDevices
			raidMetadata["raidActiveDevices"] = array.ActiveDevices
			raidMetadata["raidFailedDevices"] = array.FailedDevices
			raidMetadata["raidSpareDevices"] = array.SpareDevices
			if array.UUID != "" {
				raidMetadata["raidUUID"] = array.UUID
			}
			if array.RebuildPercent > 0 {
				raidMetadata["raidRebuildPercent"] = array.RebuildPercent
			}
			if array.Operation != "" {
				raidMetadata["raidOperation"] = array.Operation
			}

			alertID := fmt.Sprintf("host-%s-raid-%s", host.ID, sanitizeRAIDDevice(array.Device))
			assessment := storagehealth.AssessHostRAIDArray(array)
			result, _ := m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
				SpecID:         raidSpecResourceID + "-health",
				Signal:         "host-raid",
				Codes:          raidAssessmentCodes,
				Reasons:        assessment.Reasons,
				AlertID:        alertID,
				AlertType:      "raid",
				SpecResourceID: raidSpecResourceID,
				ResourceID:     raidResourceID,
				ResourceName:   raidName,
				ResourceType:   unifiedresources.ResourceTypeAgent,
				Node:           nodeName,
				Instance:       instanceName,
				Metadata:       raidMetadata,
				MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
					message := strings.Join(storageHealthReasonSummaries(assessment.Reasons), "; ")
					switch result.State.Severity {
					case alertspecs.AlertSeverityCritical:
						return message, float64(array.FailedDevices), 0
					case alertspecs.AlertSeverityWarning:
						return message, array.RebuildPercent, 100
					default:
						return message, 0, 0
					}
				},
			})

			if result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated {
				switch result.State.Severity {
				case alertspecs.AlertSeverityCritical:
					log.Error().
						Str("host", resourceName).
						Str("hostID", host.ID).
						Str("raidDevice", array.Device).
						Str("raidLevel", array.Level).
						Int("failedDevices", array.FailedDevices).
						Msg("CRITICAL: RAID array degraded")
				case alertspecs.AlertSeverityWarning:
					log.Warn().
						Str("host", resourceName).
						Str("hostID", host.ID).
						Str("raidDevice", array.Device).
						Str("raidLevel", array.Level).
						Float64("rebuildPercent", array.RebuildPercent).
						Msg("WARNING: RAID array rebuilding")
				}
			}
		}
	}

	// Release alerts for arrays a complete inventory no longer lists.
	m.reconcileRetiredHostRAIDAlerts(host)
}

// HandleHostOnline clears offline tracking and alerts for a host agent.
func (m *Manager) HandleHostOnline(host models.Host) {
	if host.ID == "" {
		return
	}
	m.clearOnlineConnectivityAlert(hostResourceID(host.ID), "host offline intent cleared")
}

func (m *Manager) clearHostEvaluationAlerts(hostID string) {
	m.clearHostMetricAlerts(hostID)
	m.clearHostDiskAlerts(hostID)
	m.clearHostRAIDAlerts(hostID)
	m.clearHostUnraidAlerts(hostID)
	m.clearHostCustomSensorAlerts(hostID)
	m.clearHostNativeSensorAlerts(hostID)
	m.clearHostDiskTemperatureAlerts(hostID)
}

// hostOwnsAlert reports whether an agent raised alert.
func hostOwnsAlert(alert *Alert, hostID string) bool {
	if isIndependentResourceAlert(alert) {
		return false
	}
	resourceID := hostResourceID(hostID)
	return strings.HasPrefix(alert.ResourceID, resourceID+"/") || hostRAIDAlertArrayKey(alert, hostID) != "" ||
		(alert.ResourceID == resourceID && (alert.Type == "cpu" || alert.Type == "memory" || alert.Type == HostOfflineAlertType))
}

// HasOpenHostAlerts reports whether an alert an agent raised is still open.
func (m *Manager) HasOpenHostAlerts(hostID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, alert := range m.activeAlerts {
		if alert != nil && hostOwnsAlert(alert, hostID) {
			return true
		}
	}
	return false
}

// closeHostAlerts closes every alert an agent raised. The resolution says why
// that was not a recovery.
func (m *Manager) closeHostAlerts(hostID string, resolution *AlertResolution, matches func(*Alert) bool) {
	m.mu.RLock()
	var toClose []string
	for storageKey, alert := range m.activeAlerts {
		if alert == nil {
			continue
		}
		if hostOwnsAlert(alert, hostID) && (matches == nil || matches(alert)) {
			toClose = append(toClose, storageKey)
		}
	}
	m.mu.RUnlock()
	for _, storageKey := range toClose {
		m.clearAlertWithResolution(storageKey, resolution)
	}
}

// isHostStorageOperationAlert reports whether a RAID or Unraid alert rests only
// on an operation in progress, such as a rebuild or a parity check. A RAID alert
// is a warning only while rebuilding.
func isHostStorageOperationAlert(alert *Alert) bool {
	if alert.Type == "raid" {
		return alert.Level == AlertLevelWarning
	}
	codes := hostSMARTRiskCodes(alert.Metadata["riskCodes"])
	return alert.Type == "storage-topology" && len(codes) == 1 && codes[0] == "unraid_sync_active"
}

// HandleHostRemoved clears alerts and tracking when a host agent is deleted.
// Whoever heard about them is told they closed, not that they recovered.
func (m *Manager) HandleHostRemoved(host models.Host) {
	if host.ID == "" {
		return
	}

	// The removed agent no longer owns its linked node's usage alerts.
	m.unregisterHostAgentNodeLink(host.ID)
	m.mu.Lock()
	delete(m.silentHostAgents, host.ID)
	m.mu.Unlock()

	m.closeHostAlerts(host.ID, &AlertResolution{Reason: AlertResolutionAgentRemoved}, nil)
	// Only pending runs and tracking are left to drop.
	m.HandleHostOnline(host)
	m.clearHostEvaluationAlerts(host.ID)
}

// interruptHostUsageMetricRuns drops pending CPU, memory and filesystem usage
// runs and restarts firing recovery runs for one host agent, without opening or
// resolving anything. The first report after the gap starts a fresh run.
func (m *Manager) interruptHostUsageMetricRuns(hostID string) {
	resourceID := hostResourceID(hostID)
	filesystemPrefix := resourceID + "/disk:"
	m.mu.Lock()
	changed := false
	for _, metric := range []string{"cpu", "memory"} {
		changed = m.interruptMetricRunNoLock(resourceID, canonicalMetricSpecID(resourceID, metric), canonicalMetricStateID(resourceID, metric)) || changed
	}
	filesystems := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(filesystems, func(id string) bool { return strings.HasPrefix(id, filesystemPrefix) })
	}
	for _, alert := range m.activeAlerts {
		if alert != nil && alert.Type == "disk" && strings.HasPrefix(alert.ResourceID, filesystemPrefix) {
			filesystems[alert.ResourceID] = struct{}{}
		}
	}
	diskSignal := MetricAlertIntentSignal("disk")
	for _, pending := range m.intentPending {
		if pending.Signal == diskSignal && strings.HasPrefix(pending.ResourceID, filesystemPrefix) {
			filesystems[pending.ResourceID] = struct{}{}
		}
	}
	for filesystem := range filesystems {
		changed = m.interruptMetricRunNoLock(filesystem, canonicalMetricSpecID(filesystem, "disk"), canonicalMetricStateID(filesystem, "disk")) || changed
	}
	m.mu.Unlock()
	if changed {
		m.saveActiveAlertsAsync("host telemetry expired")
	}
}

// HandleHostTelemetryExpired handles an agent whose reporting lease ended.
// Connectivity is a separate signal evaluated by HandleHostOffline. The agent's
// silence says nothing about its machine, so open alerts stay open until it
// reports again or is removed, but their sustained-for and recovery runs
// restart: no delay may count the silence. Only an alert about a storage
// operation in progress closes, because the operation ends by itself.
func (m *Manager) HandleHostTelemetryExpired(host models.Host) {
	if host.ID == "" {
		return
	}

	// Expiry interrupts timing, not the separate connectivity confirmation.
	// Once a linked agent is known to be silent, only Proxmox's readings can
	// advance a run, and those have no gap.
	if !m.markHostAgentSilent(host, true) {
		m.interruptHostUsageMetricRuns(host.ID)
		m.interruptHostDiskTemperatureRuns(host.ID)
	}
	m.interruptHostNativeSensorRuns(host.ID)
	m.resetHostSMARTDiskAbsences(host.ID)
	m.resetHostRAIDAbsences(host.ID)
	m.resetHostUnraidAbsences(host.ID)

	m.mu.RLock()
	alertsEnabled := m.config.Enabled
	disableAllAgents, _ := m.alertPolicyTypeSwitchesNoLock("agent")
	thresholds := m.resolveHostThresholdsNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	m.mu.RUnlock()
	if !alertsEnabled {
		m.interruptAllRunsWhileDisabled()
		return
	}
	if disableAllAgents || thresholds.Disabled {
		m.clearHostEvaluationAlerts(host.ID)
		return
	}
	m.closeHostAlerts(host.ID, &AlertResolution{Reason: AlertResolutionAgentSilent}, isHostStorageOperationAlert)
	m.holdAlerts(func(alert *Alert) bool { return hostOwnsAlert(alert, host.ID) })

	// A lasting Unraid problem stops naming the operation.
	if host.Unraid == nil {
		return
	}
	unraid := *host.Unraid
	unraid.SyncAction = ""
	unraid.SyncProgress = 0
	host.Unraid = &unraid
	if storagehealth.AssessUnraidStorage(unraid).Level != storagehealth.RiskHealthy {
		m.syncHostUnraidStorageAlert(
			host,
			strings.TrimSpace(host.Hostname),
			hostInstanceName(host),
			hostDisplayName(host),
			hostBaseMetadata(host),
		)
	}
}

// HandleHostOffline raises an alert when a host agent stops reporting.
func (m *Manager) HandleHostOffline(host models.Host) {
	m.HandleHostOfflineWithCorrelation(host, nil)
}

// HandleHostOfflineWithCorrelation raises a host connectivity alert with
// optional verified shared-system context. The correlation affects only
// presentation; the host alert retains its independent canonical lifecycle.
func (m *Manager) HandleHostOfflineWithCorrelation(host models.Host, correlation *AlertCorrelation) {
	if host.ID == "" {
		return
	}

	// The agent is no longer actively monitoring, so its linked Proxmox node
	// resumes evaluating its own usage alerts, except where the agent still
	// holds an open one.
	m.unregisterHostAgentNodeLink(host.ID)
	m.HandleHostTelemetryExpired(host)

	m.mu.RLock()
	if !m.config.Enabled {
		m.mu.RUnlock()
		m.interruptAllRunsWhileDisabled()
		return
	}
	disableAllAgents, disableHostsOffline := m.alertPolicyTypeSwitchesNoLock("agent")
	thresholds := m.resolveHostThresholdsNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	m.mu.RUnlock()

	resourceKey := hostResourceID(host.ID)
	alertID := canonicalConnectivityStateID(resourceKey)
	resourceName := hostDisplayName(host)
	nodeName := strings.TrimSpace(host.Hostname)
	instanceName := hostInstanceName(host)

	if disableAllAgents || disableHostsOffline || thresholds.Disabled || thresholds.DisableConnectivity {
		m.clearDisabledSpecAlert(resourceKey, canonicalConnectivitySpecID(resourceKey), alertID, "host offline disabled")
		return
	}

	spec, err := buildCanonicalConnectivitySpec(resourceKey, resourceName, unifiedresources.ResourceTypeAgent, AlertLevelCritical, 3, false)
	if err != nil {
		log.Warn().
			Err(err).
			Str("host", resourceName).
			Str("hostID", host.ID).
			Msg("Skipping invalid canonical host connectivity spec")
		return
	}

	result, ok := m.evaluateCanonicalLifecycleAlert(canonicalLifecycleAlertParams{
		Spec: spec,
		Evidence: alertspecs.AlertEvidence{
			ObservedAt: time.Now(),
			Connectivity: &alertspecs.ConnectivityEvidence{
				Signal:    "status",
				Connected: false,
			},
		},
		AlertID:      alertID,
		AlertType:    HostOfflineAlertType,
		ResourceID:   resourceKey,
		ResourceName: resourceName,
		Node:         nodeName,
		Instance:     instanceName,
		// Pulse only knows the agent went quiet. The machine itself may still
		// be up (a linked Proxmox node keeps reporting through its API), so
		// the message names the missing reports, not a host outage.
		Message:     fmt.Sprintf("Pulse agent on '%s' stopped reporting", hostBaseName(host)),
		Summary:     "Pulse agent stopped reporting",
		Correlation: correlation,
		Metadata: map[string]interface{}{
			"resourceType":       "agent",
			alertPlatformTypeKey: string(unifiedresources.SourceAgent),
			"hostId":             host.ID,
			"hostname":           host.Hostname,
			"displayName":        host.DisplayName,
			"platform":           host.Platform,
			"osName":             host.OSName,
			"osVersion":          host.OSVersion,
			"linkedNodeId":       strings.TrimSpace(host.LinkedNodeID),
			"linkedVmId":         strings.TrimSpace(host.LinkedVMID),
			"linkedContainerId":  strings.TrimSpace(host.LinkedContainerID),
		},
		AddToRecent:   true,
		AddToHistory:  true,
		RateLimit:     true,
		DispatchAsync: false,
	})
	if !ok {
		return
	}
	if result.State.State == alertspecs.AlertStatePending {
		log.Debug().
			Str("host", resourceName).
			Str("hostID", host.ID).
			Int("confirmations", result.State.ConsecutiveMatches).
			Int("required", 3).
			Msg("Host agent appears offline, awaiting confirmation")
		return
	}
	if result.Transition == nil || result.Transition.Kind != alertspecs.EvaluationTransitionActivated {
		return
	}

	log.Error().
		Str("host", resourceName).
		Str("hostID", host.ID).
		Str("hostname", host.Hostname).
		Msg("CRITICAL: Host agent is offline")
}

func (m *Manager) clearHostMetricAlerts(hostID string, metrics ...string) {
	if hostID == "" {
		return
	}
	resourceIDs := []string{
		hostResourceID(hostID),
	}
	if len(metrics) == 0 {
		metrics = []string{"cpu", "memory"}
	}
	for _, resourceID := range resourceIDs {
		for _, metric := range metrics {
			m.releaseHostUsageMetric(resourceID, "", "", "", unifiedresources.ResourceTypeAgent, "agent", metric)
		}
	}
}

func (m *Manager) clearHostDiskAlerts(hostID string) {
	if hostID == "" {
		return
	}

	prefixes := []string{
		fmt.Sprintf("%s/disk:", hostResourceID(hostID)),
		hostDiskTemperatureResourcePrefix(hostID),
	}

	var clears alertClearDiagnostics
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged {
			m.saveActiveAlertsAsync("host disk alerts cleared")
		}
		clears.emit()
	}()
	m.resetHostSMARTDiskAbsencesNoLock(hostID)
	diskPrefix := prefixes[0]
	for resourceID := range m.smartCounterSnapshots {
		if strings.HasPrefix(resourceID, diskPrefix) {
			delete(m.smartCounterSnapshots, resourceID)
		}
	}

	matchesDiskPrefix := func(resourceID string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(resourceID, prefix) {
				return true
			}
		}
		return false
	}

	pendingDiskResources := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(pendingDiskResources, matchesDiskPrefix)
	}
	for _, pending := range m.intentPending {
		if matchesDiskPrefix(pending.ResourceID) {
			pendingDiskResources[pending.ResourceID] = struct{}{}
		}
	}
	now := m.policyNow()
	for resourceID := range pendingDiskResources {
		metric := "diskTemperature"
		if strings.HasPrefix(resourceID, diskPrefix) {
			metric = "disk"
		} else {
			delete(m.hostDiskTempPendingContexts, resourceID)
		}
		if m.forgetSpecNoLock(resourceID, canonicalMetricSpecID(resourceID, metric), canonicalMetricStateID(resourceID, metric), now) {
			intentChanged = true
		}
	}

	for storageKey, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) || !matchesDiskPrefix(alert.ResourceID) {
			continue
		}
		clears.resolveNoLock(m, storageKey)
	}
}

// hostDiskTemperatureResourcePrefix is the resource ID prefix of every SMART
// disk temperature alert CheckHost raises for a host.
func hostDiskTemperatureResourcePrefix(hostID string) string {
	return hostResourceID(hostID) + "/disk_temp:"
}

// hostDiskTemperatureResourceID is the resource ID of the SMART disk
// temperature alert for one device on a host.
func hostDiskTemperatureResourceID(hostID, device string) string {
	return hostDiskTemperatureResourcePrefix(hostID) + sanitizeHostComponent(device)
}

// hostDiskTemperatureThresholdNoLock returns the threshold for one SMART disk
// given the host's resolved disk temperature threshold. Callers must hold m.mu.
func (m *Manager) hostDiskTemperatureThresholdNoLock(hostThreshold *HysteresisThreshold, overridden bool, diskType string) *HysteresisThreshold {
	return diskTemperatureThresholdForType(m.config.DiskTempByType, hostThreshold, overridden, diskType)
}

// diskTemperatureThresholdForType is the disk temperature policy. An enabled
// host threshold gives way to the disk type's DiskTempByType entry unless an
// explicit host or linked-resource override set it; a disabled one switches
// disk temperature alerting off for every type.
func diskTemperatureThresholdForType(byType map[string]HysteresisThreshold, hostThreshold *HysteresisThreshold, overridden bool, diskType string) *HysteresisThreshold {
	if hostThreshold == nil || hostThreshold.Trigger <= 0 || overridden {
		return hostThreshold
	}
	if diskType = strings.ToLower(strings.TrimSpace(diskType)); diskType != "" {
		if th, ok := byType[diskType]; ok {
			return &th
		}
	}
	return hostThreshold
}

// DiskTemperatureThreshold returns the threshold that judges a physical disk's
// temperature when no host override applies: the disk type's DiskTempByType
// entry, else the agent default. This is the canonical disk heat policy. Disk
// temperature alerts, Patrol and the Physical Disks Health verdict all judge
// heat against it; disk risk does not. The disk is hot at the trigger, and the
// clear value is where it stops being hot. A nil threshold or a non-positive
// trigger means disk temperature alerting is off. A disk a host agent reports
// is judged by HostDiskTemperatureThreshold instead.
func (m *Manager) DiskTemperatureThreshold(diskType string) *HysteresisThreshold {
	return m.HostDiskTemperatureThreshold(DiskTemperatureHost{}, diskType)
}

// DiskTemperatureHost is the host agent whose report carries a physical disk,
// with the node and guests that agent is linked to. CheckHost evaluates the
// disk's temperature under that host's thresholds.
type DiskTemperatureHost struct {
	ID                string
	LinkedNodeID      string
	LinkedVMID        string
	LinkedContainerID string
}

// HostDiskTemperatureThreshold is the disk heat policy for a disk the given
// host agent reports, resolved as CheckHost resolves it. An explicit disk
// temperature override on the host, or one inherited from its linked node or
// guest, replaces the disk type's entry. An override that switches the host's
// alerts off switches its disk heat off too, so the result is nil. A host with
// no ID resolves as DiskTemperatureThreshold.
func (m *Manager) HostDiskTemperatureThreshold(host DiskTemperatureHost, diskType string) *HysteresisThreshold {
	if m == nil {
		return DefaultDiskTemperatureThreshold(diskType)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	thresholds := m.resolveHostThresholdsNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	if thresholds.Disabled {
		return nil
	}
	override, exists := m.hostThresholdOverrideNoLock(host.ID, host.LinkedNodeID, host.LinkedVMID, host.LinkedContainerID)
	overridden := exists && override.DiskTemperature != nil
	return cloneThreshold(m.hostDiskTemperatureThresholdNoLock(thresholds.DiskTemperature, overridden, diskType))
}

// DefaultDiskTemperatureThreshold is DiskTemperatureThreshold under the
// factory alert configuration, for callers with no alert manager.
func DefaultDiskTemperatureThreshold(diskType string) *HysteresisThreshold {
	config := DefaultAlertConfig()
	return cloneThreshold(diskTemperatureThresholdForType(config.DiskTempByType, config.AgentDefaults.DiskTemperature, false, diskType))
}

// lowestHostDiskTemperatureThresholdNoLock returns the lowest enabled
// threshold any SMART disk of the host can be evaluated against. An alert
// whose disk type is unknown is judged against it, so a config save never
// resolves an alert its disk type would still fire. Callers must hold m.mu.
func (m *Manager) lowestHostDiskTemperatureThresholdNoLock(hostThreshold *HysteresisThreshold) *HysteresisThreshold {
	if hostThreshold == nil || hostThreshold.Trigger <= 0 {
		return hostThreshold
	}
	lowest := hostThreshold
	for _, th := range m.config.DiskTempByType {
		if th.Trigger > 0 && th.Trigger < lowest.Trigger {
			t := th
			lowest = &t
		}
	}
	return lowest
}

// clearHostDiskTemperatureAlerts resolves every SMART disk temperature alert
// for a host.
func (m *Manager) clearHostDiskTemperatureAlerts(hostID string) {
	m.cleanupHostDiskTemperatureAlerts(hostID, nil)
}

// hostDiskTemperatureAbsenceConfirmations is how many consecutive non-empty
// SMART reports must omit a disk before its temperature alert clears. The
// Windows, FreeBSD and controller-multiplexed Linux collectors drop a disk
// whose probe fails, so one omission is not evidence the disk left.
const hostDiskTemperatureAbsenceConfirmations = 3

// cleanupHostDiskTemperatureAlerts resolves a host's SMART disk temperature
// alerts, and drops their pending threshold runs, once their resource ID has
// been missing from seen for hostDiskTemperatureAbsenceConfirmations calls in
// a row. A nil seen resolves all of them at once.
func (m *Manager) cleanupHostDiskTemperatureAlerts(hostID string, seen map[string]struct{}) {
	if hostID == "" {
		return
	}

	resourcePrefix := hostDiskTemperatureResourcePrefix(hostID)

	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()

	// Absent resources map to the storage keys of their active alerts; a
	// resource with only a pending run maps to none.
	absent := make(map[string][]string)
	intentChanged := false
	defer func() {
		if intentChanged {
			m.saveActiveAlertsAsync("disk temperature inventory gap")
		}
	}()
	for storageKey, alert := range m.activeAlerts {
		// Only CheckHost raises alerts under this prefix. Matching on it
		// alone also catches alerts raised before the type became
		// diskTemperature ("disk_temperature", January 2026).
		if alert == nil || isIndependentResourceAlert(alert) || !strings.HasPrefix(alert.ResourceID, resourcePrefix) {
			continue
		}
		if _, exists := seen[alert.ResourceID]; exists {
			continue
		}
		absent[alert.ResourceID] = append(absent[alert.ResourceID], storageKey)
	}
	for resourceID := range m.hostDiskTemperatureTrackedResourcesNoLock(resourcePrefix) {
		if !strings.HasPrefix(resourceID, resourcePrefix) {
			continue
		}
		if _, exists := seen[resourceID]; exists {
			continue
		}
		if _, exists := absent[resourceID]; !exists {
			absent[resourceID] = nil
		}
	}

	if m.hostDiskTempAbsences == nil {
		m.hostDiskTempAbsences = make(map[string]int)
	}
	// A disk seen again, or whose state is gone, restarts its count.
	for resourceID := range m.hostDiskTempAbsences {
		if !strings.HasPrefix(resourceID, resourcePrefix) {
			continue
		}
		if _, exists := absent[resourceID]; !exists {
			delete(m.hostDiskTempAbsences, resourceID)
		}
	}
	for resourceID, storageKeys := range absent {
		if seen != nil {
			// One omission breaks sustained/recovery evidence; only confirmed
			// departure resolves a firing alert.
			intentChanged = m.interruptHostDiskTemperatureRunNoLock(resourceID) || intentChanged
			m.hostDiskTempAbsences[resourceID]++
			if m.hostDiskTempAbsences[resourceID] < hostDiskTemperatureAbsenceConfirmations {
				continue
			}
		}
		delete(m.hostDiskTempAbsences, resourceID)
		// A departed disk never sends the reading that would close its run.
		intentChanged = m.interruptHostDiskTemperatureRunNoLock(resourceID) || intentChanged
		for _, storageKey := range storageKeys {
			clears.resolveNoLock(m, storageKey)
		}
	}
}

var customSensorAssessmentCodes = []string{
	"custom_sensor_warning",
	"custom_sensor_critical",
	"custom_sensor_error",
}

func (m *Manager) syncHostCustomSensorAlerts(host models.Host, nodeName, instanceName string, baseMetadata map[string]interface{}) {
	seen := make(map[string]struct{}, len(host.Sensors.Custom))
	for _, metric := range worstPerSharedID(host.Sensors.Custom,
		func(metric models.HostCustomSensorMetric) string { return sanitizeHostComponent(metric.ID) },
		func(a, b models.HostCustomSensorMetric) bool { return customSensorRank(a) > customSensorRank(b) },
	) {
		metricID := sanitizeHostComponent(strings.TrimSpace(metric.ID))
		if metricID == "" {
			continue
		}
		resourceID := fmt.Sprintf("%s/custom:%s", hostResourceID(host.ID), metricID)
		seen[resourceID] = struct{}{}

		if strings.EqualFold(strings.TrimSpace(metric.Status), "error") && !metric.AlertOnError &&
			m.holdCustomSensorValueAlert(buildCanonicalStateID(resourceID, resourceID+"-health")) {
			continue
		}

		reasons := make([]storagehealth.Reason, 0, 1)
		valueText := "unavailable"
		if metric.Value != nil {
			valueText = fmt.Sprintf("%g", *metric.Value)
			if unit := strings.TrimSpace(metric.Unit); unit != "" {
				valueText += " " + unit
			}
		}
		switch strings.ToLower(strings.TrimSpace(metric.Status)) {
		case "critical":
			reasons = append(reasons, storagehealth.Reason{
				Code:     "custom_sensor_critical",
				Severity: storagehealth.RiskCritical,
				Summary:  fmt.Sprintf("%s is critical at %s", metric.Name, valueText),
			})
		case "warning":
			reasons = append(reasons, storagehealth.Reason{
				Code:     "custom_sensor_warning",
				Severity: storagehealth.RiskWarning,
				Summary:  fmt.Sprintf("%s is warning at %s", metric.Name, valueText),
			})
		case "error":
			if metric.AlertOnError {
				message := strings.TrimSpace(metric.Error)
				if message == "" {
					message = "collector execution failed"
				}
				reasons = append(reasons, storagehealth.Reason{
					Code:     "custom_sensor_error",
					Severity: storagehealth.RiskWarning,
					Summary:  fmt.Sprintf("%s custom sensor error: %s", metric.Name, message),
				})
			}
		}

		metadata := hostChildAlertMetadata(baseMetadata, hostSensorAlertResourceType)
		metadata["metric"] = "customSensor"
		metadata["customSensorId"] = metric.ID
		metadata["customSensorName"] = metric.Name
		metadata["customSensorGroup"] = metric.Group
		metadata["customSensorSubgroup"] = metric.Subgroup
		metadata["customSensorKind"] = metric.Kind
		metadata["customSensorUnit"] = metric.Unit
		metadata["customSensorStatus"] = metric.Status
		metadata["customSensorStale"] = metric.Stale
		if metric.Value != nil {
			metadata["customSensorValue"] = *metric.Value
		}
		if metric.Error != "" {
			metadata["customSensorError"] = metric.Error
		}
		if metric.EventAt != nil {
			metadata["customSensorEventAt"] = metric.EventAt.UTC().Format(time.RFC3339)
		}

		resourceName := fmt.Sprintf("%s - %s", hostDisplayName(host), metric.Name)
		_, _ = m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
			SpecID:         resourceID + "-health",
			Signal:         "custom-sensor",
			Codes:          customSensorAssessmentCodes,
			Reasons:        reasons,
			AlertID:        fmt.Sprintf("host-%s-custom-%s", host.ID, metricID),
			AlertType:      "custom-sensor",
			SpecResourceID: resourceID,
			ResourceID:     resourceID,
			ResourceName:   resourceName,
			ResourceType:   unifiedresources.ResourceTypeAgent,
			Node:           nodeName,
			Instance:       instanceName,
			Metadata:       metadata,
			MessageBuilder: func(result alertspecs.EvaluationResult) (string, float64, float64) {
				message := strings.Join(storageHealthReasonSummaries(reasons), "; ")
				value := 0.0
				if metric.Value != nil {
					value = *metric.Value
				}
				return message, value, 0
			},
		})
	}
	m.cleanupHostCustomSensorAlerts(host.ID, seen)
}

// holdCustomSensorValueAlert keeps an open alert about a sensor's value when
// the sensor could not be read, which says nothing about the value. A sensor
// that stays unreadable has its alert closed as not checked after a day. It reports
// false when there is none, or when the open alert is about the failed read
// itself and the sensor no longer alerts on errors.
func (m *Manager) holdCustomSensorValueAlert(alertID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	alert, open := m.getActiveAlertNoLock(alertID)
	return open && !strings.EqualFold(alertMetadataString(alert, "customSensorStatus"), "error")
}

func (m *Manager) clearHostCustomSensorAlerts(hostID string) {
	m.cleanupHostCustomSensorAlerts(hostID, nil)
}

func (m *Manager) cleanupHostCustomSensorAlerts(hostID string, seen map[string]struct{}) {
	if strings.TrimSpace(hostID) == "" {
		return
	}
	prefix := hostResourceID(hostID) + "/custom:"
	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) || !strings.HasPrefix(alert.ResourceID, prefix) {
			continue
		}
		if seen != nil {
			if _, exists := seen[alert.ResourceID]; exists {
				continue
			}
		}
		clears.resolveNoLock(m, storageKey)
	}
}

func (m *Manager) clearGuestMetricAlerts(guestID string, metrics ...string) int {
	if guestID == "" {
		return 0
	}

	allowedMetrics := make(map[string]struct{}, len(metrics))
	for _, metric := range metrics {
		metric = strings.TrimSpace(metric)
		if metric == "" {
			continue
		}
		allowedMetrics[metric] = struct{}{}
	}

	perDiskPrefix := fmt.Sprintf("%s-disk-", guestID)

	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()

	cleared := 0
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || !isMetricThresholdAlertType(alert.Type) {
			continue
		}
		if alert.ResourceID != guestID && !strings.HasPrefix(alert.ResourceID, perDiskPrefix) &&
			!guestAlertBelongsToGuest(alert.ResourceID, guestID) {
			continue
		}
		if len(allowedMetrics) > 0 {
			if _, ok := allowedMetrics[alert.Type]; !ok {
				continue
			}
		}
		clears.resolveNoLock(m, storageKey)
		cleared++
	}

	return cleared
}

func (m *Manager) forgetUnseenDiskMetricPendingNoLock(seen map[string]struct{}, match func(string) bool) bool {
	pendingResources := make(map[string]struct{})
	if m.core != nil {
		m.core.CollectPendingResourceIDs(pendingResources, match)
	}
	diskSignal := MetricAlertIntentSignal("disk")
	for _, pending := range m.intentPending {
		if pending.Signal == diskSignal && match(pending.ResourceID) {
			pendingResources[pending.ResourceID] = struct{}{}
		}
	}
	if len(pendingResources) == 0 {
		return false
	}
	now := m.policyNow()
	intentChanged := false
	for resourceID := range pendingResources {
		if seen != nil {
			if _, exists := seen[resourceID]; exists {
				continue
			}
		}
		if m.forgetSpecNoLock(resourceID, canonicalMetricSpecID(resourceID, "disk"), canonicalMetricStateID(resourceID, "disk"), now) {
			intentChanged = true
		}
	}
	return intentChanged
}

func (m *Manager) cleanupGuestDiskAlerts(guestID string, seen map[string]struct{}) int {
	if guestID == "" {
		return 0
	}

	prefix := fmt.Sprintf("%s-disk-", guestID)
	matchesGuestDisk := func(resourceID string) bool {
		return strings.HasPrefix(resourceID, prefix) || guestDiskAlertBelongsToGuest(resourceID, guestID)
	}

	var clears alertClearDiagnostics
	cleared := 0
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged && cleared == 0 {
			m.saveActiveAlertsAsync("guest-disk-pending-cleared")
		}
		clears.emit()
	}()

	intentChanged = m.forgetUnseenDiskMetricPendingNoLock(seen, matchesGuestDisk)
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) {
			continue
		}
		if !matchesGuestDisk(alert.ResourceID) {
			continue
		}
		if seen != nil {
			if _, exists := seen[alert.ResourceID]; exists {
				continue
			}
		}
		clears.resolveNoLock(m, storageKey)
		cleared++
	}

	return cleared
}

func (m *Manager) clearVendorManagedHostRAIDAlerts(host models.Host) {
	if host.ID == "" {
		return
	}

	for _, device := range storagehealth.VendorManagedSystemRAIDDevices(host) {
		raidSpecResourceID := fmt.Sprintf("%s/raid:%s", hostResourceID(host.ID), sanitizeRAIDDevice(device))
		m.clearAlert(buildCanonicalStateID(raidSpecResourceID, raidSpecResourceID+"-health"))
	}
}

func (m *Manager) cleanupHostDiskAlerts(host models.Host, seen map[string]struct{}) {
	if host.ID == "" {
		return
	}

	prefix := fmt.Sprintf("%s/disk:", hostResourceID(host.ID))

	var clears alertClearDiagnostics
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged {
			m.saveActiveAlertsAsync("host-disk-pending-cleared")
		}
		clears.emit()
	}()

	intentChanged = m.forgetUnseenDiskMetricPendingNoLock(seen, func(resourceID string) bool {
		return strings.HasPrefix(resourceID, prefix)
	})
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) || !strings.HasPrefix(alert.ResourceID, prefix) {
			continue
		}
		// SMART health and wear follow their own inventory, not filesystems.
		if isHostSMARTRiskAlertType(alert.Type) {
			continue
		}
		if _, exists := seen[alert.ResourceID]; exists {
			continue
		}
		clears.resolveNoLock(m, storageKey)
	}
}

func (m *Manager) syncHostSMARTDiskRiskAlerts(host models.Host, disk models.HostDiskSMART, resourceID, resourceName, nodeName, instanceName string, baseMetadata map[string]interface{}, thresholds ThresholdConfig) {
	smartThresholds, crcMinimumDelta := hostSMARTRiskThresholds(thresholds)
	assessment := storagehealth.AssessHostSMARTDiskWithThresholds(disk, smartThresholds)
	assessment.Reasons = append(assessment.Reasons, m.hostSMARTCounterGrowthReasons(resourceID, disk, crcMinimumDelta)...)
	healthReasons, wearReasons := splitSMARTAlertReasons(assessment.Reasons)

	if m.hostSMARTDiskAlertEvidenceKnown(resourceID, "disk-health", disk, healthReasons, smartThresholds, crcMinimumDelta) {
		m.syncHostSMARTDiskAlert(host, disk, resourceID, resourceName, nodeName, instanceName, baseMetadata, "disk-health", healthReasons)
	}
	if m.hostSMARTDiskAlertEvidenceKnown(resourceID, "disk-wearout", disk, wearReasons, smartThresholds, crcMinimumDelta) {
		m.syncHostSMARTDiskAlert(host, disk, resourceID, resourceName, nodeName, instanceName, baseMetadata, "disk-wearout", wearReasons)
	}
}

// hostSMARTDiskAlertEvidenceKnown prevents an unavailable SMART field from
// being interpreted as a healthy zero. A standby report deliberately carries
// stable disk identity without waking the device to collect health evidence.
// Existing reasons therefore remain active until every still-enabled signal
// that raised the alert is observed again. Explicitly disabling the relevant
// rule remains authoritative and can clear the alert without a disk reading.
func (m *Manager) hostSMARTDiskAlertEvidenceKnown(resourceID, alertType string, disk models.HostDiskSMART, currentReasons []storagehealth.Reason, thresholds storagehealth.SMARTThresholds, crcMinimumDelta int64) bool {
	stateID := buildCanonicalStateID(resourceID, resourceID+"-"+alertType)

	m.mu.RLock()
	activeAlert, active := m.getActiveAlertNoLock(stateID)
	var activeCodes []string
	if active && activeAlert != nil {
		activeCodes = hostSMARTRiskCodes(activeAlert.Metadata["riskCodes"])
	}
	m.mu.RUnlock()

	if active && len(activeCodes) == 0 {
		// A restored pre-metadata alert may be reaffirmed by current bad
		// evidence, but absence of reasons is not sufficient recovery proof.
		return len(currentReasons) > 0
	}

	remainingEnabledReasons := 0
	for _, code := range activeCodes {
		if !hostSMARTRiskRuleEnabled(code, thresholds, crcMinimumDelta) {
			continue
		}
		remainingEnabledReasons++
		if disk.Standby || !hostSMARTRiskReasonObserved(code, disk) {
			return false
		}
	}
	if active && remainingEnabledReasons == 0 {
		return true
	}
	if disk.Standby {
		return false
	}

	return hostSMARTAlertFamilyObserved(alertType, disk)
}

func hostSMARTRiskCodes(value interface{}) []string {
	switch codes := value.(type) {
	case []string:
		return append([]string(nil), codes...)
	case []interface{}:
		result := make([]string, 0, len(codes))
		for _, code := range codes {
			if normalized := strings.TrimSpace(fmt.Sprint(code)); normalized != "" {
				result = append(result, normalized)
			}
		}
		return result
	default:
		return nil
	}
}

func hostSMARTRiskRuleEnabled(code string, thresholds storagehealth.SMARTThresholds, crcMinimumDelta int64) bool {
	switch code {
	case "health_status":
		return thresholds.HealthFailure
	case "reallocated_sectors":
		return thresholds.ReallocatedSectors > 0
	case "pending_sectors":
		return thresholds.PendingSectors > 0
	case "offline_uncorrectable":
		return thresholds.OfflineUncorrectable > 0
	case "media_errors":
		return thresholds.MediaErrors > 0
	case "crc_errors_increased":
		return crcMinimumDelta > 0
	case "wearout_low", "nvme_percentage_used_high":
		return thresholds.LifeWarning > 0 || thresholds.LifeCritical > 0
	case "nvme_available_spare_low":
		return thresholds.AvailableSpareWarn > 0 || thresholds.AvailableSpareCrit > 0
	default:
		return true
	}
}

func hostSMARTRiskReasonObserved(code string, disk models.HostDiskSMART) bool {
	attrs := disk.Attributes
	switch code {
	case "health_status":
		health := strings.ToUpper(strings.TrimSpace(disk.Health))
		return health != "" && health != "UNKNOWN"
	case "reallocated_sectors":
		return attrs != nil && attrs.ReallocatedSectors != nil
	case "pending_sectors":
		return attrs != nil && attrs.PendingSectors != nil
	case "offline_uncorrectable":
		return attrs != nil && attrs.OfflineUncorrectable != nil
	case "media_errors":
		return attrs != nil && attrs.MediaErrors != nil
	case "crc_errors_increased":
		return attrs != nil && attrs.UDMACRCErrors != nil
	case "wearout_low", "nvme_percentage_used_high":
		return attrs != nil && attrs.PercentageUsed != nil
	case "nvme_available_spare_low":
		// The agent leaves the spare out when the drive does not keep one. It
		// comes from the same log as percentage used, so that was still read.
		return attrs != nil && (attrs.AvailableSpare != nil || attrs.PercentageUsed != nil)
	default:
		return false
	}
}

func hostSMARTAlertFamilyObserved(alertType string, disk models.HostDiskSMART) bool {
	if alertType == "disk-wearout" {
		return hostSMARTRiskReasonObserved("nvme_percentage_used_high", disk) ||
			hostSMARTRiskReasonObserved("nvme_available_spare_low", disk)
	}

	return hostSMARTRiskReasonObserved("health_status", disk) ||
		hostSMARTRiskReasonObserved("reallocated_sectors", disk) ||
		hostSMARTRiskReasonObserved("pending_sectors", disk) ||
		hostSMARTRiskReasonObserved("offline_uncorrectable", disk) ||
		hostSMARTRiskReasonObserved("media_errors", disk) ||
		hostSMARTRiskReasonObserved("crc_errors_increased", disk)
}

// hostSMARTCounterGrowthReasons turns a newly increased SMART counter into an
// alertable health reason without warning on an old, non-zero counter at first
// observation. A stable value clears the transient growth reason on the next
// report, while the alert and notification histories retain the event.
func (m *Manager) hostSMARTCounterGrowthReasons(resourceID string, disk models.HostDiskSMART, minimumDelta int64) []storagehealth.Reason {
	if disk.Attributes == nil || disk.Attributes.UDMACRCErrors == nil {
		return nil
	}

	current := *disk.Attributes.UDMACRCErrors
	if current < 0 {
		return nil
	}

	observedAt := m.now()
	m.mu.Lock()
	previous, observed := m.smartCounterSnapshots[resourceID]
	m.smartCounterSnapshots[resourceID] = smartCounterSnapshot{
		Serial:        strings.TrimSpace(disk.Serial),
		WWN:           strings.TrimSpace(disk.WWN),
		UDMACRCErrors: current,
		LastObserved:  observedAt,
	}
	m.mu.Unlock()

	// Device names can move to another disk after a reboot or a replacement.
	// The other disk's counter is a new baseline, not growth.
	if observed && previous.isAnotherDisk(disk) {
		return nil
	}
	if !observed || minimumDelta <= 0 || current-previous.UDMACRCErrors < minimumDelta {
		return nil
	}

	return []storagehealth.Reason{{
		Code:     "crc_errors_increased",
		Severity: storagehealth.RiskWarning,
		Summary:  fmt.Sprintf("UDMA CRC error count increased from %d to %d", previous.UDMACRCErrors, current),
	}}
}

func intValue(value *int) int {
	if value == nil {
		return 0
	}
	return *value
}

func int64Value(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func splitSMARTAlertReasons(reasons []storagehealth.Reason) ([]storagehealth.Reason, []storagehealth.Reason) {
	healthReasons := make([]storagehealth.Reason, 0, len(reasons))
	wearReasons := make([]storagehealth.Reason, 0, len(reasons))

	for _, reason := range reasons {
		if reason.Severity != storagehealth.RiskWarning && reason.Severity != storagehealth.RiskCritical {
			continue
		}
		switch reason.Code {
		case "wearout_low", "nvme_available_spare_low", "nvme_percentage_used_high":
			wearReasons = append(wearReasons, reason)
		default:
			healthReasons = append(healthReasons, reason)
		}
	}

	return healthReasons, wearReasons
}

var (
	smartHealthAssessmentCodes = []string{
		"health_status",
		"pending_sectors",
		"offline_uncorrectable",
		"media_errors",
		"reallocated_sectors",
		"crc_errors_increased",
	}
	smartWearoutAssessmentCodes = []string{
		"wearout_low",
		"nvme_available_spare_low",
		"nvme_percentage_used_high",
	}
	raidAssessmentCodes = []string{
		"raid_degraded",
		"raid_unavailable",
		"raid_rebuilding",
	}
)

func (m *Manager) syncHostSMARTDiskAlert(host models.Host, disk models.HostDiskSMART, resourceID, resourceName, nodeName, instanceName string, baseMetadata map[string]interface{}, alertType string, reasons []storagehealth.Reason) {
	alertID := fmt.Sprintf("host-%s-%s-%s", host.ID, alertType, strings.TrimPrefix(resourceID, hostResourceID(host.ID)+"/disk:"))
	reasonCodes := storageHealthReasonCodes(reasons)
	reasonSummaries := storageHealthReasonSummaries(reasons)

	metadata := hostChildAlertMetadata(baseMetadata, hostDiskAlertResourceType)
	metadata["metric"] = alertType
	metadata["device"] = disk.Device
	metadata["model"] = disk.Model
	metadata["serial"] = disk.Serial
	metadata["wwn"] = disk.WWN
	metadata["diskHealth"] = disk.Health
	metadata["riskCodes"] = reasonCodes
	metadata["riskSummaries"] = reasonSummaries
	if disk.Temperature > 0 {
		metadata["temperature"] = disk.Temperature
	}

	specCodes := smartHealthAssessmentCodes
	if alertType == "disk-wearout" {
		specCodes = smartWearoutAssessmentCodes
	}

	_, _ = m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
		SpecID:         resourceID + "-" + alertType,
		Signal:         "host-smart",
		Codes:          specCodes,
		Reasons:        reasons,
		AlertID:        alertID,
		AlertType:      alertType,
		SpecResourceID: resourceID,
		ResourceID:     resourceID,
		ResourceName:   resourceName,
		ResourceType:   unifiedresources.ResourceTypeAgent,
		Node:           nodeName,
		Instance:       instanceName,
		Metadata:       metadata,
	})
}

func (m *Manager) clearHostRAIDAlerts(hostID string) {
	if hostID == "" {
		return
	}

	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()
	m.resetHostRAIDAbsencesNoLock(hostID)

	for storageKey, alert := range m.activeAlerts {
		if hostRAIDAlertArrayKey(alert, hostID) != "" {
			clears.resolveNoLock(m, storageKey)
		}
	}
}

func hostUnraidAlertID(hostID string) string {
	resourceID := fmt.Sprintf("%s/storage:unraid-array", hostResourceID(hostID))
	return buildCanonicalStateID(resourceID, resourceID+"-health")
}

func (m *Manager) clearHostUnraidAlerts(hostID string) {
	if hostID == "" {
		return
	}
	m.resetHostUnraidAbsences(hostID)
	m.clearAlert(hostUnraidAlertID(hostID))
}

func (m *Manager) resetHostUnraidAbsences(hostID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.hostUnraidAbsences, hostID)
}

// reconcileMissingHostUnraid handles a report without an Unraid section. An
// agent that says the section could not be read keeps the alert open. Older
// agents send the same report for a failed read and for a machine that no
// longer runs Unraid, so only hostRAIDAbsenceConfirmations of them in a row
// close it.
func (m *Manager) reconcileMissingHostUnraid(host models.Host) {
	alertID := hostUnraidAlertID(host.ID)
	m.mu.Lock()
	alert, open := m.getActiveAlertNoLock(alertID)
	if !open || host.UnraidUnavailable {
		delete(m.hostUnraidAbsences, host.ID)
		if open {
			alert.HeldAt = time.Now()
		}
		m.mu.Unlock()
		return
	}
	if m.hostUnraidAbsences == nil {
		m.hostUnraidAbsences = make(map[string]int)
	}
	m.hostUnraidAbsences[host.ID]++
	confirmed := m.hostUnraidAbsences[host.ID] >= hostRAIDAbsenceConfirmations
	m.mu.Unlock()
	if confirmed {
		m.clearHostUnraidAlerts(host.ID)
	}
}

func (m *Manager) syncHostUnraidStorageAlert(host models.Host, nodeName, instanceName, resourceName string, baseMetadata map[string]interface{}) {
	if host.Unraid == nil {
		m.clearHostUnraidAlerts(host.ID)
		return
	}

	assessment := storagehealth.AssessUnraidStorage(*host.Unraid)
	reasons := make([]storagehealth.Reason, 0, len(assessment.Reasons))
	for _, reason := range assessment.Reasons {
		if reason.Severity == storagehealth.RiskWarning || reason.Severity == storagehealth.RiskCritical {
			reasons = append(reasons, reason)
		}
	}

	alertID := fmt.Sprintf("host-%s-unraid-array", host.ID)
	reasonCodes := storageHealthReasonCodes(reasons)
	reasonSummaries := storageHealthReasonSummaries(reasons)

	metadata := hostChildAlertMetadata(baseMetadata, hostStorageAlertResourceType)
	metadata["metric"] = "storageTopology"
	metadata["storagePlatform"] = "unraid"
	metadata["storageTopology"] = "array"
	metadata["arrayState"] = host.Unraid.ArrayState
	metadata["syncAction"] = host.Unraid.SyncAction
	metadata["syncProgress"] = host.Unraid.SyncProgress
	metadata["numProtected"] = host.Unraid.NumProtected
	metadata["numDisabled"] = host.Unraid.NumDisabled
	metadata["numInvalid"] = host.Unraid.NumInvalid
	metadata["numMissing"] = host.Unraid.NumMissing
	metadata["riskCodes"] = reasonCodes
	metadata["riskSummaries"] = reasonSummaries

	resourceID := fmt.Sprintf("%s/storage:unraid-array", hostResourceID(host.ID))
	resourceLabel := fmt.Sprintf("%s - Unraid Array", resourceName)

	_, _ = m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
		SpecID:         resourceID + "-health",
		Signal:         "unraid-storage",
		Reasons:        reasons,
		AlertID:        alertID,
		AlertType:      "storage-topology",
		SpecResourceID: resourceID,
		ResourceID:     resourceID,
		ResourceName:   resourceLabel,
		ResourceType:   unifiedresources.ResourceTypeAgent,
		Node:           nodeName,
		Instance:       instanceName,
		Metadata:       metadata,
	})
}

package config

import (
	"maps"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
)

func EnsureValidHysteresis(threshold *HysteresisThreshold, metricName string) {
	normalizationLog(nil).ensureValidHysteresis(threshold, metricName)
}

func (report normalizationLog) ensureValidHysteresis(threshold *HysteresisThreshold, metricName string) {
	if threshold == nil {
		return
	}
	// Disabled thresholds don't need hysteresis validation
	if threshold.Trigger <= 0 {
		return
	}
	if threshold.Clear >= threshold.Trigger {
		report.record(log.Warn().
			Str("metric", metricName).
			Float64("trigger", threshold.Trigger).
			Float64("clear", threshold.Clear),
			"Invalid hysteresis: clear >= trigger, auto-fixing")
		threshold.Clear = threshold.Trigger - 5
		if threshold.Clear < 0 {
			threshold.Clear = 0
		}
	}
}

func NormalizeStorageDefaults(config *AlertConfig) {
	if config.StorageDefault.Trigger < 0 {
		config.StorageDefault.Trigger = 85
		config.StorageDefault.Clear = 80
	} else if config.StorageDefault.Trigger == 0 {
		config.StorageDefault.Clear = 0
	} else if config.StorageDefault.Clear <= 0 {
		config.StorageDefault.Clear = config.StorageDefault.Trigger - 5
		if config.StorageDefault.Clear < 0 {
			config.StorageDefault.Clear = 0
		}
	}
}

func NormalizeDockerThreshold(th HysteresisThreshold, defaultTrigger float64, metricName string) HysteresisThreshold {
	return normalizationLog(nil).normalizeDockerThreshold(th, defaultTrigger, metricName)
}

func (report normalizationLog) normalizeDockerThreshold(th HysteresisThreshold, defaultTrigger float64, metricName string) HysteresisThreshold {
	normalized := th

	if normalized.Trigger < 0 {
		normalized.Trigger = defaultTrigger
	}

	if normalized.Trigger == 0 {
		if normalized.Clear < 0 {
			normalized.Clear = 0
		}
		return normalized
	}

	if normalized.Clear <= 0 {
		normalized.Clear = normalized.Trigger - 5
		if normalized.Clear < 0 {
			normalized.Clear = 0
		}
	}

	report.ensureValidHysteresis(&normalized, metricName)
	return normalized
}

// normalizeThresholdCount resolves a Docker or PMG count threshold, where 0 is
// Off. A value the decoded JSON did not carry takes the factory value. Any
// other negative value is Off: the settings Off toggle sends -1, and this
// normalizer used to turn it back into the factory value.
func normalizeThresholdCount(value, factory int) int {
	switch {
	case value == ThresholdCountUnset:
		return factory
	case value < 0:
		return 0
	default:
		return value
	}
}

func NormalizeDockerDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeDockerDefaults(config)
}

func (report normalizationLog) normalizeDockerDefaults(config *AlertConfig) {
	config.DockerDefaults.CPU = report.normalizeDockerThreshold(config.DockerDefaults.CPU, 80, "docker.cpu")
	config.DockerDefaults.Memory = report.normalizeDockerThreshold(config.DockerDefaults.Memory, 85, "docker.memory")
	config.DockerDefaults.Disk = report.normalizeDockerThreshold(config.DockerDefaults.Disk, 85, "docker.disk")

	config.DockerDefaults.RestartCount = normalizeThresholdCount(config.DockerDefaults.RestartCount, 3)
	config.DockerDefaults.RestartWindow = normalizeThresholdCount(config.DockerDefaults.RestartWindow, 300)
	config.DockerDefaults.MemoryWarnPct = normalizeThresholdCount(config.DockerDefaults.MemoryWarnPct, 90)
	config.DockerDefaults.MemoryCriticalPct = normalizeThresholdCount(config.DockerDefaults.MemoryCriticalPct, 95)
	if config.DockerDefaults.ServiceWarnGapPct <= 0 {
		config.DockerDefaults.ServiceWarnGapPct = 10
	}
	if config.DockerDefaults.ServiceCritGapPct <= 0 {
		config.DockerDefaults.ServiceCritGapPct = 50
	}
	if config.DockerDefaults.ServiceCritGapPct > 0 &&
		config.DockerDefaults.ServiceCritGapPct < config.DockerDefaults.ServiceWarnGapPct {
		report.record(log.Warn().
			Int("warnGapPercent", config.DockerDefaults.ServiceWarnGapPct).
			Int("criticalGapPercent", config.DockerDefaults.ServiceCritGapPct),
			"Adjusting Docker service critical gap to match warning gap")
		config.DockerDefaults.ServiceCritGapPct = config.DockerDefaults.ServiceWarnGapPct
	}
	if config.DockerDefaults.StatePoweredOffSeverity == "" {
		config.DockerDefaults.StatePoweredOffSeverity = AlertLevelWarning
	}
	config.DockerDefaults.StatePoweredOffSeverity = NormalizePoweredOffSeverity(config.DockerDefaults.StatePoweredOffSeverity)
	if config.DockerDefaults.UpdateAlertDelayHours == 0 {
		config.DockerDefaults.UpdateAlertDelayHours = 24
	}
}

// NormalizePMGDefaults fills unset PMG thresholds with their factory values.
// Each threshold is Off at 0, as the PMG checks read it.
func NormalizePMGDefaults(config *AlertConfig) {
	d := &config.PMGDefaults
	d.QueueTotalWarning = normalizeThresholdCount(d.QueueTotalWarning, 500)
	d.QueueTotalCritical = normalizeThresholdCount(d.QueueTotalCritical, 1000)
	d.OldestMessageWarnMins = normalizeThresholdCount(d.OldestMessageWarnMins, 30)
	d.OldestMessageCritMins = normalizeThresholdCount(d.OldestMessageCritMins, 60)
	d.DeferredQueueWarn = normalizeThresholdCount(d.DeferredQueueWarn, 200)
	d.DeferredQueueCritical = normalizeThresholdCount(d.DeferredQueueCritical, 500)
	d.HoldQueueWarn = normalizeThresholdCount(d.HoldQueueWarn, 100)
	d.HoldQueueCritical = normalizeThresholdCount(d.HoldQueueCritical, 300)
	d.QuarantineSpamWarn = normalizeThresholdCount(d.QuarantineSpamWarn, 2000)
	d.QuarantineSpamCritical = normalizeThresholdCount(d.QuarantineSpamCritical, 5000)
	d.QuarantineVirusWarn = normalizeThresholdCount(d.QuarantineVirusWarn, 2000)
	d.QuarantineVirusCritical = normalizeThresholdCount(d.QuarantineVirusCritical, 5000)
	d.QuarantineGrowthWarnPct = normalizeThresholdCount(d.QuarantineGrowthWarnPct, 25)
	d.QuarantineGrowthWarnMin = normalizeThresholdCount(d.QuarantineGrowthWarnMin, 250)
	d.QuarantineGrowthCritPct = normalizeThresholdCount(d.QuarantineGrowthCritPct, 50)
	d.QuarantineGrowthCritMin = normalizeThresholdCount(d.QuarantineGrowthCritMin, 500)
}

// NormalizePBSDefaults ensures PBS server threshold defaults exist.
// Trigger=0 is allowed and means "disable alerting for this metric".
func NormalizePBSDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizePBSDefaults(config)
}

func (report normalizationLog) normalizePBSDefaults(config *AlertConfig) {
	config.PBSDefaults.CPU = report.normalizeThresholdPointer(config.PBSDefaults.CPU, 80, 75, "pbs.cpu")
	config.PBSDefaults.Memory = report.normalizeThresholdPointer(config.PBSDefaults.Memory, 85, 80, "pbs.memory")
}

// NormalizeSnapshotDefaults preserves 0 as Off for each age level, matching
// the thresholds editor and the persisted config.
func NormalizeSnapshotDefaults(config *AlertConfig) {
	if config.SnapshotDefaults.WarningDays < 0 {
		config.SnapshotDefaults.WarningDays = 0
	}
	if config.SnapshotDefaults.CriticalDays < 0 {
		config.SnapshotDefaults.CriticalDays = 0
	}
	if config.SnapshotDefaults.CriticalDays > 0 && config.SnapshotDefaults.WarningDays > config.SnapshotDefaults.CriticalDays {
		config.SnapshotDefaults.WarningDays = config.SnapshotDefaults.CriticalDays
	}
	if config.SnapshotDefaults.WarningSizeGiB < 0 {
		config.SnapshotDefaults.WarningSizeGiB = 0
	}
	if config.SnapshotDefaults.CriticalSizeGiB < 0 {
		config.SnapshotDefaults.CriticalSizeGiB = 0
	}
	if config.SnapshotDefaults.CriticalSizeGiB > 0 && config.SnapshotDefaults.WarningSizeGiB > config.SnapshotDefaults.CriticalSizeGiB {
		config.SnapshotDefaults.WarningSizeGiB = config.SnapshotDefaults.CriticalSizeGiB
	}
	if config.SnapshotDefaults.CriticalSizeGiB == 0 && config.SnapshotDefaults.WarningSizeGiB > 0 {
		config.SnapshotDefaults.CriticalSizeGiB = config.SnapshotDefaults.WarningSizeGiB
	}
}

// rehomeLegacyHostDiskOverrides moves per-filesystem overrides that v4 and v5
// stored as "host:<host ID>/disk:<label>" onto "agent:<host ID>/disk:<label>",
// the key the evaluator and the thresholds page read. The host ID and label are
// spelled the same in both, so the move needs no live inventory. An override
// already stored under the current key wins.
func rehomeLegacyHostDiskOverrides(config *AlertConfig) {
	var rehomed map[string]ThresholdConfig
	for id, override := range config.Overrides {
		rest, ok := strings.CutPrefix(id, "host:")
		if !ok {
			continue
		}
		if hostID, label, found := strings.Cut(rest, "/disk:"); !found || hostID == "" || label == "" {
			continue
		}
		if rehomed == nil {
			// The map can be shared with the running configuration.
			rehomed = maps.Clone(config.Overrides)
		}
		delete(rehomed, id)
		if _, taken := config.Overrides["agent:"+rest]; !taken {
			rehomed["agent:"+rest] = override
		}
	}
	if rehomed != nil {
		config.Overrides = rehomed
	}
}

// NormalizeRecoveryOverrides rewrites per-guest backup/snapshot overrides whose
// threshold values are exact copies of the current global defaults into sparse
// overrides that carry only the enabled flag. The legacy per-guest toggle
// persisted a full copy of the globals just to flip enabled, freezing the
// threshold values so later global edits silently stopped applying to those
// guests (#1126). Zero-valued fields inherit the global default at evaluation
// time, so the rewrite is behavior-preserving at the moment it runs and lets
// the override track future global changes. Overrides whose thresholds differ
// from the current globals are left alone: persisted values cannot distinguish
// an intentional override from a legacy copy made before the globals changed.
func NormalizeRecoveryOverrides(config *AlertConfig) {
	for id, override := range config.Overrides {
		changed := false
		if b := override.Backup; b != nil {
			if b.InheritEnabled {
				// Keep enabled current for readers of the normalized config.
				// These are not legacy copies: preserve deliberate freshness hours.
				resolved := *b
				resolved.Enabled = config.BackupDefaults.Enabled
				override.Backup = &resolved
				changed = true
			} else if b.WarningDays == config.BackupDefaults.WarningDays &&
				b.CriticalDays == config.BackupDefaults.CriticalDays &&
				b.FreshHours == config.BackupDefaults.FreshHours &&
				b.StaleHours == config.BackupDefaults.StaleHours {
				override.Backup = &BackupAlertConfig{
					Enabled:             b.Enabled,
					ExcludeFromCoverage: b.ExcludeFromCoverage,
				}
				changed = true
			}
		}
		if s := override.Snapshot; s != nil {
			if s.WarningDays == config.SnapshotDefaults.WarningDays &&
				s.CriticalDays == config.SnapshotDefaults.CriticalDays &&
				s.WarningSizeGiB == config.SnapshotDefaults.WarningSizeGiB &&
				s.CriticalSizeGiB == config.SnapshotDefaults.CriticalSizeGiB {
				override.Snapshot = &SnapshotAlertConfig{Enabled: s.Enabled}
				changed = true
			}
		}
		if changed {
			config.Overrides[id] = override
		}
	}
}

// BackupAlertsEnabled reports whether any guest can raise a backup-age alert:
// the default is on, or one guest has its own setting turned on.
func (c *AlertConfig) BackupAlertsEnabled() bool {
	if c.BackupDefaults.Enabled {
		return true
	}
	for _, override := range c.Overrides {
		if override.Backup != nil && !override.Backup.InheritEnabled && override.Backup.Enabled {
			return true
		}
	}
	return false
}

// SnapshotAlertsEnabled is the snapshot counterpart of BackupAlertsEnabled.
func (c *AlertConfig) SnapshotAlertsEnabled() bool {
	if c.SnapshotDefaults.Enabled {
		return true
	}
	for _, override := range c.Overrides {
		if override.Snapshot != nil && override.Snapshot.Enabled {
			return true
		}
	}
	return false
}

func NormalizeBackupDefaults(config *AlertConfig) {
	if config.BackupDefaults.WarningDays < 0 {
		config.BackupDefaults.WarningDays = 0
	}
	if config.BackupDefaults.CriticalDays < 0 {
		config.BackupDefaults.CriticalDays = 0
	}
	if config.BackupDefaults.CriticalDays > 0 && config.BackupDefaults.WarningDays > config.BackupDefaults.CriticalDays {
		config.BackupDefaults.WarningDays = config.BackupDefaults.CriticalDays
	}
	if config.BackupDefaults.FreshHours <= 0 {
		config.BackupDefaults.FreshHours = 24
	}
	if config.BackupDefaults.StaleHours <= 0 {
		config.BackupDefaults.StaleHours = 72
	}
	if config.BackupDefaults.StaleHours < config.BackupDefaults.FreshHours {
		config.BackupDefaults.StaleHours = config.BackupDefaults.FreshHours
	}
	if config.BackupDefaults.AlertOrphaned == nil {
		alertOrphaned := true
		config.BackupDefaults.AlertOrphaned = &alertOrphaned
	}
	// Coverage exclusion is strictly per-workload (Overrides[id].Backup).
	config.BackupDefaults.InheritEnabled = false
	config.BackupDefaults.ExcludeFromCoverage = false
	if len(config.BackupDefaults.IgnoreVMIDs) > 0 {
		seen := make(map[string]struct{}, len(config.BackupDefaults.IgnoreVMIDs))
		normalized := make([]string, 0, len(config.BackupDefaults.IgnoreVMIDs))
		for _, entry := range config.BackupDefaults.IgnoreVMIDs {
			value := strings.TrimSpace(entry)
			if value == "" {
				continue
			}
			if _, exists := seen[value]; exists {
				continue
			}
			seen[value] = struct{}{}
			normalized = append(normalized, value)
		}
		config.BackupDefaults.IgnoreVMIDs = normalized
	}
}

func NormalizeNodeDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeNodeDefaults(config)
}

func (report normalizationLog) normalizeNodeDefaults(config *AlertConfig) {
	config.NodeDefaults.Temperature = report.normalizeThresholdPointer(config.NodeDefaults.Temperature, 80, 75, "node.temperature")
}

func NormalizeAgentDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeAgentDefaults(config)
}

func (report normalizationLog) normalizeAgentDefaults(config *AlertConfig) {
	config.AgentDefaults.CPU = report.normalizeThresholdPointer(config.AgentDefaults.CPU, 80, 75, "agent.cpu")
	config.AgentDefaults.Memory = report.normalizeThresholdPointer(config.AgentDefaults.Memory, 85, 80, "agent.memory")
	config.AgentDefaults.Disk = report.normalizeThresholdPointer(config.AgentDefaults.Disk, 90, 85, "agent.disk")
	config.AgentDefaults.DiskTemperature = report.normalizeThresholdPointer(config.AgentDefaults.DiskTemperature, 55, 50, "agent.diskTemperature")
	normalizeSMARTDefaults(&config.AgentDefaults)

	NormalizeDiskFillByType(config)
	NormalizeDiskTempByType(config)
}

func normalizeSMARTDefaults(config *ThresholdConfig) {
	if config.SMARTHealthFailure == nil {
		config.SMARTHealthFailure = smartIntPtr(1)
	} else if *config.SMARTHealthFailure != 0 {
		*config.SMARTHealthFailure = 1
	}
	config.SMARTReallocated = normalizeNonNegativeInt64(config.SMARTReallocated, 1)
	config.SMARTPending = normalizeNonNegativeInt64(config.SMARTPending, 1)
	config.SMARTUncorrectable = normalizeNonNegativeInt64(config.SMARTUncorrectable, 1)
	config.SMARTMediaErrors = normalizeNonNegativeInt64(config.SMARTMediaErrors, 1)
	config.SMARTCRCErrorDelta = normalizeNonNegativeInt64(config.SMARTCRCErrorDelta, 1)
	config.SMARTLifeWarning = normalizePercentage(config.SMARTLifeWarning, 10)
	config.SMARTLifeCritical = normalizePercentage(config.SMARTLifeCritical, 5)
	config.SMARTSpareWarning = normalizePercentage(config.SMARTSpareWarning, 20)
	config.SMARTSpareCritical = normalizePercentage(config.SMARTSpareCritical, 10)

	if *config.SMARTLifeWarning > 0 && *config.SMARTLifeCritical > *config.SMARTLifeWarning {
		*config.SMARTLifeCritical = *config.SMARTLifeWarning
	}
	if *config.SMARTSpareWarning > 0 && *config.SMARTSpareCritical > *config.SMARTSpareWarning {
		*config.SMARTSpareCritical = *config.SMARTSpareWarning
	}
}

func normalizeNonNegativeInt64(value *int64, fallback int64) *int64 {
	if value == nil || *value < 0 {
		return smartInt64Ptr(fallback)
	}
	return value
}

func normalizePercentage(value *int, fallback int) *int {
	if value == nil || *value < 0 {
		return smartIntPtr(fallback)
	}
	if *value > 100 {
		*value = 100
	}
	return value
}

func smartIntPtr(value int) *int { return &value }

func smartInt64Ptr(value int64) *int64 { return &value }

// normalizeThresholdPointer is the canonical hysteresis normalizer. A missing
// or negative threshold takes the factory default, a zero trigger means off,
// and a positive trigger always keeps a clear below it: a missing clear sits
// 5 points under the trigger, floored at 0 for triggers of 5 or less, never
// the factory clear (which would sit above a low trigger), and a clear at or
// above the trigger is repaired.
func (report normalizationLog) normalizeThresholdPointer(
	current *HysteresisThreshold,
	defaultTrigger float64,
	defaultClear float64,
	metricName string,
) *HysteresisThreshold {
	if current == nil || current.Trigger < 0 {
		return &HysteresisThreshold{Trigger: defaultTrigger, Clear: defaultClear}
	}
	normalized := *current
	if normalized.Trigger == 0 {
		normalized.Clear = 0
		return &normalized
	}
	if normalized.Clear <= 0 {
		normalized.Clear = normalized.Trigger - 5
		if normalized.Clear < 0 {
			normalized.Clear = 0
		}
	}
	report.ensureValidHysteresis(&normalized, metricName)
	return &normalized
}

// NormalizeHysteresisThreshold exposes normalizeThresholdPointer for other
// packages (e.g., config persistence).
func NormalizeHysteresisThreshold(current *HysteresisThreshold, defaultTrigger, defaultClear float64, metricName string) *HysteresisThreshold {
	return normalizationLog(nil).normalizeThresholdPointer(current, defaultTrigger, defaultClear, metricName)
}

func NormalizeKubernetesDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeKubernetesDefaults(config)
}

func (report normalizationLog) normalizeKubernetesDefaults(config *AlertConfig) {
	config.KubernetesDefaults.CPU = report.normalizeThresholdPointer(config.KubernetesDefaults.CPU, 80, 75, "kubernetes.cpu")
	config.KubernetesDefaults.Memory = report.normalizeThresholdPointer(config.KubernetesDefaults.Memory, 85, 80, "kubernetes.memory")
	config.KubernetesDefaults.Disk = report.normalizeThresholdPointer(config.KubernetesDefaults.Disk, 90, 85, "kubernetes.disk")

	config.KubernetesDefaults.DiskRead = report.normalizeThresholdPointer(config.KubernetesDefaults.DiskRead, 0, 0, "kubernetes.diskRead")
	config.KubernetesDefaults.DiskWrite = report.normalizeThresholdPointer(config.KubernetesDefaults.DiskWrite, 0, 0, "kubernetes.diskWrite")
	config.KubernetesDefaults.NetworkIn = report.normalizeThresholdPointer(config.KubernetesDefaults.NetworkIn, 0, 0, "kubernetes.networkIn")
	config.KubernetesDefaults.NetworkOut = report.normalizeThresholdPointer(config.KubernetesDefaults.NetworkOut, 0, 0, "kubernetes.networkOut")
}

func NormalizeTrueNASDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeTrueNASDefaults(config)
}

func (report normalizationLog) normalizeTrueNASDefaults(config *AlertConfig) {
	config.TrueNASDefaults.CPU = report.normalizeThresholdPointer(config.TrueNASDefaults.CPU, 80, 75, "truenas.cpu")
	config.TrueNASDefaults.Memory = report.normalizeThresholdPointer(config.TrueNASDefaults.Memory, 85, 80, "truenas.memory")
	config.TrueNASDefaults.Disk = report.normalizeThresholdPointer(config.TrueNASDefaults.Disk, 85, 80, "truenas.disk")
	config.TrueNASDefaults.Usage = report.normalizeThresholdPointer(config.TrueNASDefaults.Usage, 85, 80, "truenas.usage")
	config.TrueNASDefaults.Temperature = report.normalizeThresholdPointer(config.TrueNASDefaults.Temperature, 80, 75, "truenas.temperature")
	config.TrueNASDefaults.DiskRead = report.normalizeThresholdPointer(config.TrueNASDefaults.DiskRead, 0, 0, "truenas.diskRead")
	config.TrueNASDefaults.DiskWrite = report.normalizeThresholdPointer(config.TrueNASDefaults.DiskWrite, 0, 0, "truenas.diskWrite")
	config.TrueNASDefaults.NetworkIn = report.normalizeThresholdPointer(config.TrueNASDefaults.NetworkIn, 0, 0, "truenas.networkIn")
	config.TrueNASDefaults.NetworkOut = report.normalizeThresholdPointer(config.TrueNASDefaults.NetworkOut, 0, 0, "truenas.networkOut")

	config.TrueNASDiskDefaults.Temperature = report.normalizeTrueNASDiskTemperature(config.TrueNASDiskDefaults.Temperature, config.TrueNASDiskTemperatureByType)
	config.TrueNASDiskTemperatureByType = true
}

// normalizeTrueNASDiskTemperature keeps the TrueNAS Disks temperature default
// unset unless the user chose one. Unset, each TrueNAS disk follows the disk
// temperature policy for its type. Before that, the factory default was a
// flat 55/50 and the thresholds page wrote it back on every save, so in a
// config written before (byType false) a stored 55/50 marks a value nobody
// chose and is migrated to unset. Any other value is the user's TrueNAS-wide
// choice and is kept, 0 meaning off. Once byType is set, 55 is a choice too.
func (report normalizationLog) normalizeTrueNASDiskTemperature(current *HysteresisThreshold, byType bool) *HysteresisThreshold {
	if current == nil || current.Trigger < 0 {
		return nil
	}
	if !byType && current.Trigger == legacyTrueNASDiskTemperatureTrigger &&
		(current.Clear == legacyTrueNASDiskTemperatureClear || current.Clear <= 0) {
		return nil
	}
	return report.normalizeThresholdPointer(current, 0, 0, "truenas.disk.temperature")
}

// The flat TrueNAS disk temperature factory default before TrueNAS disks
// followed the disk temperature policy.
const (
	legacyTrueNASDiskTemperatureTrigger = 55
	legacyTrueNASDiskTemperatureClear   = 50
)

func NormalizeVMwareDefaults(config *AlertConfig) {
	normalizationLog(nil).normalizeVMwareDefaults(config)
}

func (report normalizationLog) normalizeVMwareDefaults(config *AlertConfig) {
	config.VMwareDefaults.CPU = report.normalizeThresholdPointer(config.VMwareDefaults.CPU, 80, 75, "vmware.cpu")
	config.VMwareDefaults.Memory = report.normalizeThresholdPointer(config.VMwareDefaults.Memory, 85, 80, "vmware.memory")
	config.VMwareDefaults.Disk = report.normalizeThresholdPointer(config.VMwareDefaults.Disk, 90, 85, "vmware.disk")
	config.VMwareDefaults.Usage = report.normalizeThresholdPointer(config.VMwareDefaults.Usage, 85, 80, "vmware.usage")
	config.VMwareDefaults.DiskRead = report.normalizeThresholdPointer(config.VMwareDefaults.DiskRead, 0, 0, "vmware.diskRead")
	config.VMwareDefaults.DiskWrite = report.normalizeThresholdPointer(config.VMwareDefaults.DiskWrite, 0, 0, "vmware.diskWrite")
	config.VMwareDefaults.NetworkIn = report.normalizeThresholdPointer(config.VMwareDefaults.NetworkIn, 0, 0, "vmware.networkIn")
	config.VMwareDefaults.NetworkOut = report.normalizeThresholdPointer(config.VMwareDefaults.NetworkOut, 0, 0, "vmware.networkOut")
}

// diskFillByTypeDefaults returns the canonical per-type fill-% defaults.
// Keys are lowercase hardware type strings.
func diskFillByTypeDefaults() map[string]HysteresisThreshold {
	return map[string]HysteresisThreshold{
		"nvme": {Trigger: 92, Clear: 87},
		"sata": {Trigger: 90, Clear: 85},
		"hdd":  {Trigger: 85, Clear: 80},
	}
}

// NormalizeDiskFillByType ensures AlertConfig.DiskFillByType is seeded with
// lowercase nvme/sata/hdd defaults when nil, lowercases any existing keys,
// and resets a non-positive trigger to the default for that key. A positive
// trigger is preserved and its clear follows normalizeThresholdPointer.
func NormalizeDiskFillByType(config *AlertConfig) {
	defaults := diskFillByTypeDefaults()
	if config.DiskFillByType == nil {
		copyMap := make(map[string]HysteresisThreshold, len(defaults))
		for k, v := range defaults {
			copyMap[k] = v
		}
		config.DiskFillByType = copyMap
		return
	}

	// Lowercase any non-lowercase keys, moving values into the canonical position.
	for key, value := range config.DiskFillByType {
		lower := strings.ToLower(strings.TrimSpace(key))
		if lower == key {
			continue
		}
		delete(config.DiskFillByType, key)
		if lower == "" {
			continue
		}
		if _, exists := config.DiskFillByType[lower]; !exists {
			config.DiskFillByType[lower] = value
		}
	}

	// Ensure all canonical keys are present with a positive trigger.
	for key, defaultVal := range defaults {
		current, ok := config.DiskFillByType[key]
		if !ok || current.Trigger <= 0 {
			config.DiskFillByType[key] = defaultVal
			continue
		}
		config.DiskFillByType[key] = *normalizationLog(nil).normalizeThresholdPointer(&current, defaultVal.Trigger, defaultVal.Clear, "diskFillByType."+key)
	}
}

// diskTempByTypeDefaults returns the canonical per-type SMART temperature defaults.
// Keys are lowercase HostDiskSMART.Type values.
func diskTempByTypeDefaults() map[string]HysteresisThreshold {
	return map[string]HysteresisThreshold{
		"nvme": {Trigger: 70, Clear: 65},
		"sas":  {Trigger: 65, Clear: 60},
		"sata": {Trigger: 55, Clear: 50},
	}
}

// NormalizeDiskTempByType ensures AlertConfig.DiskTempByType is seeded with
// lowercase nvme/sas/sata defaults when nil, lowercases any existing keys,
// and resets a non-positive trigger to the default for that key. A positive
// trigger is preserved and its clear follows normalizeThresholdPointer.
func NormalizeDiskTempByType(config *AlertConfig) {
	defaults := diskTempByTypeDefaults()
	if config.DiskTempByType == nil {
		copyMap := make(map[string]HysteresisThreshold, len(defaults))
		for k, v := range defaults {
			copyMap[k] = v
		}
		config.DiskTempByType = copyMap
		return
	}

	for key, value := range config.DiskTempByType {
		lower := strings.ToLower(strings.TrimSpace(key))
		if lower == key {
			continue
		}
		delete(config.DiskTempByType, key)
		if lower == "" {
			continue
		}
		if _, exists := config.DiskTempByType[lower]; !exists {
			config.DiskTempByType[lower] = value
		}
	}

	for key, defaultVal := range defaults {
		current, ok := config.DiskTempByType[key]
		if !ok || current.Trigger <= 0 {
			config.DiskTempByType[key] = defaultVal
			continue
		}
		config.DiskTempByType[key] = *normalizationLog(nil).normalizeThresholdPointer(&current, defaultVal.Trigger, defaultVal.Clear, "diskTempByType."+key)
	}
}

func NormalizeGeneralSettings(config *AlertConfig) {
	if config.MinimumDelta <= 0 {
		config.MinimumDelta = 2.0
	}
	if config.SuppressionWindow <= 0 {
		config.SuppressionWindow = 5
	}
	if config.HysteresisMargin <= 0 {
		config.HysteresisMargin = 5.0
	}
	if config.ObservationWindowHours <= 0 {
		config.ObservationWindowHours = 24
	}
	if config.FlappingWindowSeconds <= 0 {
		config.FlappingWindowSeconds = 300
	}
	if config.FlappingThreshold <= 0 {
		config.FlappingThreshold = 5
	}
	if config.FlappingCooldownMinutes <= 0 {
		config.FlappingCooldownMinutes = 15
	}
}

func NormalizeTimeThresholds(config *AlertConfig) {
	NormalizeAlertConfigAliases(config)
	config.MetricTimeThresholds = normalizeMetricTimeThresholds(config.MetricTimeThresholds)

	const defaultDelaySeconds = 5
	if config.TimeThresholds == nil {
		config.TimeThresholds = make(map[string]int)
	}
	ensureDelay := func(key string) {
		delay, ok := config.TimeThresholds[key]
		if !ok || delay < 0 {
			config.TimeThresholds[key] = defaultDelaySeconds
		}
	}
	ensureDelay("guest")
	ensureDelay("node")
	ensureDelay("storage")
	ensureDelay("pbs")
	ensureDelay("agent")
	ensureDelay("k8s-cluster")
	ensureDelay("k8s-node")
	ensureDelay("k8s-deployment")
	ensureDelay("k8s-namespace")
	ensureDelay("pod")
	ensureDelay("truenas-system")
	ensureDelay("truenas-pool")
	ensureDelay("truenas-dataset")
	ensureDelay("truenas-disk")
	// Proxmox disk temperature alerts: the factory stability window for a
	// noisy gauge applies to this type's unchanged default, as it does to
	// agent and TrueNAS disk temperatures.
	ensureDelay("proxmox-disk")
	ensureDelay("vmware-host")
	ensureDelay("vmware-vm")
	ensureDelay("vmware-datastore")
	ensureDelay("vmware-network")
	if delay, ok := config.TimeThresholds["all"]; ok && delay < 0 {
		config.TimeThresholds["all"] = defaultDelaySeconds
	}
}

func ValidateHysteresisThresholds(config *AlertConfig) {
	normalizationLog(nil).validateHysteresisThresholds(config)
}

func (report normalizationLog) validateHysteresisThresholds(config *AlertConfig) {
	report.ensureValidHysteresis(config.GuestDefaults.CPU, "guest.cpu")
	report.ensureValidHysteresis(config.GuestDefaults.Memory, "guest.memory")
	report.ensureValidHysteresis(config.GuestDefaults.Disk, "guest.disk")
	report.ensureValidHysteresis(config.NodeDefaults.CPU, "node.cpu")
	report.ensureValidHysteresis(config.NodeDefaults.Memory, "node.memory")
	report.ensureValidHysteresis(config.NodeDefaults.Temperature, "node.temperature")
	report.ensureValidHysteresis(config.PBSDefaults.CPU, "pbs.cpu")
	report.ensureValidHysteresis(config.PBSDefaults.Memory, "pbs.memory")
	report.ensureValidHysteresis(&config.StorageDefault, "storage")
	report.ensureValidHysteresis(config.KubernetesDefaults.CPU, "kubernetes.cpu")
	report.ensureValidHysteresis(config.KubernetesDefaults.Memory, "kubernetes.memory")
	report.ensureValidHysteresis(config.KubernetesDefaults.Disk, "kubernetes.disk")
	report.ensureValidHysteresis(config.TrueNASDefaults.CPU, "truenas.cpu")
	report.ensureValidHysteresis(config.TrueNASDefaults.Memory, "truenas.memory")
	report.ensureValidHysteresis(config.TrueNASDefaults.Disk, "truenas.disk")
	report.ensureValidHysteresis(config.TrueNASDefaults.Usage, "truenas.usage")
	report.ensureValidHysteresis(config.TrueNASDefaults.Temperature, "truenas.temperature")
	report.ensureValidHysteresis(config.TrueNASDiskDefaults.Temperature, "truenas.disk.temperature")
	report.ensureValidHysteresis(config.VMwareDefaults.CPU, "vmware.cpu")
	report.ensureValidHysteresis(config.VMwareDefaults.Memory, "vmware.memory")
	report.ensureValidHysteresis(config.VMwareDefaults.Disk, "vmware.disk")
	report.ensureValidHysteresis(config.VMwareDefaults.Usage, "vmware.usage")
	report.ensureValidHysteresis(config.AgentDefaults.CPU, "agent.cpu")
	report.ensureValidHysteresis(config.AgentDefaults.Memory, "agent.memory")
	report.ensureValidHysteresis(config.AgentDefaults.Disk, "agent.disk")
	report.ensureValidHysteresis(config.AgentDefaults.DiskTemperature, "agent.diskTemperature")
}

func ValidateQuietHoursTimezone(config *AlertConfig) {
	normalizationLog(nil).validateQuietHoursTimezone(config)
}

func (report normalizationLog) validateQuietHoursTimezone(config *AlertConfig) *time.Location {
	quiet := &config.Schedule.QuietHours
	if !quiet.Enabled || quiet.Timezone == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(quiet.Timezone)
	if err != nil {
		report.record(log.Error().Err(err).Str("timezone", quiet.Timezone),
			"Invalid timezone in quiet hours config, disabling quiet hours")
		quiet.Enabled = false
		return time.Local
	}
	return loc
}

func normalizeMetricTimeThresholds(input map[string]map[string]int) map[string]map[string]int {
	if len(input) == 0 {
		return nil
	}

	normalized := make(map[string]map[string]int)
	for rawType, metrics := range input {
		typeKey := CanonicalAlertResourceType(rawType)
		if typeKey == "" || len(metrics) == 0 {
			continue
		}
		if typeKey != "all" && isUnsupportedLegacyAlertResourceType(typeKey) {
			continue
		}
		for rawMetric, delay := range metrics {
			metricKey := strings.ToLower(strings.TrimSpace(rawMetric))
			if metricKey == "" || delay < 0 {
				continue
			}
			if _, exists := normalized[typeKey]; !exists {
				normalized[typeKey] = make(map[string]int)
			}
			normalized[typeKey][metricKey] = delay
		}
	}

	if len(normalized) == 0 {
		return nil
	}

	return normalized
}

// NormalizeMetricTimeThresholds exposes normalization for other packages (e.g., config persistence).
func NormalizeMetricTimeThresholds(input map[string]map[string]int) map[string]map[string]int {
	return normalizeMetricTimeThresholds(input)
}

const (
	// DefaultCPUEvaluationWindowSeconds smooths short-lived CPU bursts while
	// remaining responsive enough for operational alerting.
	DefaultCPUEvaluationWindowSeconds = 5 * 60
	MaxMetricEvaluationWindowSeconds  = 60 * 60
)

var supportedWindowedMetrics = map[string]struct{}{
	"cpu":        {},
	"diskread":   {},
	"diskwrite":  {},
	"networkin":  {},
	"networkout": {},
}

// NormalizeMetricEvaluationWindows canonicalizes rolling-window settings.
// Explicit zero values are retained because zero means evaluate the current
// observation. An absent global CPU rule is seeded with the safe 5-minute
// default for both new and migrated configurations.
func NormalizeMetricEvaluationWindows(input map[string]map[string]int) map[string]map[string]int {
	normalized := make(map[string]map[string]int)
	for rawType, metrics := range input {
		typeKey := CanonicalAlertResourceType(rawType)
		if typeKey == "" || (typeKey != "all" && isUnsupportedLegacyAlertResourceType(typeKey)) {
			continue
		}
		for rawMetric, window := range metrics {
			metricKey := strings.ToLower(strings.TrimSpace(rawMetric))
			if _, supported := supportedWindowedMetrics[metricKey]; !supported || window < 0 {
				continue
			}
			if window > MaxMetricEvaluationWindowSeconds {
				window = MaxMetricEvaluationWindowSeconds
			}
			if _, exists := normalized[typeKey]; !exists {
				normalized[typeKey] = make(map[string]int)
			}
			normalized[typeKey][metricKey] = window
		}
	}

	if _, exists := normalized["all"]; !exists {
		normalized["all"] = make(map[string]int)
	}
	if _, exists := normalized["all"]["cpu"]; !exists {
		normalized["all"]["cpu"] = DefaultCPUEvaluationWindowSeconds
	}
	return normalized
}

// NormalizeDockerIgnoredPrefixes trims, deduplicates, and lowercases comparison keys for ignored Docker containers.
func NormalizeDockerIgnoredPrefixes(prefixes []string) []string {
	if len(prefixes) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(prefixes))
	normalized := make([]string, 0, len(prefixes))

	for _, prefix := range prefixes {
		trimmed := strings.TrimSpace(prefix)
		if trimmed == "" {
			continue
		}

		lower := strings.ToLower(trimmed)
		if _, exists := seen[lower]; exists {
			continue
		}
		seen[lower] = struct{}{}
		normalized = append(normalized, trimmed)
	}

	if len(normalized) == 0 {
		return nil
	}

	return normalized
}

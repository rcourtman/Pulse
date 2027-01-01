package storagehealth

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	unraidstatus "github.com/rcourtman/pulse-go-rewrite/internal/unraid"
)

func AssessHostRAIDArray(array models.HostRAIDArray) Assessment {
	assessment := Assessment{Level: RiskHealthy}
	addReason := func(code string, severity RiskLevel, summary string) {
		assessment.Reasons = append(assessment.Reasons, Reason{
			Code:     code,
			Severity: severity,
			Summary:  summary,
		})
		if severityRank(severity) > severityRank(assessment.Level) {
			assessment.Level = severity
		}
	}

	stateLower := strings.ToLower(strings.TrimSpace(array.State))
	operation := strings.ToLower(strings.TrimSpace(array.Operation))
	isMaintenance := operation == "check" || operation == "resync"
	isRebuilding := !isMaintenance && (operation == "recovery" ||
		operation == "reshape" ||
		(operation == "" && (strings.Contains(stateLower, "recover") ||
			(array.RebuildPercent > 0 && !strings.Contains(stateLower, "clean") && !strings.Contains(stateLower, "check")))))

	requiredDevices := array.RequiredDevices
	if requiredDevices <= 0 {
		requiredDevices = array.TotalDevices
		// Older mdadm reports include spares in TotalDevices, unlike mdstat's
		// required/active bitmap. Accept only a corroborated healthy tuple;
		// subtracting spares from every legacy total would hide missing members.
		if (stateLower == "clean" || stateLower == "active") && array.FailedDevices == 0 &&
			array.SpareDevices > 0 && array.ActiveDevices > 0 &&
			array.TotalDevices > array.ActiveDevices &&
			array.TotalDevices-array.ActiveDevices == array.SpareDevices &&
			array.WorkingDevices == array.TotalDevices {
			requiredDevices = array.ActiveDevices
		}
	}
	memberDeficit := requiredDevices > 0 && array.ActiveDevices >= 0 && array.ActiveDevices < requiredDevices &&
		(array.ActiveDevices > 0 || array.RequiredDevices > 0)
	if strings.Contains(stateLower, "degraded") || array.FailedDevices > 0 || memberDeficit {
		summary := fmt.Sprintf("RAID array %s is degraded", array.Device)
		if array.FailedDevices > 0 {
			summary = fmt.Sprintf("RAID array %s has %d failed device(s)", array.Device, array.FailedDevices)
		}
		addReason("raid_degraded", RiskCritical, summary)
	}

	if state := unavailableRAIDState(stateLower, array.Level); state != "" {
		addReason("raid_unavailable", RiskCritical, fmt.Sprintf("RAID array %s is %s", array.Device, strings.ToUpper(state)))
	}

	if isRebuilding {
		summary := fmt.Sprintf("RAID array %s is rebuilding", array.Device)
		if array.RebuildPercent > 0 {
			summary = fmt.Sprintf("RAID array %s is rebuilding (%.0f%%)", array.Device, array.RebuildPercent)
		}
		addReason("raid_rebuilding", RiskWarning, summary)
	}

	sortReasons(&assessment)
	return assessment
}

// unavailableRAIDState returns the part of an md state that says the array
// cannot serve its data, or "". mdadm joins several parts with commas, as in
// "clean, FAILED", which Synology also reports for a crashed volume whose
// member counts still look complete.
func unavailableRAIDState(state, level string) string {
	for _, part := range strings.Split(state, ",") {
		part = strings.TrimSpace(part)
		switch part {
		case "faulted", "offline", "removed", "unavail", "failed", "broken":
			return part
		case "inactive":
			// A firmware RAID container only holds member arrays and is
			// always inactive itself.
			if !strings.EqualFold(strings.TrimSpace(level), "container") {
				return part
			}
		}
	}
	return ""
}

// VendorManagedSystemRAIDDevices returns internal md arrays that should stay
// out of customer-facing storage state for known NAS vendors.
func VendorManagedSystemRAIDDevices(host models.Host) []string {
	switch {
	case hostMatchesVendorHint(host, "synology", "dsm"):
		return []string{"md0", "md1"}
	case hostMatchesVendorHint(host, "qnap", "qts", "quts"):
		return []string{"md9", "md13"}
	default:
		return nil
	}
}

// IsVendorManagedSystemRAIDArray reports whether the array is a vendor-managed
// internal system volume that should be suppressed for this host.
func IsVendorManagedSystemRAIDArray(host models.Host, array models.HostRAIDArray) bool {
	device := normalizeHostRAIDDevice(array.Device)
	if device == "" {
		return false
	}

	for _, suppressed := range VendorManagedSystemRAIDDevices(host) {
		if device == suppressed {
			return true
		}
	}

	return false
}

// FilterVendorManagedSystemRAIDArrays removes vendor-managed system arrays from
// host state so every downstream consumer sees the same canonical storage view.
func FilterVendorManagedSystemRAIDArrays(host models.Host, arrays []models.HostRAIDArray) []models.HostRAIDArray {
	if len(arrays) == 0 {
		return arrays
	}

	filtered := make([]models.HostRAIDArray, 0, len(arrays))
	for _, array := range arrays {
		if IsVendorManagedSystemRAIDArray(host, array) {
			continue
		}
		filtered = append(filtered, array)
	}

	return filtered
}

func hostMatchesVendorHint(host models.Host, hints ...string) bool {
	for _, field := range []string{host.Platform, host.OSName, host.OSVersion} {
		value := strings.ToLower(strings.TrimSpace(field))
		if value == "" {
			continue
		}
		for _, hint := range hints {
			if strings.Contains(value, hint) {
				return true
			}
		}
	}

	// A name can still identify an agent that runs in a container on the NAS,
	// but a three-letter hint must be a word of its own: "woodsman" is not a
	// DSM host.
	for _, field := range []string{host.DisplayName, host.Hostname} {
		value := strings.ToLower(field)
		words := strings.FieldsFunc(value, func(r rune) bool { return r < 'a' || r > 'z' })
		for _, hint := range hints {
			if slices.Contains(words, hint) || (len(hint) > 3 && strings.Contains(value, hint)) {
				return true
			}
		}
	}

	return false
}

func normalizeHostRAIDDevice(device string) string {
	device = strings.ToLower(strings.TrimSpace(device))
	return strings.TrimPrefix(device, "/dev/")
}

func AssessZFSPool(pool models.ZFSPool) Assessment {
	assessment := Assessment{Level: RiskHealthy}
	addReason := func(code string, severity RiskLevel, summary string) {
		assessment.Reasons = append(assessment.Reasons, Reason{
			Code:     code,
			Severity: severity,
			Summary:  summary,
		})
		if severityRank(severity) > severityRank(assessment.Level) {
			assessment.Level = severity
		}
	}

	stateUpper := strings.ToUpper(strings.TrimSpace(pool.State))
	switch stateUpper {
	case "DEGRADED":
		addReason("zfs_pool_state", RiskWarning, fmt.Sprintf("ZFS pool %s is DEGRADED", pool.Name))
	case "FAULTED", "OFFLINE", "REMOVED", "UNAVAIL", "SUSPENDED":
		addReason("zfs_pool_state", RiskCritical, fmt.Sprintf("ZFS pool %s is %s", pool.Name, stateUpper))
	}

	if pool.ReadErrors > 0 || pool.WriteErrors > 0 || pool.ChecksumErrors > 0 {
		addReason(
			"zfs_pool_errors",
			RiskWarning,
			fmt.Sprintf("ZFS pool %s reports read=%d write=%d checksum=%d errors", pool.Name, pool.ReadErrors, pool.WriteErrors, pool.ChecksumErrors),
		)
	}

	if pool.DataErrors > 0 {
		addReason("zfs_data_errors", RiskCritical, fmt.Sprintf("ZFS pool %s reports %d data error(s), files may be damaged", pool.Name, pool.DataErrors))
	}

	if scan := pool.ScanDetails; scan != nil {
		function := strings.ToUpper(strings.TrimSpace(scan.Function))
		state := strings.ToUpper(strings.TrimSpace(scan.State))
		switch {
		case scan.Errors > 0:
			addReason(
				"zfs_scan_errors",
				RiskCritical,
				fmt.Sprintf("ZFS pool %s %s reports %d error(s)", pool.Name, strings.ToLower(firstNonEmpty(function, "scan")), scan.Errors),
			)
		case state == "FAILED":
			addReason("zfs_scan_failed", RiskCritical, fmt.Sprintf("ZFS pool %s %s failed", pool.Name, strings.ToLower(firstNonEmpty(function, "scan"))))
		case function == "RESILVER" && zfsScanActive(state):
			summary := fmt.Sprintf("ZFS pool %s is resilvering", pool.Name)
			if scan.Percentage > 0 {
				summary = fmt.Sprintf("ZFS pool %s is resilvering (%.1f%%)", pool.Name, scan.Percentage)
			}
			addReason("zfs_resilver_active", RiskWarning, summary)
		case function == "SCRUB" && zfsScanActive(state):
			summary := fmt.Sprintf("ZFS pool %s scrub is running", pool.Name)
			if scan.Percentage > 0 {
				summary = fmt.Sprintf("ZFS pool %s scrub is running (%.1f%%)", pool.Name, scan.Percentage)
			}
			addReason("zfs_scrub_active", RiskMonitor, summary)
		}
	} else {
		scan := strings.ToLower(strings.TrimSpace(pool.Scan))
		switch {
		case strings.Contains(scan, "resilver") && (strings.Contains(scan, "progress") || strings.Contains(scan, "scanning")):
			addReason("zfs_resilver_active", RiskWarning, fmt.Sprintf("ZFS pool %s is resilvering", pool.Name))
		case strings.Contains(scan, "scrub") && (strings.Contains(scan, "progress") || strings.Contains(scan, "scanning")):
			addReason("zfs_scrub_active", RiskMonitor, fmt.Sprintf("ZFS pool %s scrub is running", pool.Name))
		}
	}

	for _, device := range pool.Devices {
		deviceState := strings.ToUpper(strings.TrimSpace(device.State))
		deviceName := strings.TrimSpace(device.Name)
		if deviceName == "" {
			deviceName = strings.TrimSpace(device.Path)
		}
		if deviceName == "" {
			deviceName = "unknown"
		}
		if device.Missing {
			addReason("zfs_device_missing", RiskCritical, fmt.Sprintf("ZFS device %s is reported missing by pool topology", deviceName))
		}
		if device.ReadErrors > 0 || device.WriteErrors > 0 || device.ChecksumErrors > 0 {
			addReason(
				"zfs_device_errors",
				RiskWarning,
				fmt.Sprintf("ZFS device %s reports read=%d write=%d checksum=%d errors", deviceName, device.ReadErrors, device.WriteErrors, device.ChecksumErrors),
			)
		}
		if device.Missing {
			continue
		}
		switch deviceState {
		case "", "ONLINE", "AVAIL", "INUSE":
		case "DEGRADED":
			addReason("zfs_device_state", RiskWarning, fmt.Sprintf("ZFS device %s is DEGRADED", deviceName))
		case "FAULTED", "FAILED", "OFFLINE", "REMOVED", "UNAVAIL":
			addReason("zfs_device_state", RiskCritical, fmt.Sprintf("ZFS device %s is %s", deviceName, deviceState))
		default:
			// New or provider-specific states remain visible in the full ZFS
			// report but do not become failure claims without a canonical
			// mapping.
		}
	}

	sortReasons(&assessment)
	return assessment
}

func zfsScanActive(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "SCANNING", "RUNNING", "IN_PROGRESS", "INPROGRESS":
		return true
	default:
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func AssessUnraidStorage(storage models.HostUnraidStorage) Assessment {
	assessment := Assessment{Level: RiskHealthy}
	addReason := func(code string, severity RiskLevel, summary string) {
		assessment.Reasons = append(assessment.Reasons, Reason{
			Code:     code,
			Severity: severity,
			Summary:  summary,
		})
		if severityRank(severity) > severityRank(assessment.Level) {
			assessment.Level = severity
		}
	}

	disabledCount, invalidCount, missingCount := unraidDiskStateCounts(storage)

	if invalidCount > 0 {
		addReason("unraid_invalid_disks", RiskCritical, fmt.Sprintf("Unraid array reports %d invalid disk(s)", invalidCount))
	}
	if disabledCount > 0 {
		addReason("unraid_disabled_disks", RiskCritical, fmt.Sprintf("Unraid array reports %d disabled disk(s)", disabledCount))
	}
	if missingCount > 0 {
		addReason("unraid_missing_disks", RiskCritical, fmt.Sprintf("Unraid array reports %d missing disk(s)", missingCount))
	}

	// Unraid marks a slot wrong when it holds another disk than the one the
	// array recorded, and leaves the array stopped.
	wrongCount := 0
	for _, disk := range storage.Disks {
		if strings.EqualFold(strings.TrimSpace(disk.Status), "wrong") {
			wrongCount++
		}
	}
	if wrongCount > 0 {
		addReason("unraid_wrong_disks", RiskCritical, fmt.Sprintf("Unraid array reports %d wrong disk(s)", wrongCount))
	}

	parityConfigured := false
	parityHealthy := false
	for _, disk := range storage.Disks {
		if isUnraidEmptySlot(disk) {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(disk.Role))
		status := strings.ToLower(strings.TrimSpace(disk.Status))
		if role != "parity" {
			continue
		}
		parityConfigured = true
		if status == "online" {
			parityHealthy = true
			continue
		}
		if status != "" {
			addReason("unraid_parity_unavailable", RiskCritical, fmt.Sprintf("Unraid parity disk %s is %s", disk.Name, strings.ToUpper(status)))
		}
	}

	// Unraid can start pool services with no array. Only an explicit zero
	// suppresses this warning, preserving behaviour for older agents.
	if storage.ArrayStarted && !parityConfigured && (storage.NumDisks == nil || *storage.NumDisks != 0) {
		addReason("unraid_no_parity", RiskWarning, "Unraid array is running without parity protection")
	}
	if storage.ArrayStarted && parityConfigured && !parityHealthy {
		addReason("unraid_parity_unavailable", RiskCritical, "Unraid parity protection is unavailable")
	}

	if action := strings.TrimSpace(storage.SyncAction); action != "" {
		summary := fmt.Sprintf("array %s in progress", action)
		if strings.HasSuffix(action, unraidstatus.PausedSyncActionSuffix) {
			summary = fmt.Sprintf("array %s", action)
		}
		if storage.SyncProgress > 0 {
			summary = fmt.Sprintf("%s (%.0f%%)", summary, storage.SyncProgress)
		}
		addReason("unraid_sync_active", RiskWarning, summary)
	}

	sortReasons(&assessment)
	return assessment
}

func unraidDiskStateCounts(storage models.HostUnraidStorage) (disabled, invalid, missing int) {
	hasStructuredStatus := false
	for _, disk := range storage.Disks {
		if isUnraidEmptySlot(disk) {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(disk.Status))
		if status == "" {
			continue
		}
		hasStructuredStatus = true
		switch status {
		case "disabled":
			disabled++
		case "invalid":
			invalid++
		case "missing":
			missing++
		}
	}
	if hasStructuredStatus {
		return disabled, invalid, missing
	}
	return storage.NumDisabled, storage.NumInvalid, storage.NumMissing
}

func isUnraidEmptySlot(disk models.HostUnraidDisk) bool {
	rawStatus := strings.ToUpper(strings.TrimSpace(disk.RawStatus))
	status := strings.ToLower(strings.TrimSpace(disk.Status))
	if unraidstatus.IsExplicitMissingMember(rawStatus) {
		return false
	}
	if !strings.Contains(rawStatus, "DISK_NP") && status != "missing" {
		return false
	}
	return strings.TrimSpace(disk.Device) == "" &&
		strings.TrimSpace(disk.Model) == "" &&
		strings.TrimSpace(disk.Serial) == "" &&
		!unraidstatus.HasMeaningfulFilesystem(disk.Filesystem) &&
		disk.SizeBytes == 0
}

func AssessPBSDatastore(datastore models.PBSDatastore) Assessment {
	assessment := Assessment{Level: RiskHealthy}
	addReason := func(code string, severity RiskLevel, summary string) {
		assessment.Reasons = append(assessment.Reasons, Reason{
			Code:     code,
			Severity: severity,
			Summary:  summary,
		})
		if severityRank(severity) > severityRank(assessment.Level) {
			assessment.Level = severity
		}
	}

	name := strings.TrimSpace(datastore.Name)
	if name == "" {
		name = "datastore"
	}

	status := strings.ToUpper(strings.TrimSpace(datastore.Status))
	switch status {
	case "OFFLINE", "UNAVAILABLE", "ERROR", "FAILED":
		addReason("pbs_datastore_state", RiskCritical, fmt.Sprintf("PBS datastore %s is %s", name, status))
	case "DEGRADED", "WARN", "WARNING", "READ_ONLY":
		addReason("pbs_datastore_state", RiskWarning, fmt.Sprintf("PBS datastore %s is %s", name, status))
	}

	if errText := strings.TrimSpace(datastore.Error); errText != "" {
		severity := RiskWarning
		if assessment.Level == RiskCritical {
			severity = RiskCritical
		}
		addReason("pbs_datastore_error", severity, fmt.Sprintf("PBS datastore %s reports %s", name, errText))
	}

	usage := datastore.Usage
	if usage <= 0 && datastore.Total > 0 {
		usage = (float64(datastore.Used) / float64(datastore.Total)) * 100
	}
	switch {
	case usage >= 95:
		addReason("capacity_runway_low", RiskCritical, fmt.Sprintf("PBS datastore %s is %.0f%% full", name, usage))
	case usage >= 90:
		addReason("capacity_runway_low", RiskWarning, fmt.Sprintf("PBS datastore %s is %.0f%% full", name, usage))
	}

	sortReasons(&assessment)
	return assessment
}

func SummarizeAssessments(assessments ...Assessment) Assessment {
	summary := Assessment{Level: RiskHealthy}
	for _, assessment := range assessments {
		if severityRank(assessment.Level) > severityRank(summary.Level) {
			summary.Level = assessment.Level
		}
		summary.Reasons = append(summary.Reasons, assessment.Reasons...)
	}
	sortReasons(&summary)
	return summary
}

func sortReasons(assessment *Assessment) {
	sort.SliceStable(assessment.Reasons, func(i, j int) bool {
		left := assessment.Reasons[i]
		right := assessment.Reasons[j]
		if severityRank(left.Severity) != severityRank(right.Severity) {
			return severityRank(left.Severity) > severityRank(right.Severity)
		}
		return left.Code < right.Code
	})
}

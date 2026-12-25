package ai

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// TriageFlag represents a single deterministic issue detected during triage.
type TriageFlag struct {
	ResourceID   string  // e.g., "node/pve1", "qemu/100"
	ResourceName string  // e.g., "pve1", "webserver-01"
	ResourceType string  // "node", "vm", "system-container", "storage", "docker-host", "pbs", "pmg"
	Category     string  // "performance", "capacity", "backup", "health", "connectivity", "anomaly"
	Severity     string  // "critical", "warning", "watch"
	Reason       string  // Human-readable: "Memory at 92% (threshold: 80%)"
	Metric       string  // "cpu", "memory", "disk", "usage" (optional, empty if N/A)
	Value        float64 // Current value as percent (optional)
	Threshold    float64 // Threshold exceeded as percent (optional)
	// ReportID is the canonical ID a finding about this resource is filed
	// under, empty when ResourceID resolves to no runtime resource. The
	// triage tables show it so a model does not guess one.
	ReportID string
	// forecast is true for when a disk will be full, not how full it is.
	forecast bool
}

// TriageResult is the output of deterministic triage.
type TriageResult struct {
	hostFilesystems []patrolFilesystemReading
	Flags           []TriageFlag
	Summary         TriageSummary
	IsQuiet         bool                          // True when no flags AND no active findings
	Intel           seedIntelligence              // Pre-computed intelligence (anomalies, forecasts, etc.)
	GuestIntel      map[string]*GuestIntelligence // Guest reachability data
	FlaggedIDs      map[string]bool               // Set of flagged resource IDs for scoped seed building
	// unalertedStopKeys are the container exits this run was asked to judge
	// as job or service. A run that completes remembers them.
	unalertedStopKeys []string
}

// TriageSummary provides top-level infrastructure counts.
type TriageSummary struct {
	TotalHosts         int
	TotalNodes         int
	TotalGuests        int
	RunningGuests      int
	StoppedGuests      int
	UnknownGuests      int // Proxmox could not say, for example while their node is down
	TotalStoragePools  int
	TotalPhysicalDisks int
	TotalStorage       int
	TotalDocker        int
	TotalTrueNAS       int
	TotalPBS           int
	TotalPMG           int
	FlaggedCount       int
}

func (p *PatrolService) runDeterministicTriageState(
	ctx context.Context,
	snap patrolRuntimeState,
	scope *PatrolScope,
	guestIntel map[string]*GuestIntelligence,
) *TriageResult {
	_ = ctx

	scopedSet := p.buildScopedSetForRuntime(scope, snap)
	intel := p.seedPrecomputeIntelligenceState(snap, scopedSet)

	thresholds := p.GetThresholds()
	if triageThresholdsUnset(thresholds) {
		thresholds = DefaultPatrolThresholds()
	}

	var filesystems []patrolFilesystemReading
	flags := make([]TriageFlag, 0)
	analyzeHosts := p.GetConfig().AnalyzeHosts
	if analyzeHosts {
		filesystems = patrolHostFilesystemReadings(snap, scopedSet, scope)
		for _, r := range filesystems {
			if r.high() {
				flags = append(flags, TriageFlag{
					ResourceID: r.hostID, ResourceName: r.hostName, ResourceType: "agent",
					Category: "capacity", Severity: "warning", Reason: r.description(),
					Metric: "filesystem:" + r.mount, Value: r.percent, Threshold: r.threshold,
				})
			}
		}
	}
	flags = append(flags, triageThresholdChecksState(snap, scopedSet, thresholds)...)
	flags = append(flags, triageAnomalyChecks(intel)...)
	flags = append(flags, triageBackupChecks(p.withBackupHistory(patrolGuestInventoryRows(snap, scopedSet, nil)))...)
	flags = append(flags, triageDiskHealthChecksState(snap, scopedSet)...)
	flags = append(flags, triageContainerHealthChecksState(snap, scopedSet)...)
	flags = append(flags, triageContainerRestartChecksState(snap, scopedSet)...)
	unalertedStopFlags, unalertedStopKeys := p.triageUnalertedStops(snap, scopedSet)
	flags = append(flags, unalertedStopFlags...)
	flags = append(flags, triageAlertChecksState(snap, scopedSet)...)
	flags = append(flags, triageConnectivityChecksState(snap, guestIntel, scopedSet)...)
	flags = append(flags, triageRecentChanges(intel)...)
	flags = deduplicateTriageFlags(flags)
	reportTargets := patrolReportTargetResolver(snap)
	for i := range flags {
		target := reportTargets(flags[i])
		flags[i].ReportID = target.id
		if target.resourceType != "" && !target.isType(flags[i].ResourceType) {
			// An alert or trend names a resource by ID alone, so its type was
			// only guessed from how the ID is spelled.
			flags[i].ResourceType = target.resourceType
		}
	}

	flaggedIDs := make(map[string]bool, len(flags))
	for _, flag := range flags {
		if flag.ResourceID != "" {
			flaggedIDs[flag.ResourceID] = true
		}
	}

	summary := triageBuildSummaryState(snap, flaggedIDs)
	if !analyzeHosts {
		summary.TotalHosts = 0
	}

	activeFindings := 0
	if p != nil && p.findings != nil {
		activeFindings = len(p.findings.GetActive(FindingSeverityInfo))
	}

	return &TriageResult{
		Flags:           flags,
		hostFilesystems: filesystems,
		Summary:         summary,
		IsQuiet:         len(flags) == 0 && activeFindings == 0,
		Intel:           intel,
		GuestIntel:      guestIntel,
		FlaggedIDs:      flaggedIDs,

		unalertedStopKeys: unalertedStopKeys,
	}
}

const (
	patrolRepeatedRestartWarningThreshold = 3
	// patrolRestartStableMinUptimeSeconds matches alerts.dockerCrashLoopMinUptime
	// (5 minutes): a running container with clean exit/health telemetry that has
	// stayed up at least this long is not in an active restart loop, so cumulative
	// lifetime restarts (such as scheduled queue-worker recycles) are not flagged.
	patrolRestartStableMinUptimeSeconds = 5 * 60
)

func containerRestartTelemetryStable(row patrolAppContainerRow) bool {
	if !strings.EqualFold(strings.TrimSpace(row.status), "running") {
		return false
	}
	if row.exitCode != 0 {
		return false
	}
	if row.oomKilled != nil && *row.oomKilled {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(row.health), "unhealthy") {
		return false
	}
	hasUptimeTelemetry := row.startedAt != nil || row.uptimeSeconds > 0
	if !hasUptimeTelemetry {
		return false
	}
	return !row.justRestarted && row.uptimeSeconds >= patrolRestartStableMinUptimeSeconds
}

func triageContainerRestartChecksState(snap patrolRuntimeState, scopedSet map[string]bool) []TriageFlag {
	rows := patrolAppContainerRows(snap, scopedSet)
	flags := make([]TriageFlag, 0)
	for _, row := range rows {
		if row.restartCount < patrolRepeatedRestartWarningThreshold {
			continue
		}
		if containerRestartTelemetryStable(row) {
			continue
		}

		state := strings.ToLower(strings.TrimSpace(row.status))
		detail := fmt.Sprintf("Provider reported %d restarts", row.restartCount)
		if state != "" {
			detail += fmt.Sprintf("; current sampled state is %s", state)
		}
		switch {
		case state == "restarting":
			detail += "; active restart-loop state is confirmed"
		case row.oomKilled != nil && *row.oomKilled:
			detail += "; last exit was OOM-killed"
		case row.exitCode != 0:
			detail += fmt.Sprintf("; last exit code was %d", row.exitCode)
		case row.justRestarted:
			detail += fmt.Sprintf("; restarted recently (uptime %ds), repeated exits may indicate an active loop", row.uptimeSeconds)
		default:
			detail += "; repeated exits are confirmed but this snapshot alone does not prove an active loop"
		}

		flags = append(flags, TriageFlag{
			ResourceID:   row.id,
			ResourceName: triageResourceName(row.name, row.id),
			ResourceType: "app-container",
			Category:     "reliability",
			Severity:     "warning",
			Reason:       detail,
			Metric:       "restart_count",
			Value:        float64(row.restartCount),
			Threshold:    patrolRepeatedRestartWarningThreshold,
		})
	}
	return flags
}

// triageUnalertedStopCategory marks a flag for a stopped container that no
// alert covers.
const triageUnalertedStopCategory = "unalerted-stop"

// triageUnalertedStopMaxFlags bounds how many such containers one run is asked
// to judge. A host that keeps dozens of exited init containers must not turn
// every run into a review of all of them.
const triageUnalertedStopMaxFlags = 8

// triageUnalertedStoppedContainersState flags the exited containers the alert
// subsystem reads as finished jobs. No alert covers them, and a run follows
// its flags, so without one nothing in Pulse would ever look at a service
// that was stopped cleanly soon after it started. The flag asks for the one
// judgement the alert rule cannot make: a job, or a service that should be
// running. skip leaves out the exits a caller does not want judged again. The
// second result holds the key of each flagged exit.
func triageUnalertedStoppedContainersState(snap patrolRuntimeState, scopedSet map[string]bool, skip func(key string) bool) ([]TriageFlag, []string) {
	rows := patrolAppContainerRows(snap, scopedSet)
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].name < rows[j].name })
	flags := make([]TriageFlag, 0)
	keys := make([]string, 0)
	for _, row := range rows {
		if !row.finishedJob || (skip != nil && skip(row.finishedJobKey)) {
			continue
		}
		if len(flags) == triageUnalertedStopMaxFlags {
			break
		}
		flags = append(flags, TriageFlag{
			ResourceID:   row.id,
			ResourceName: triageResourceName(row.name, row.id),
			ResourceType: "app-container",
			Category:     triageUnalertedStopCategory,
			Severity:     "watch",
			Reason:       "Stopped with no alert: Pulse read its clean exit as a finished job. Decide whether it is a job or a service that should be running",
		})
		keys = append(keys, row.finishedJobKey)
	}
	return flags, keys
}

// triageUnalertedStops flags the stopped containers no alert covers for this
// run. A run over the whole estate asks about each exit once: the judgement
// costs model work, and a finished migration does not become a service by
// being looked at again. A run the operator scoped to a resource always asks,
// because they asked.
func (p *PatrolService) triageUnalertedStops(snap patrolRuntimeState, scopedSet map[string]bool) ([]TriageFlag, []string) {
	if scopedSet != nil || p == nil {
		return triageUnalertedStoppedContainersState(snap, scopedSet, nil)
	}
	return triageUnalertedStoppedContainersState(snap, nil, p.unalertedStopJudged)
}

func (p *PatrolService) unalertedStopJudged(key string) bool {
	p.unalertedStopsMu.Lock()
	defer p.unalertedStopsMu.Unlock()
	_, judged := p.unalertedStopsJudged[key]
	return judged
}

// rememberUnalertedStopsJudged records the exits a completed run was asked to
// judge, and forgets every exit the snapshot no longer holds, so the memory
// stays the size of the estate's finished containers. It lives in memory: a
// restarted Pulse asks once more.
func (p *PatrolService) rememberUnalertedStopsJudged(keys []string, snap patrolRuntimeState) {
	if p == nil {
		return
	}
	current := make(map[string]struct{})
	for _, row := range patrolAppContainerRows(snap, nil) {
		if row.finishedJobKey != "" {
			current[row.finishedJobKey] = struct{}{}
		}
	}
	p.unalertedStopsMu.Lock()
	defer p.unalertedStopsMu.Unlock()
	if p.unalertedStopsJudged == nil {
		p.unalertedStopsJudged = make(map[string]struct{})
	}
	for _, key := range keys {
		if key != "" {
			p.unalertedStopsJudged[key] = struct{}{}
		}
	}
	for key := range p.unalertedStopsJudged {
		if _, still := current[key]; !still {
			delete(p.unalertedStopsJudged, key)
		}
	}
}

func triageContainerHealthChecksState(snap patrolRuntimeState, scopedSet map[string]bool) []TriageFlag {
	rows := patrolAppContainerRows(snap, scopedSet)
	flags := make([]TriageFlag, 0)
	for _, row := range rows {
		if !strings.EqualFold(strings.TrimSpace(row.status), "running") || !triageContainerHealthFailed(row.health) {
			continue
		}

		health := strings.TrimSpace(row.health)
		flags = append(flags, TriageFlag{
			ResourceID:   row.id,
			ResourceName: triageResourceName(row.name, row.id),
			ResourceType: "app-container",
			Category:     "health",
			Severity:     "warning",
			Reason:       fmt.Sprintf("Container health check reported %s while running", health),
		})
	}
	return flags
}

func triageContainerHealthFailed(health string) bool {
	switch strings.ToLower(strings.TrimSpace(health)) {
	case "unhealthy", "failed", "failing", "error", "critical", "degraded":
		return true
	default:
		return false
	}
}

func triageThresholdChecksState(snap patrolRuntimeState, scopedSet map[string]bool, thresholds PatrolThresholds) []TriageFlag {
	flags := make([]TriageFlag, 0)
	for _, n := range patrolNodeInventoryRows(snap, scopedSet) {
		if sev, threshold := triageWarnWatchSeverity(n.cpu, thresholds.NodeCPUWarning, thresholds.NodeCPUWatch); sev != "" {
			flags = append(flags, TriageFlag{
				ResourceID:   n.id,
				ResourceName: n.name,
				ResourceType: "node",
				Category:     "performance",
				Severity:     sev,
				Reason:       fmt.Sprintf("CPU at %.0f%% (threshold: %.0f%%)", n.cpu, threshold),
				Metric:       "cpu",
				Value:        n.cpu,
				Threshold:    threshold,
			})
		}
		if sev, threshold := triageWarnWatchSeverity(n.mem, thresholds.NodeMemWarning, thresholds.NodeMemWatch); sev != "" {
			flags = append(flags, TriageFlag{
				ResourceID:   n.id,
				ResourceName: n.name,
				ResourceType: "node",
				Category:     "performance",
				Severity:     sev,
				Reason:       fmt.Sprintf("Memory at %.0f%% (threshold: %.0f%%)", n.mem, threshold),
				Metric:       "memory",
				Value:        n.mem,
				Threshold:    threshold,
			})
		}
	}

	for _, guest := range patrolGuestInventoryRows(snap, scopedSet, nil) {
		if !strings.EqualFold(guest.status, "running") {
			continue
		}
		resourceType := "system-container"
		if guest.gType == "VM" {
			resourceType = "vm"
		}
		if sev, threshold := triageWarnWatchSeverity(guest.mem, thresholds.GuestMemWarning, thresholds.GuestMemWatch); guest.memory.pressureKnown && sev != "" {
			flags = append(flags, TriageFlag{
				ResourceID:   guest.id,
				ResourceName: guest.name,
				ResourceType: resourceType,
				Category:     "performance",
				Severity:     sev,
				Reason:       fmt.Sprintf("Memory at %.0f%% (threshold: %.0f%%)", guest.mem, threshold),
				Metric:       "memory",
				Value:        guest.mem,
				Threshold:    threshold,
			})
		}
		disk, where := guest.disk, ""
		if guest.fullest > disk {
			disk = guest.fullest
			if guest.fullestWhere != "" {
				where = " on " + patrolSummaryInline(guest.fullestWhere)
			}
		}
		if sev, threshold := triageCriticalWarnWatchSeverity(disk, thresholds.GuestDiskCrit, thresholds.GuestDiskWarn, thresholds.GuestDiskWatch); sev != "" {
			flags = append(flags, TriageFlag{
				ResourceID:   guest.id,
				ResourceName: guest.name,
				ResourceType: resourceType,
				Category:     "capacity",
				Severity:     sev,
				Reason:       fmt.Sprintf("Disk at %.0f%%%s (threshold: %.0f%%)", disk, where, threshold),
				Metric:       "disk",
				Value:        disk,
				Threshold:    threshold,
			})
		}
		if guest.cpu > thresholds.NodeCPUWarning {
			flags = append(flags, TriageFlag{
				ResourceID:   guest.id,
				ResourceName: guest.name,
				ResourceType: resourceType,
				Category:     "performance",
				Severity:     "warning",
				Reason:       fmt.Sprintf("CPU at %.0f%% (threshold: %.0f%%)", guest.cpu, thresholds.NodeCPUWarning),
				Metric:       "cpu",
				Value:        guest.cpu,
				Threshold:    thresholds.NodeCPUWarning,
			})
		}
	}

	for _, storage := range patrolStoragePoolRows(snap, scopedSet) {
		if sev, threshold := triageCriticalWarnWatchSeverity(storage.usage, thresholds.StorageCritical, thresholds.StorageWarning, thresholds.StorageWatch); sev != "" {
			flags = append(flags, TriageFlag{
				ResourceID:   storage.id,
				ResourceName: storage.name,
				ResourceType: "storage",
				Category:     "capacity",
				Severity:     sev,
				Reason:       fmt.Sprintf("Usage at %.0f%% (threshold: %.0f%%)", storage.usage, threshold),
				Metric:       "usage",
				Value:        storage.usage,
				Threshold:    threshold,
			})
		}
	}

	return flags
}

func triageAnomalyChecks(intel seedIntelligence) []TriageFlag {
	flags := make([]TriageFlag, 0)

	for _, anomaly := range intel.anomalies {
		flagSeverity, ok := triageMapAnomalySeverity(anomaly)
		if !ok {
			continue
		}

		resourceName := anomaly.ResourceName
		if resourceName == "" {
			resourceName = anomaly.ResourceID
		}

		current, baselineMean := anomaly.CurrentValue, anomaly.BaselineMean
		// Both are fractions or neither is: an idle guest's half a percent
		// beside a high reading is a percentage already.
		if baselineMean <= 1 && current <= 1 {
			current = triageNormalizePercent(current, anomaly.Metric)
			baselineMean = triageNormalizePercent(baselineMean, anomaly.Metric)
		}

		flags = append(flags, TriageFlag{
			ResourceID:   anomaly.ResourceID,
			ResourceName: resourceName,
			ResourceType: triageResourceType(anomaly.ResourceType, anomaly.ResourceID),
			Category:     "anomaly",
			Severity:     flagSeverity,
			Reason: fmt.Sprintf("%s at %.0f%% vs baseline %s (z-score %.1f)",
				triageMetricLabel(anomaly.Metric), current, triageBaselinePercent(baselineMean), anomaly.ZScore),
			Metric:    anomaly.Metric,
			Value:     current,
			Threshold: baselineMean,
		})
	}

	for _, f := range intel.forecasts {
		if f.daysToFull > 30 || f.daysToFull <= 0 {
			continue
		}

		severity := "watch"
		if f.daysToFull <= 7 {
			severity = "warning"
		}

		flags = append(flags, TriageFlag{
			ResourceID:   f.resourceID,
			ResourceName: f.name,
			ResourceType: triageResourceType("", f.resourceID),
			Category:     "capacity",
			Severity:     severity,
			Reason: fmt.Sprintf("%s will be full in %d days (%+.1f%%/day)",
				triageMetricLabel(f.metric), f.daysToFull, f.dailyChange),
			Metric:   f.metric,
			Value:    triageNormalizePercent(f.current, f.metric),
			forecast: true,
		})
	}

	return flags
}

func triageBackupChecks(guests []patrolGuestInventoryRow) []TriageFlag {
	flags := make([]TriageFlag, 0)
	now := time.Now()
	for _, guest := range guests {
		if guest.backupsUnseen || guest.backupsExcluded || !strings.EqualFold(guest.status, "running") {
			continue
		}
		resourceType := "system-container"
		if guest.gType == "VM" {
			resourceType = "vm"
		}
		flags = append(flags, triageBackupFlag(guest.id, guest.name, resourceType, guest.lastBackup, guest.backupMaxAge, now)...)
	}

	return flags
}

func triageDiskHealthChecksState(snap patrolRuntimeState, scopedSet map[string]bool) []TriageFlag {
	flags := make([]TriageFlag, 0)

	for _, disk := range patrolPhysicalDiskRows(snap, scopedSet) {
		flags = append(flags, triagePhysicalDiskFlags(disk.id, disk.name, disk.health, disk.wearout, disk.temperature.Collected, disk.temperatureLimits)...)
	}

	return flags
}

// triagePhysicalDiskFlags judges heat by the alert disk temperature policy: a
// warning from the alert trigger, the reading the disk's temperature alert and
// its Running Hot verdict start at.
func triagePhysicalDiskFlags(resourceID, resourceName, health string, wearout, temperature int, temperatureLimits diskTemperatureLimits) []TriageFlag {
	flags := make([]TriageFlag, 0, 3)
	if health != "" && !strings.EqualFold(health, "PASSED") && !strings.EqualFold(health, "UNKNOWN") && !strings.EqualFold(health, "OK") {
		flags = append(flags, TriageFlag{
			ResourceID:   resourceID,
			ResourceName: resourceName,
			ResourceType: "physical_disk",
			Category:     "health",
			Severity:     "critical",
			Reason:       fmt.Sprintf("Disk health reported %s", health),
			Metric:       "disk",
		})
	}
	if wearout >= 0 && wearout < 20 {
		flags = append(flags, TriageFlag{
			ResourceID:   resourceID,
			ResourceName: resourceName,
			ResourceType: "physical_disk",
			Category:     "health",
			Severity:     "warning",
			Reason:       fmt.Sprintf("SSD wearout at %d%% remaining", wearout),
			Metric:       "disk",
			Value:        float64(wearout),
			Threshold:    20,
		})
	}
	if temperatureLimits.hot(temperature) {
		flags = append(flags, TriageFlag{
			ResourceID:   resourceID,
			ResourceName: resourceName,
			ResourceType: "physical_disk",
			Category:     "health",
			Severity:     "warning",
			Reason:       fmt.Sprintf("Disk temperature %d°C (alert threshold: %.0f°C)", temperature, temperatureLimits.trigger),
			Metric:       "disk",
			Value:        float64(temperature),
			Threshold:    temperatureLimits.trigger,
		})
	}
	return flags
}

func triageAlertChecksState(snap patrolRuntimeState, scopedSet map[string]bool) []TriageFlag {
	alerts := patrolActiveAlertsInScope(snap, scopedSet)
	flags := make([]TriageFlag, 0, len(alerts))

	for _, alert := range alerts {
		if isRoutineImageUpdateAlert(alert.Type) {
			continue
		}
		severity := "watch"
		switch strings.ToLower(strings.TrimSpace(alert.Level)) {
		case "critical":
			severity = "critical"
		case "warning":
			severity = "warning"
		}

		reason := strings.TrimSpace(alert.Message)
		if reason == "" {
			reason = fmt.Sprintf("%s alert (%s)", alert.Type, alert.Level)
		}

		resourceName := alert.ResourceName
		if resourceName == "" {
			resourceName = alert.ResourceID
		}

		flags = append(flags, TriageFlag{
			ResourceID:   alert.ResourceID,
			ResourceName: resourceName,
			ResourceType: triageRuntimeResourceType(snap, "", alert.ResourceID),
			Category:     triageAlertCategory(alert.Type),
			Severity:     severity,
			Reason:       reason,
			Metric:       triageAlertMetric(alert.Type),
			Value:        alert.Value,
			Threshold:    alert.Threshold,
		})
	}

	return flags
}

// IsRoutineImageUpdateAlert reports whether an alert type only says that a
// container image update is waiting.
func IsRoutineImageUpdateAlert(alertType string) bool {
	return isRoutineImageUpdateAlert(alertType)
}

// isRoutineImageUpdateAlert identifies pending container image-update
// advisories. These are routine maintenance notifications rather than
// operational health faults and must not be promoted into Patrol's
// Flagged Resources table as "Health Risk" warnings.
func isRoutineImageUpdateAlert(alertType string) bool {
	switch strings.ToLower(strings.TrimSpace(alertType)) {
	case "docker-container-update", "imageupdateavail":
		return true
	default:
		return false
	}
}

func triageConnectivityChecksState(snap patrolRuntimeState, guestIntel map[string]*GuestIntelligence, scopedSet map[string]bool) []TriageFlag {
	flags := make([]TriageFlag, 0)

	for _, entry := range patrolConnectionHealthEntries(snap, scopedSet) {
		if entry.healthy {
			continue
		}
		flags = append(flags, TriageFlag{
			ResourceID:   entry.resourceID,
			ResourceName: triageResourceName(entry.resourceID, entry.resourceID),
			ResourceType: triageRuntimeResourceType(snap, "", entry.resourceID),
			Category:     "connectivity",
			Severity:     "critical",
			Reason:       "Instance disconnected",
		})
	}

	for guestID, intel := range guestIntel {
		if intel == nil || intel.Reachable == nil || *intel.Reachable || !seedIsInScope(scopedSet, guestID) {
			continue
		}

		flags = append(flags, TriageFlag{
			ResourceID:   guestID,
			ResourceName: triageResourceName(intel.Name, guestID),
			ResourceType: triageGuestResourceType(intel.GuestType, guestID),
			Category:     "connectivity",
			Severity:     "warning",
			Reason:       "Guest unreachable (ping failed)",
		})
	}

	return flags
}

func triageRecentChanges(intel seedIntelligence) []TriageFlag {
	flags := make([]TriageFlag, 0, len(intel.predictions))

	for _, pred := range intel.predictions {
		reason := fmt.Sprintf("%s predicted in %.1f days (confidence: %.0f%%)",
			strings.ReplaceAll(string(pred.EventType), "_", " "), pred.DaysUntil, pred.Confidence*100)
		if pred.Basis != "" {
			reason = reason + ": " + pred.Basis
		}

		flags = append(flags, TriageFlag{
			ResourceID:   pred.ResourceID,
			ResourceName: triageResourceName("", pred.ResourceID),
			ResourceType: triageResourceType("", pred.ResourceID),
			Category:     "health",
			Severity:     "watch",
			Reason:       reason,
		})
	}

	return flags
}

func deduplicateTriageFlags(flags []TriageFlag) []TriageFlag {
	if len(flags) <= 1 {
		return flags
	}

	result := make([]TriageFlag, 0, len(flags))
	indexByKey := make(map[string]int, len(flags))

	for _, flag := range flags {
		key := triageDedupKey(flag)
		if idx, ok := indexByKey[key]; ok {
			kept, other := result[idx], flag
			if triageSeverityRank(flag.Severity) > triageSeverityRank(kept.Severity) {
				kept, other = flag, kept
			}
			if kept.forecast != other.forecast {
				// How full it is and when it will be full are both worth telling.
				kept.Reason += "; " + other.Reason
				kept.forecast = false
			}
			result[idx] = kept
			continue
		}

		indexByKey[key] = len(result)
		result = append(result, flag)
	}

	return result
}

func formatTriageOverviewSection(triage *TriageResult) string {
	if triage == nil {
		return "# Deterministic Triage Results\nNo triage data available.\n"
	}

	scanned := triage.Summary.TotalHosts + triage.Summary.TotalNodes + triage.Summary.TotalGuests + triage.Summary.TotalStorage +
		triage.Summary.TotalDocker + triage.Summary.TotalTrueNAS + triage.Summary.TotalPBS + triage.Summary.TotalPMG

	return fmt.Sprintf(
		"# Deterministic Triage Results\nScanned %d %s: %d %s, %d nodes, %d guests, %d storage resources (%d pools, %d physical disks), %d docker hosts, %d TrueNAS systems, %d PBS, %d PMG.\n\n",
		scanned, seedCountLabel(scanned, "resource", "resources"),
		triage.Summary.TotalHosts, seedCountLabel(triage.Summary.TotalHosts, "host", "hosts"),
		triage.Summary.TotalNodes,
		triage.Summary.TotalGuests,
		triage.Summary.TotalStorage,
		triage.Summary.TotalStoragePools,
		triage.Summary.TotalPhysicalDisks,
		triage.Summary.TotalDocker,
		triage.Summary.TotalTrueNAS,
		triage.Summary.TotalPBS,
		triage.Summary.TotalPMG,
	)
}

func formatTriageFlagsSection(triage *TriageResult) string {
	flags := sortedTriageFlags(triage)
	if len(flags) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("## Flagged Resources (%d)\n", len(flags)))
	sb.WriteString("| Resource | Resource ID | Type | Flag | Severity | Detail |\n")
	sb.WriteString("|----------|-------------|------|------|----------|--------|\n")
	for _, flag := range flags {
		resource := triageResourceName(flag.ResourceName, flag.ResourceID)
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s | %s |\n",
			triageTableEscape(resource),
			triageTableEscape(patrolSeedID(flag.ReportID)),
			triageTableEscape(flag.ResourceType),
			triageTableEscape(triageFlagLabel(flag)),
			triageTableEscape(flag.Severity),
			triageTableEscape(flag.Reason),
		))
	}
	sb.WriteString("\n")
	return sb.String()
}

func formatTriageFlagsSummary(triage *TriageResult) string {
	flags := sortedTriageFlags(triage)
	if len(flags) == 0 {
		return ""
	}

	critical := 0
	warning := 0
	watch := 0
	entries := make([]string, 0, triageMinInt(len(flags), 8))
	for i, flag := range flags {
		switch strings.ToLower(flag.Severity) {
		case "critical":
			critical++
		case "warning":
			warning++
		case "watch":
			watch++
		}
		if i < 8 {
			resource := triageResourceName(flag.ResourceName, flag.ResourceID)
			if flag.ReportID != "" {
				resource += " [" + flag.ReportID + "]"
			}
			entries = append(entries, seedf("%s (%s, %s)", resource, triageFlagLabel(flag), flag.Severity))
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("## Flagged Resources (%d)\n", len(flags)))
	sb.WriteString(fmt.Sprintf("Severity mix: critical=%d, warning=%d, watch=%d.\n", critical, warning, watch))
	sb.WriteString("Prioritize: ")
	sb.WriteString(strings.Join(entries, "; "))
	if len(flags) > len(entries) {
		sb.WriteString(fmt.Sprintf("; +%d more flagged resources", len(flags)-len(entries)))
	}
	sb.WriteString(".\n\n")
	return sb.String()
}

func formatTriageHealthySummarySection(triage *TriageResult) string {
	if triage == nil {
		return ""
	}

	healthyGuests := triage.Summary.TotalGuests - triageUniqueFlaggedByTypes(triage.Flags, "vm", "system-container")
	if healthyGuests < 0 {
		healthyGuests = 0
	}
	healthyNodes := triage.Summary.TotalNodes - triageUniqueFlaggedByType(triage.Flags, "node")
	if healthyNodes < 0 {
		healthyNodes = 0
	}
	healthyStorage := triage.Summary.TotalStorage - triageUniqueFlaggedByTypes(triage.Flags, "storage", "physical_disk")
	if healthyStorage < 0 {
		healthyStorage = 0
	}

	healthyDocker := triage.Summary.TotalDocker - triageUniqueFlaggedByType(triage.Flags, "docker-host")
	if healthyDocker < 0 {
		healthyDocker = 0
	}
	healthyTrueNAS := triage.Summary.TotalTrueNAS - triageUniqueFlaggedByType(triage.Flags, "truenas")
	if healthyTrueNAS < 0 {
		healthyTrueNAS = 0
	}
	healthyPBS := triage.Summary.TotalPBS - triageUniqueFlaggedByType(triage.Flags, "pbs")
	if healthyPBS < 0 {
		healthyPBS = 0
	}
	healthyPMG := triage.Summary.TotalPMG - triageUniqueFlaggedByType(triage.Flags, "pmg")
	if healthyPMG < 0 {
		healthyPMG = 0
	}

	healthyHosts := max(0, triage.Summary.TotalHosts-triageUniqueFlaggedByType(triage.Flags, "agent"))
	totalHealthy := healthyHosts + healthyNodes + healthyGuests + healthyStorage + healthyDocker + healthyTrueNAS + healthyPBS + healthyPMG

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("## Resources without triage flags (%d)\n", totalHealthy))
	sb.WriteString("No flag is not proof of health; missing or uncertain readings remain unknown.\n")
	sb.WriteString(fmt.Sprintf("Hosts: %d unflagged\n", healthyHosts))
	sb.WriteString(fmt.Sprintf("Nodes: %d unflagged\n", healthyNodes))
	sb.WriteString(fmt.Sprintf("Guests: %d running, %d stopped", triage.Summary.RunningGuests, triage.Summary.StoppedGuests))
	if triage.Summary.UnknownGuests > 0 {
		sb.WriteString(fmt.Sprintf(", %d unknown (Pulse can't tell whether they run)", triage.Summary.UnknownGuests))
	}
	sb.WriteString(fmt.Sprintf("; %d unflagged\n", healthyGuests))
	sb.WriteString(fmt.Sprintf("Storage: %d unflagged (all storage: %d pools, %d physical disks)\n",
		healthyStorage,
		triage.Summary.TotalStoragePools,
		triage.Summary.TotalPhysicalDisks))
	sb.WriteString(fmt.Sprintf("Docker: %d hosts unflagged\n", healthyDocker))
	sb.WriteString(fmt.Sprintf("TrueNAS: %d systems unflagged\n", healthyTrueNAS))
	sb.WriteString(fmt.Sprintf("PBS: %d instances unflagged\n", healthyPBS))
	sb.WriteString(fmt.Sprintf("PMG: %d instances unflagged\n", healthyPMG))
	return sb.String()
}

func triageMinInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func sortedTriageFlags(triage *TriageResult) []TriageFlag {
	if triage == nil || len(triage.Flags) == 0 {
		return nil
	}

	flags := append([]TriageFlag(nil), triage.Flags...)
	sort.Slice(flags, func(i, j int) bool {
		ri := triageSeverityRank(flags[i].Severity)
		rj := triageSeverityRank(flags[j].Severity)
		if ri != rj {
			return ri > rj
		}
		if flags[i].ResourceType != flags[j].ResourceType {
			return flags[i].ResourceType < flags[j].ResourceType
		}
		return flags[i].ResourceName < flags[j].ResourceName
	})
	return flags
}

func triageBuildSummaryState(snap patrolRuntimeState, flaggedIDs map[string]bool) TriageSummary {
	counts := patrolRuntimeCountResources(snap)
	storagePools := patrolStoragePoolRows(snap, nil)
	physicalDisks := patrolPhysicalDiskRows(snap, nil)
	guests := patrolGuestInventoryRows(snap, nil, nil)

	summary := TriageSummary{
		TotalHosts:         counts.hosts,
		TotalNodes:         len(patrolNodeInventoryRows(snap, nil)),
		TotalStoragePools:  len(storagePools),
		TotalPhysicalDisks: len(physicalDisks),
		TotalStorage:       len(storagePools) + len(physicalDisks),
		TotalDocker:        counts.docker,
		TotalTrueNAS:       counts.truenas,
		TotalPBS:           counts.pbs,
		TotalPMG:           counts.pmg,
		FlaggedCount:       len(flaggedIDs),
	}

	for _, guest := range guests {
		summary.TotalGuests++
		switch strings.ToLower(guest.status) {
		case "running":
			summary.RunningGuests++
		case "", "unknown":
			summary.UnknownGuests++
		default:
			summary.StoppedGuests++
		}
	}

	return summary
}

// patrolBackupMaxAge is how old a guest's backup may be in a Patrol run when the
// guest has no backup age limit of its own.
const patrolBackupMaxAge = 48 * time.Hour

func triageBackupFlag(resourceID, resourceName, resourceType string, lastBackup time.Time, maxAge time.Duration, now time.Time) []TriageFlag {
	if lastBackup.IsZero() {
		return []TriageFlag{{
			ResourceID:   resourceID,
			ResourceName: resourceName,
			ResourceType: resourceType,
			Category:     "backup",
			Severity:     "warning",
			Reason:       "Never backed up",
		}}
	}

	if maxAge <= 0 {
		maxAge = patrolBackupMaxAge
	}
	age := now.Sub(lastBackup)
	if age <= maxAge {
		return nil
	}

	hours := int(math.Round(age.Hours()))
	return []TriageFlag{{
		ResourceID:   resourceID,
		ResourceName: resourceName,
		ResourceType: resourceType,
		Category:     "backup",
		Severity:     "warning",
		Reason:       fmt.Sprintf("Last backup %dh ago (threshold: %dh)", hours, int(maxAge.Hours())),
		Value:        age.Hours(),
		Threshold:    maxAge.Hours(),
	}}
}

func triageMapAnomalySeverity(anomaly baseline.AnomalyReport) (string, bool) {
	switch anomaly.Severity {
	case baseline.AnomalyCritical, baseline.AnomalyHigh:
		return "warning", true
	case baseline.AnomalyMedium:
		return "watch", true
	default:
		if math.Abs(anomaly.ZScore) >= 2.5 {
			return "watch", true
		}
		return "", false
	}
}

// triageAlertCategory reads the alert's type, not merely the word "disk" in it:
// a failing, worn or hot disk is a health problem, and neither that nor disk
// throughput says anything about how full it is.
func triageAlertCategory(alertType string) string {
	typ := strings.ToLower(strings.TrimSpace(alertType))
	switch {
	case triageAlertReportsCondition(typ):
		return "health"
	case strings.Contains(typ, "backup"):
		return "backup"
	case strings.Contains(typ, "health"), strings.Contains(typ, "wearout"), strings.Contains(typ, "temp"),
		strings.Contains(typ, "topology"), strings.Contains(typ, "oom"):
		return "health"
	case strings.Contains(typ, "cpu"), strings.Contains(typ, "memory"),
		strings.Contains(typ, "diskread"), strings.Contains(typ, "diskwrite"):
		return "performance"
	case typ == "usage", strings.Contains(typ, "disk"), strings.Contains(typ, "storage"):
		return "capacity"
	default:
		return "health"
	}
}

// triageAlertReportsCondition is true for alert types that name storage but
// report its condition, such as a failed backup server job or a worn disk.
// Read as capacity, they reached the model as "High Disk Usage".
func triageAlertReportsCondition(typ string) bool {
	switch typ {
	case "storage-incident", "backup-storage-incident", "storage-topology", "disk-health", "disk-wearout", "disktemperature":
		return true
	default:
		return false
	}
}

func triageAlertMetric(alertType string) string {
	typ := strings.ToLower(strings.TrimSpace(alertType))
	switch triageAlertCategory(typ) {
	case "performance":
		switch {
		case strings.Contains(typ, "cpu"):
			return "cpu"
		case strings.Contains(typ, "memory"):
			return "memory"
		default:
			return "diskio"
		}
	case "capacity":
		if strings.Contains(typ, "disk") {
			return "disk"
		}
		return "usage"
	default:
		return ""
	}
}

func triageWarnWatchSeverity(value, warningThreshold, watchThreshold float64) (string, float64) {
	if value > warningThreshold {
		return "warning", warningThreshold
	}
	if value > watchThreshold {
		return "watch", watchThreshold
	}
	return "", 0
}

func triageCriticalWarnWatchSeverity(value, criticalThreshold, warningThreshold, watchThreshold float64) (string, float64) {
	if value > criticalThreshold {
		return "critical", criticalThreshold
	}
	if value > warningThreshold {
		return "warning", warningThreshold
	}
	if value > watchThreshold {
		return "watch", watchThreshold
	}
	return "", 0
}

func triageDedupKey(flag TriageFlag) string {
	id := flag.ResourceID
	if id == "" {
		id = flag.ResourceName
	}
	return id + "|" + flag.Category + "|" + flag.Metric
}

func triageSeverityRank(severity string) int {
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case "critical":
		return 3
	case "warning":
		return 2
	case "watch":
		return 1
	default:
		return 0
	}
}

// triageBaselinePercent keeps a decimal for an idle resource, whose baseline
// would otherwise read as 0%.
func triageBaselinePercent(mean float64) string {
	if mean < 1 {
		return fmt.Sprintf("%.1f%%", mean)
	}
	return fmt.Sprintf("%.0f%%", mean)
}

func triageNormalizePercent(value float64, metric string) float64 {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "cpu", "memory", "disk", "usage":
		if value <= 1.0 {
			return value * 100
		}
	}
	return value
}

func triageMetricLabel(metric string) string {
	switch strings.ToLower(strings.TrimSpace(metric)) {
	case "cpu":
		return "CPU"
	case "memory":
		return "Memory"
	case "disk":
		return "Disk"
	case "usage":
		return "Usage"
	default:
		if metric == "" {
			return "Metric"
		}
		return strings.ToUpper(metric)
	}
}

func triageResourceType(knownType, resourceID string) string {
	if normalized := triageCanonicalResourceType(knownType); normalized != "" {
		return normalized
	}
	return triageConnectionResourceType(resourceID)
}

func triageRuntimeResourceType(snap patrolRuntimeState, knownType, resourceID string) string {
	if normalized := triageCanonicalResourceType(knownType); normalized != "" {
		return normalized
	}

	normalizedID := strings.ToLower(strings.TrimSpace(resourceID))
	if normalizedID == "" {
		return triageConnectionResourceType(resourceID)
	}

	for _, host := range patrolHostAlertRows(snap) {
		if strings.EqualFold(strings.TrimSpace(host.id), normalizedID) ||
			strings.EqualFold(strings.TrimSpace(host.hostname), normalizedID) {
			return patrolHostResourceType(host.platform)
		}
	}

	if resourceType := patrolResourceTypesByID(snap)[canonicalPatrolScopeToken(resourceID)]; resourceType != "" {
		return resourceType
	}

	return triageConnectionResourceType(resourceID)
}

// patrolResourceTypesByID takes each type from the resource that owns the ID.
// Unified IDs such as "vm-<hash>" do not have the shapes
// triageConnectionResourceType guesses from.
func patrolResourceTypesByID(snap patrolRuntimeState) map[string]string {
	types := map[string]string{}
	patrolVisitRuntimeResources(snap, func(record patrolRuntimeResourceRecord) bool {
		resourceType := canonicalizeAICompatibilityResourceType(record.resourceType)
		for _, id := range record.ids {
			if token := canonicalPatrolScopeToken(id); token != "" && resourceType != "" && types[token] == "" {
				types[token] = resourceType
			}
		}
		return true
	})
	return types
}

func triageGuestResourceType(knownType, resourceID string) string {
	canonicalType := triageCanonicalResourceType(knownType)
	switch canonicalType {
	case "vm", "system-container":
		return canonicalType
	}

	derivedType := triageConnectionResourceType(resourceID)
	switch derivedType {
	case "vm", "system-container":
		return derivedType
	default:
		return "vm"
	}
}

func triageCanonicalResourceType(resourceType string) string {
	switch normalized := canonicalizeAICompatibilityResourceType(resourceType); normalized {
	case "vm", "system-container", "app-container", "node", "storage", "docker-host", "pbs", "pmg", "agent", "physical_disk":
		return normalized
	default:
		return ""
	}
}

func triageConnectionResourceType(resourceID string) string {
	id := strings.ToLower(strings.TrimSpace(resourceID))
	switch {
	case strings.HasPrefix(id, "vm:"), strings.HasPrefix(id, "vm/"), strings.Contains(id, "qemu/"):
		return "vm"
	case strings.HasPrefix(id, "system-container:"), strings.HasPrefix(id, "system-container/"), strings.HasPrefix(id, "oci-container:"), strings.HasPrefix(id, "oci-container/"), strings.Contains(id, "lxc/"):
		return "system-container"
	case strings.HasPrefix(id, "node/"), strings.HasPrefix(id, "node:"), strings.HasPrefix(id, "pve"), strings.Contains(id, "/node/"):
		return "node"
	case strings.HasPrefix(id, "storage/"), strings.Contains(id, "storage"):
		return "storage"
	case strings.HasPrefix(id, "docker-host:"), strings.HasPrefix(id, "docker-host/"), strings.HasPrefix(id, "app-container:"), strings.HasPrefix(id, "app-container/"), strings.HasPrefix(id, "docker-"), strings.Contains(id, "docker"):
		return "docker-host"
	case strings.HasPrefix(id, "truenas-"), strings.HasPrefix(id, "truenas:"), strings.HasPrefix(id, "truenas/"), strings.Contains(id, "truenas"):
		return "agent"
	case strings.HasPrefix(id, "pbs-"), strings.HasPrefix(id, "pbs/"), strings.Contains(id, "pbs"):
		return "pbs"
	case strings.HasPrefix(id, "pmg-"), strings.HasPrefix(id, "pmg/"), strings.Contains(id, "pmg"):
		return "pmg"
	default:
		return "node"
	}
}

func triageResourceName(primary, fallback string) string {
	if strings.TrimSpace(primary) != "" {
		return primary
	}
	id := strings.TrimSpace(fallback)
	switch {
	case strings.HasPrefix(id, "node/"):
		return strings.TrimPrefix(id, "node/")
	case strings.HasPrefix(id, "pbs-"):
		return strings.TrimPrefix(id, "pbs-")
	case strings.HasPrefix(id, "pmg-"):
		return strings.TrimPrefix(id, "pmg-")
	case strings.HasPrefix(id, "docker-"):
		return strings.TrimPrefix(id, "docker-")
	case strings.HasPrefix(id, "agent-"):
		return strings.TrimPrefix(id, "agent-")
	default:
		return id
	}
}

func triageThresholdsUnset(thresholds PatrolThresholds) bool {
	return thresholds == (PatrolThresholds{})
}

func triageFlagLabel(flag TriageFlag) string {
	switch {
	case flag.Category == "capacity" && strings.HasPrefix(flag.Metric, "filesystem:"):
		return "High filesystem usage"
	case flag.Category == "performance" && flag.Metric == "cpu":
		return "High CPU"
	case flag.Category == "performance" && flag.Metric == "memory":
		return "High Memory"
	case flag.Category == "performance" && flag.Metric == "diskio":
		return "High Disk I/O"
	case flag.Category == "capacity" && (flag.Metric == "disk" || flag.Metric == "usage"):
		return "High Disk Usage"
	case flag.Category == "backup":
		return "Backup Risk"
	case flag.Category == "connectivity":
		return "Connectivity"
	case flag.Category == "anomaly":
		return "Baseline Anomaly"
	case flag.Category == "health":
		return "Health Risk"
	case flag.Category == triageUnalertedStopCategory:
		return "Stopped, No Alert"
	default:
		return "Issue"
	}
}

func triageTableEscape(v string) string {
	v = strings.ReplaceAll(v, "|", "\\|")
	return strings.TrimSpace(seedText(v))
}

func triageUniqueFlaggedByType(flags []TriageFlag, resourceType string) int {
	unique := make(map[string]bool)
	for _, flag := range flags {
		if flag.ResourceType != resourceType {
			continue
		}
		id := flag.ResourceID
		if id == "" {
			id = flag.ResourceName
		}
		if id != "" {
			unique[id] = true
		}
	}
	return len(unique)
}

func triageUniqueFlaggedByTypes(flags []TriageFlag, resourceTypes ...string) int {
	allowed := make(map[string]bool, len(resourceTypes))
	for _, rt := range resourceTypes {
		allowed[rt] = true
	}
	unique := make(map[string]bool)
	for _, flag := range flags {
		if !allowed[flag.ResourceType] {
			continue
		}
		id := flag.ResourceID
		if id == "" {
			id = flag.ResourceName
		}
		if id != "" {
			unique[id] = true
		}
	}
	return len(unique)
}

// patrolReportTarget is the resource a finding about a triage flag is filed
// under. One ID can carry several types: a Docker host is also an agent.
type patrolReportTarget struct {
	id, resourceType string
	otherTypes       []string
}

func (t patrolReportTarget) isType(resourceType string) bool {
	return t.resourceType == resourceType || slices.Contains(t.otherTypes, resourceType)
}

// patrolReportTargetResolver maps a triage resource reference to the resource
// a finding about it is filed under: a runtime record when the reference is one
// of its IDs, else the alert resolver's owner when that is a runtime record. It
// indexes the inventory once per triage.
func patrolReportTargetResolver(snap patrolRuntimeState) func(TriageFlag) patrolReportTarget {
	canonical := map[string]patrolReportTarget{}
	patrolVisitRuntimeResources(snap, func(record patrolRuntimeResourceRecord) bool {
		first := ""
		for _, id := range record.ids {
			if id = strings.TrimSpace(id); id != "" {
				first = id
				break
			}
		}
		if first == "" {
			return true
		}
		resourceType := triageCanonicalResourceType(record.resourceType)
		for _, id := range record.ids {
			token := canonicalPatrolScopeToken(id)
			if token == "" {
				continue
			}
			target, taken := canonical[token]
			switch {
			case !taken:
				target = patrolReportTarget{id: first, resourceType: resourceType}
			case target.id == first && resourceType != "" && !target.isType(resourceType):
				target.otherTypes = append(target.otherTypes, resourceType)
			}
			canonical[token] = target
		}
		return true
	})
	var resolver unifiedresources.AlertResourceReferenceResolver
	return func(flag TriageFlag) patrolReportTarget {
		ref := flag.ResourceID
		if target, ok := canonical[canonicalPatrolScopeToken(ref)]; ok {
			return target
		}
		if strings.TrimSpace(ref) == "" {
			return patrolReportTarget{}
		}
		if resolver == nil {
			resolver = patrolAlertReferenceResolver(snap)
		}
		binding, _ := resolver.ResolveAlertResourceReference(ref)
		if flag.Category == "health" {
			if diskID := patrolAlertPhysicalDiskID(snap, ref, binding); diskID != "" {
				return canonical[canonicalPatrolScopeToken(diskID)]
			}
		}
		if binding.ResourceID == "" {
			return patrolReportTarget{}
		}
		return canonical[canonicalPatrolScopeToken(binding.ResourceID)]
	}
}

// patrolAlertPhysicalDiskID finds the disk a disk health alert is about. The
// alert names it by machine and device path, which the shared resolver binds to
// the machine at most because a path is not durable. Within one snapshot it is
// exact, and the disk is what the finding belongs to.
func patrolAlertPhysicalDiskID(snap patrolRuntimeState, ref string, owner unifiedresources.AlertResourceReference) string {
	if snap.unifiedResourceProvider == nil || !strings.Contains(ref, "disk:") {
		return ""
	}
	found := ""
	for _, r := range snap.unifiedResourceProvider.GetByType(unifiedresources.ResourceTypePhysicalDisk) {
		disk := r.PhysicalDisk
		if disk == nil {
			continue
		}
		matches := r.Proxmox != nil && ref == unifiedresources.ProxmoxPhysicalDiskAlertResourceID(r.Proxmox.Instance, r.Proxmox.NodeName, disk.DevPath)
		if !matches && owner.ResourceID != "" && r.ParentID != nil && *r.ParentID == owner.ResourceID {
			reported := models.HostDiskSMART{Device: disk.DevPath, Serial: disk.Serial, WWN: disk.WWN, Model: disk.Model}
			matches = slices.ContainsFunc(owner.SourceTargets, func(target unifiedresources.SourceTarget) bool {
				return strings.EqualFold(ref, alerts.HostSMARTDiskResourceID(target.SourceID, reported))
			})
		}
		if !matches {
			continue
		}
		if found != "" && found != r.ID {
			return ""
		}
		found = r.ID
	}
	return found
}

// patrolSeedID is the Resource ID cell of a seed table.
func patrolSeedID(id string) string {
	if id = strings.TrimSpace(id); id != "" {
		return id
	}
	return "—"
}

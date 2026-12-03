package ai

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// A sampled filesystem can need attention before the alert engine has seen
// enough consecutive samples to open an incident. Keep that distinction
// through the model briefing and the completed run record.
type patrolFilesystemReading struct {
	hostID, hostName, mount string
	percent, threshold      float64
	free                    int64
	activeAlert             bool
}

func (r patrolFilesystemReading) high() bool {
	return r.threshold > 0 && r.percent >= r.threshold
}

func (r patrolFilesystemReading) description() string {
	percent := strings.TrimSuffix(strconv.FormatFloat(r.percent, 'f', 1, 64), ".0")
	return fmt.Sprintf("%s on %s is %s%% full", patrolSummaryInline(r.mount), patrolSummaryInline(r.hostName), percent)
}

type hostFilesystemThresholdProvider interface {
	GetHostFilesystemPolicy(host models.Host, disk models.Disk) (string, float64)
}

func patrolHostFilesystemReadings(snap patrolRuntimeState, scopedSet map[string]bool, scope *PatrolScope) []patrolFilesystemReading {
	if snap.readState == nil {
		return nil
	}
	var policy hostFilesystemThresholdProvider = &AlertThresholdAdapter{}
	if configured, ok := snap.thresholdProvider.(hostFilesystemThresholdProvider); ok {
		policy = configured
	}
	activeDisks := make(map[string]bool)
	for _, alert := range snap.ActiveAlerts {
		if alert.Type == "disk" {
			activeDisks[alert.ResourceID] = true
		}
	}
	var readings []patrolFilesystemReading
	for _, host := range snap.readState.Hosts() {
		// A correlated host can provide context for another resource. Its
		// mounts do not decide a check requested for that other resource.
		if !seedIsInScope(scopedSet, host.ID()) || (scope != nil && len(scope.ResourceIDs) > 0 && !slices.Contains(scope.ResourceIDs, host.ID())) {
			continue
		}
		disks, _, current := host.CurrentAgentDisks()
		if !current {
			continue
		}
		owner := models.Host{
			ID: host.AgentID(), LinkedNodeID: host.LinkedNodeID(),
			LinkedVMID: host.LinkedVMID(), LinkedContainerID: host.LinkedContainerID(),
		}
		for _, d := range disks {
			mount := strings.TrimSpace(d.Mountpoint)
			if mount == "" {
				mount = strings.TrimSpace(d.Device)
			}
			if mount == "" {
				continue
			}
			if scope != nil && scope.AlertContext != nil && scope.AlertContext.Mountpoint != "" && scope.AlertContext.Mountpoint != mount {
				continue
			}
			disk := models.Disk{Mountpoint: d.Mountpoint, Device: d.Device, Used: d.Used, Total: d.Total, Free: d.Free, Usage: d.Usage}
			percent, ok := unifiedresources.DiskUsagePercent(disk)
			if !ok {
				continue
			}
			id, threshold := policy.GetHostFilesystemPolicy(owner, disk)
			readings = append(readings, patrolFilesystemReading{
				hostID: host.ID(), hostName: triageResourceName(host.Name(), host.ID()),
				mount: mount, percent: percent, free: d.Free,
				threshold: threshold, activeAlert: activeDisks[id],
			})
		}
	}
	sort.Slice(readings, func(i, j int) bool {
		a, b := readings[i], readings[j]
		if a.high() != b.high() {
			return a.high()
		}
		if a.percent != b.percent {
			return a.percent > b.percent
		}
		if a.hostID != b.hostID {
			return a.hostID < b.hostID
		}
		return a.mount < b.mount
	})
	return readings
}

func patrolFilesystemSeed(readings []patrolFilesystemReading) string {
	if len(readings) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Current host filesystem readings\n")
	for _, r := range readings {
		fmt.Fprintf(&b, "- %q on %q [%s]: %.1f%% used, %d bytes free.", r.mount, r.hostName, patrolSeedID(r.hostID), r.percent, r.free)
		if r.high() {
			if r.activeAlert {
				b.WriteString(" A disk usage alert is active for this mount.")
			} else {
				b.WriteString(" No active disk usage alert was recorded for this mount.")
			}
		}
		b.WriteByte('\n')
	}
	b.WriteString("\n")
	return b.String()
}

func patrolFilesystemObservationBriefing(readings []patrolFilesystemReading) string {
	summary := patrolFilesystemObservation(readings)
	if summary == "" {
		return ""
	}
	alertState := "No disk usage alert is active for this mount."
	if readings[0].activeAlert {
		alertState = "A disk usage alert is active for this mount."
	}
	return fmt.Sprintf("# Highest filesystem usage\n%s %s\n\n", summary, alertState)
}

func patrolFilesystemObservation(readings []patrolFilesystemReading) string {
	// Readings are sorted with above-threshold mounts first.
	if len(readings) == 0 || !readings[0].high() {
		return ""
	}
	count := 0
	for _, r := range readings {
		if r.high() {
			count++
		}
	}
	summary := readings[0].description() + "."
	if count > 1 {
		summary += fmt.Sprintf(" %d other %s above the configured threshold.", count-1, seedCountLabel(count-1, "filesystem is", "filesystems are"))
	}
	return summary
}

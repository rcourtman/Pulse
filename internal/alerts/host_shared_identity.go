package alerts

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// worstPerSharedID keeps one item for each alert identity. Names are reduced to
// letters and digits in an ID, so /mnt/a-b and /mnt/a/b share one alert, and a
// healthy item must not hide or close the alert of the other. A tie keeps the
// item listed first.
func worstPerSharedID[T any](items []T, id func(T) string, outranks func(a, b T) bool) []T {
	worst := make([]T, 0, len(items))
	index := make(map[string]int, len(items))
	for _, item := range items {
		key := id(item)
		if at, shared := index[key]; !shared {
			index[key] = len(worst)
			worst = append(worst, item)
		} else if outranks(item, worst[at]) {
			worst[at] = item
		}
	}
	return worst
}

// hostFilesystemStanding ranks a filesystem against its own threshold. One
// without a reading ranks above a healthy one: its open alert must hold.
func (m *Manager) hostFilesystemStanding(resourceID string, disk models.Disk, hostDisk *HysteresisThreshold, overridden bool) thresholdStanding {
	m.mu.RLock()
	threshold, _ := m.hostDiskUsageThresholdNoLock(resourceID, disk.Device, hostDisk, overridden)
	m.mu.RUnlock()
	if _, observed := unifiedresources.DiskUsagePercent(disk); !observed {
		return thresholdStanding{rank: 1, margin: -1000}
	}
	return standingAgainst(threshold, disk.Usage)
}

func customSensorRank(metric models.HostCustomSensorMetric) int {
	switch strings.ToLower(strings.TrimSpace(metric.Status)) {
	case "critical":
		return 4
	case "warning":
		return 3
	case "error":
		if metric.AlertOnError {
			return 2
		}
		return 1
	default:
		return 0
	}
}

func hostRAIDArrayRank(array models.HostRAIDArray) int {
	switch storagehealth.AssessHostRAIDArray(array).Level {
	case storagehealth.RiskCritical:
		return 3
	case storagehealth.RiskWarning:
		return 2
	case storagehealth.RiskMonitor:
		return 1
	default:
		return 0
	}
}

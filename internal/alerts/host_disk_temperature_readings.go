package alerts

import "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"

// clearHostDiskTemperatureResources resolves the disk temperature alerts
// raised under the given resource IDs and drops their pending threshold runs.
// CheckHost calls it for disks its host still lists but the agent's
// --disk-exclude patterns took out of monitoring, so no reading will resolve
// them.
func (m *Manager) clearHostDiskTemperatureResources(resourceIDs map[string]struct{}) {
	if len(resourceIDs) == 0 {
		return
	}

	var clears alertClearDiagnostics
	intentChanged := false
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		if intentChanged {
			m.saveActiveAlertsAsync("disk temperature excluded")
		}
		clears.emit()
	}()

	var storageKeys []string
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || isIndependentResourceAlert(alert) {
			continue
		}
		if _, ok := resourceIDs[alert.ResourceID]; ok {
			storageKeys = append(storageKeys, storageKey)
		}
	}
	for resourceID := range resourceIDs {
		intentChanged = m.interruptHostDiskTemperatureRunNoLock(resourceID) || intentChanged
		delete(m.hostDiskTempAbsences, resourceID)
	}
	for _, storageKey := range storageKeys {
		clears.resolveNoLock(m, storageKey)
	}
}

// judgedHostDiskTemperature is a disk temperature reading with the threshold
// its disk type resolves to under the host's policy.
type judgedHostDiskTemperature struct {
	reading   unifiedresources.HostDiskTemperatureReading
	threshold *HysteresisThreshold
}

// thresholdStanding ranks a reading against its own threshold: 2 at or above the
// trigger, 1 inside the recovery band, where an open alert holds, 0 below it,
// and -1 when the threshold is off. margin is how far the reading sits above
// the trigger.
type thresholdStanding struct {
	rank   int
	margin float64
}

func standingAgainst(threshold *HysteresisThreshold, value float64) thresholdStanding {
	if threshold == nil || threshold.Trigger <= 0 {
		return thresholdStanding{rank: -1}
	}
	standing := thresholdStanding{margin: value - threshold.Trigger}
	switch {
	case value >= threshold.Trigger:
		standing.rank = 2
	case threshold.Clear > 0 && threshold.Clear < threshold.Trigger && value > threshold.Clear:
		standing.rank = 1
	}
	return standing
}

// outranks reports whether s should be judged instead of other for a shared
// alert. A tie keeps the reading listed first.
func (s thresholdStanding) outranks(other thresholdStanding) bool {
	if s.rank != other.rank {
		return s.rank > other.rank
	}
	return s.margin > other.margin
}

func (j judgedHostDiskTemperature) outranks(other judgedHostDiskTemperature) bool {
	return standingAgainst(j.threshold, float64(j.reading.Temperature)).
		outranks(standingAgainst(other.threshold, float64(other.reading.Temperature)))
}

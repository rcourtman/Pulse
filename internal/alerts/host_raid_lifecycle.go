package alerts

import (
	"fmt"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A retired md array is released after the same number of consecutive
// confirmations as a departed SMART disk, so one odd inventory read cannot
// resolve a failed-array alert.
const hostRAIDAbsenceConfirmations = hostDiskTemperatureAbsenceConfirmations

func hostRAIDAlertPrefixes(hostID string) (specPrefix, legacyPrefix string) {
	return hostResourceID(hostID) + "/raid:", fmt.Sprintf("host-%s-raid-", hostID)
}

// hostRAIDAlertArrayKey returns the sanitized md device an active RAID alert
// belongs to, or "" when the alert is not one of this host's RAID alerts.
func hostRAIDAlertArrayKey(alert *Alert, hostID string) string {
	if alert == nil || alert.Type != "raid" {
		return ""
	}
	specPrefix, legacyPrefix := hostRAIDAlertPrefixes(hostID)
	if strings.HasPrefix(alert.CanonicalSpecID, specPrefix) {
		return strings.TrimSuffix(strings.TrimPrefix(alert.CanonicalSpecID, specPrefix), "-health")
	}
	if strings.HasPrefix(alert.ResourceID, specPrefix) {
		return strings.TrimPrefix(alert.ResourceID, specPrefix)
	}
	if strings.HasPrefix(alert.ResourceID, legacyPrefix) {
		return strings.TrimPrefix(alert.ResourceID, legacyPrefix)
	}
	return ""
}

// resetHostStorageAbsencesNoLock restarts the counts of one host's md arrays or
// ZFS pools, whose alert spec IDs start with prefix.
func (m *Manager) resetHostStorageAbsencesNoLock(prefix string) {
	for key := range m.hostRAIDAbsences {
		if strings.HasPrefix(key, prefix) {
			delete(m.hostRAIDAbsences, key)
		}
	}
}

func (m *Manager) resetHostStorageAbsences(prefix string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetHostStorageAbsencesNoLock(prefix)
}

func (m *Manager) resetHostRAIDAbsencesNoLock(hostID string) {
	prefix, _ := hostRAIDAlertPrefixes(hostID)
	m.resetHostStorageAbsencesNoLock(prefix)
}

func (m *Manager) resetHostRAIDAbsences(hostID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetHostRAIDAbsencesNoLock(hostID)
}

// Caller holds m.mu. Keep counts only for arrays and pools with an open alert.
func (m *Manager) pruneHostRAIDAbsencesNoLock() {
	if len(m.hostRAIDAbsences) == 0 {
		return
	}
	active := make(map[string]struct{})
	if m.config.Enabled {
		for _, alert := range m.activeAlerts {
			if alert == nil || (alert.Type != "raid" && alert.Type != "zfs-pool-state") {
				continue
			}
			if id := strings.TrimSuffix(alert.CanonicalSpecID, "-health"); id != "" {
				active[id] = struct{}{}
			}
			active[alert.ResourceID] = struct{}{}
		}
	}
	for key := range m.hostRAIDAbsences {
		if _, exists := active[key]; !exists {
			delete(m.hostRAIDAbsences, key)
		}
	}
}

// reconcileRetiredHostRAIDAlerts resolves RAID alerts for md arrays that a
// still-reporting host no longer has (#7015). CheckHost only evaluates arrays
// present in the report, so without this an alert for a retired array stayed
// active, acknowledged or not, for as long as the host kept reporting.
//
// Only a complete inventory is evidence of absence: an agent that could not
// read the md inventory, or an older agent that does not say, sends no RAID
// list either, and that must never look like recovery. Such a report keeps
// every RAID alert and restarts the confirmation sequence. An array missing
// from hostRAIDAbsenceConfirmations consecutive complete inventories is
// released; an array that is listed again is evaluated normally and restarts
// its count.
func (m *Manager) reconcileRetiredHostRAIDAlerts(host models.Host) {
	if host.ID == "" {
		return
	}
	if !host.RAIDInventoryComplete {
		m.resetHostRAIDAbsences(host.ID)
		return
	}

	present := make(map[string]struct{}, len(host.RAID))
	for _, array := range host.RAID {
		present[sanitizeRAIDDevice(array.Device)] = struct{}{}
	}
	specPrefix, _ := hostRAIDAlertPrefixes(host.ID)
	m.releaseAbsentHostStorageAlerts(specPrefix, present, func(alert *Alert) string {
		return hostRAIDAlertArrayKey(alert, host.ID)
	})
}

// releaseAbsentHostStorageAlerts resolves the alerts of arrays or pools that
// hostRAIDAbsenceConfirmations complete inventories in a row did not list.
// keyOf names the array or pool an alert belongs to, or "" for other alerts.
func (m *Manager) releaseAbsentHostStorageAlerts(specPrefix string, present map[string]struct{}, keyOf func(*Alert) string) {
	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()

	absent := make(map[string][]string)
	for storageKey, alert := range m.activeAlerts {
		device := keyOf(alert)
		if device == "" {
			continue
		}
		if _, listed := present[device]; listed {
			continue
		}
		key := specPrefix + device
		absent[key] = append(absent[key], storageKey)
	}

	for key := range m.hostRAIDAbsences {
		if !strings.HasPrefix(key, specPrefix) {
			continue
		}
		if _, missing := absent[key]; !missing {
			delete(m.hostRAIDAbsences, key)
		}
	}
	if len(absent) == 0 {
		return
	}
	if m.hostRAIDAbsences == nil {
		m.hostRAIDAbsences = make(map[string]int)
	}
	for key, storageKeys := range absent {
		m.hostRAIDAbsences[key]++
		if m.hostRAIDAbsences[key] < hostRAIDAbsenceConfirmations {
			continue
		}
		delete(m.hostRAIDAbsences, key)
		for _, storageKey := range storageKeys {
			clears.resolveNoLock(m, storageKey)
		}
	}
}

package alerts

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
)

// Match temperature's existing departure confirmation without sharing its
// pending-run state or resource IDs. One failed probe can omit a disk.
const hostSMARTRiskAbsenceConfirmations = hostDiskTemperatureAbsenceConfirmations

func isHostSMARTRiskAlertType(alertType string) bool {
	return alertType == "disk-health" || alertType == "disk-wearout"
}

func hostSMARTRiskThresholds(thresholds ThresholdConfig) (storagehealth.SMARTThresholds, int64) {
	return storagehealth.SMARTThresholds{
		HealthFailure:        intValue(thresholds.SMARTHealthFailure) > 0,
		ReallocatedSectors:   int64Value(thresholds.SMARTReallocated),
		PendingSectors:       int64Value(thresholds.SMARTPending),
		OfflineUncorrectable: int64Value(thresholds.SMARTUncorrectable),
		MediaErrors:          int64Value(thresholds.SMARTMediaErrors),
		LifeWarning:          intValue(thresholds.SMARTLifeWarning),
		LifeCritical:         intValue(thresholds.SMARTLifeCritical),
		AvailableSpareWarn:   intValue(thresholds.SMARTSpareWarning),
		AvailableSpareCrit:   intValue(thresholds.SMARTSpareCritical),
	}, int64Value(thresholds.SMARTCRCErrorDelta)
}

// Missing risk metadata is not evidence that the rules which raised an old
// alert have been disabled. Unknown codes are conservatively enabled too.
func hostSMARTRiskRulesOff(alert *Alert, thresholds storagehealth.SMARTThresholds, crcMinimumDelta int64) bool {
	if alert == nil {
		return false
	}
	codes := hostSMARTRiskCodes(alert.Metadata["riskCodes"])
	if len(codes) == 0 {
		return false
	}
	for _, code := range codes {
		if hostSMARTRiskRuleEnabled(code, thresholds, crcMinimumDelta) {
			return false
		}
	}
	return true
}

// Caller holds m.mu. Keep counts only for resources still holding risk alerts.
// A disabled global policy breaks the observation sequence, not the alert.
func (m *Manager) pruneHostSMARTDiskAbsencesNoLock() {
	active := make(map[string]struct{})
	if m.config.Enabled {
		for _, alert := range m.activeAlerts {
			if alert != nil && isHostSMARTRiskAlertType(alert.Type) {
				active[alert.ResourceID] = struct{}{}
			}
		}
	}
	for resourceID := range m.hostSMARTRiskAbsences {
		if _, exists := active[resourceID]; !exists {
			delete(m.hostSMARTRiskAbsences, resourceID)
		}
	}
}

func (m *Manager) resetHostSMARTDiskAbsencesNoLock(hostID string) {
	prefix := hostResourceID(hostID) + "/disk:"
	for resourceID := range m.hostSMARTRiskAbsences {
		if strings.HasPrefix(resourceID, prefix) {
			delete(m.hostSMARTRiskAbsences, resourceID)
		}
	}
}

func (m *Manager) resetHostSMARTDiskAbsences(hostID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetHostSMARTDiskAbsencesNoLock(hostID)
}

// SetNodeDisksUnpolledResolver installs monitoring's answer to whether disk
// monitoring is switched off on a Proxmox node's connection.
func (m *Manager) SetNodeDisksUnpolledResolver(unpolled func(nodeID string) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodeDisksUnpolled = unpolled
}

// linkedNodeDisksUnpolled reports that no Proxmox disk poll evaluates the
// node's disks, which leaves their SMART risk to the linked agent. Without it a
// worn disk showed as critical while nothing alerted on it.
func (m *Manager) linkedNodeDisksUnpolled(nodeID string) bool {
	m.mu.RLock()
	unpolled := m.nodeDisksUnpolled
	m.mu.RUnlock()
	return unpolled != nil && unpolled(nodeID)
}

func (m *Manager) clearHostSMARTDiskAlerts(hostID string) {
	prefix := hostResourceID(hostID) + "/disk:"
	var cleared []string
	m.mu.Lock()
	m.resetHostSMARTDiskAbsencesNoLock(hostID)
	for storageKey, alert := range m.activeAlerts {
		if alert != nil && isHostSMARTRiskAlertType(alert.Type) && strings.HasPrefix(alert.ResourceID, prefix) {
			if publicID, ok := m.resolveActiveAlertNoLock(storageKey); ok {
				cleared = append(cleared, publicID)
			}
		}
	}
	m.mu.Unlock()
	for _, publicID := range cleared {
		logClearedAlert(publicID)
	}
}

// An empty report holds risk alerts and breaks departure confirmation. A
// listed disk (including standby or unknown fields) restarts its count; the
// ordinary evidence evaluator decides whether its risk actually recovered.
// Only three consecutive non-empty omissions release departed disk alerts.
// Explicit rule disablement is authoritative even without a disk reading.
func (m *Manager) cleanupHostSMARTDiskAlerts(hostID string, seen map[string]struct{}, thresholds ThresholdConfig) {
	prefix := hostResourceID(hostID) + "/disk:"
	smartThresholds, crcMinimumDelta := hostSMARTRiskThresholds(thresholds)
	var cleared []string
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		// These resolutions are part of applying host telemetry. A slow
		// diagnostic must not stop unrelated alert checks or reads.
		for _, publicID := range cleared {
			logClearedAlert(publicID)
		}
	}()
	if m.hostSMARTRiskAbsences == nil {
		m.hostSMARTRiskAbsences = make(map[string]int)
	}
	absent := make(map[string][]string)
	for storageKey, alert := range m.activeAlerts {
		if alert == nil || !isHostSMARTRiskAlertType(alert.Type) || !strings.HasPrefix(alert.ResourceID, prefix) {
			continue
		}
		if hostSMARTRiskRulesOff(alert, smartThresholds, crcMinimumDelta) {
			if publicID, ok := m.resolveActiveAlertNoLock(storageKey); ok {
				cleared = append(cleared, publicID)
			}
			continue
		}
		if _, exists := seen[alert.ResourceID]; !exists {
			absent[alert.ResourceID] = append(absent[alert.ResourceID], storageKey)
		}
	}
	for resourceID := range m.hostSMARTRiskAbsences {
		if !strings.HasPrefix(resourceID, prefix) {
			continue
		}
		if _, missing := absent[resourceID]; !missing || seen == nil {
			delete(m.hostSMARTRiskAbsences, resourceID)
		}
	}
	if seen == nil {
		return
	}
	for resourceID, storageKeys := range absent {
		m.hostSMARTRiskAbsences[resourceID]++
		if m.hostSMARTRiskAbsences[resourceID] < hostSMARTRiskAbsenceConfirmations {
			continue
		}
		delete(m.hostSMARTRiskAbsences, resourceID)
		for _, storageKey := range storageKeys {
			if publicID, ok := m.resolveActiveAlertNoLock(storageKey); ok {
				cleared = append(cleared, publicID)
			}
		}
	}
}

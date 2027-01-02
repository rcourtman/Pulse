package alerts

import (
	"fmt"
	"strings"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/proxmox"
	"github.com/rs/zerolog/log"
)

func proxmoxDiskCanonicalResourceID(instance, node, devPath string) string {
	return unifiedresources.ProxmoxPhysicalDiskAlertResourceID(instance, node, devPath)
}

// proxmoxDiskAlertMetadata records the evaluated disk's hardware identity
// with each alert. The alert reference names only the device path, so
// resource history owns each lifecycle row by this serial or WWN.
func proxmoxDiskAlertMetadata(disk proxmox.Disk) map[string]interface{} {
	return map[string]interface{}{
		"disk_path":                         disk.DevPath,
		"disk_model":                        disk.Model,
		unifiedresources.MetadataDiskSerial: disk.Serial,
		unifiedresources.MetadataDiskWWN:    disk.WWN,
		"disk_type":                         disk.Type,
		"disk_size":                         disk.Size,
	}
}

// proxmoxDiskWearoutThreshold is the percent life remaining at or below
// which a Proxmox SSD raises a wearout alert.
const proxmoxDiskWearoutThreshold = 10

// CheckDiskHealth checks disk health and creates alerts if needed
func (m *Manager) CheckDiskHealth(instance, node string, disk proxmox.Disk) {
	m.mu.RLock()
	enabled := m.config.Enabled
	m.mu.RUnlock()
	if !enabled {
		m.interruptAllRunsWhileDisabled()
		return
	}

	// Create unique alert ID for this disk
	alertID := fmt.Sprintf("disk-health-%s-%s-%s", instance, node, disk.DevPath)
	wearoutAlertID := fmt.Sprintf("disk-wearout-%s-%s-%s", instance, node, disk.DevPath)
	resourceID := fmt.Sprintf("%s-%s", node, disk.DevPath)
	resourceName := fmt.Sprintf("%s (%s)", disk.Model, disk.DevPath)
	canonicalResourceID := proxmoxDiskCanonicalResourceID(instance, node, disk.DevPath)
	resourceType := unifiedresources.ResourceType("proxmox-disk")
	canonicalHealthAlertID := buildCanonicalStateID(canonicalResourceID, canonicalResourceID+"-health")
	canonicalWearoutAlertID := buildCanonicalStateID(canonicalResourceID, canonicalResourceID+"-wearout")

	clearDiskAlert := func(ids ...string) {
		seen := make(map[string]struct{}, len(ids))
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, exists := seen[id]; exists {
				continue
			}
			seen[id] = struct{}{}
			m.clearAlert(id)
		}
	}

	// Check if disk health is not PASSED
	normalizedHealth := strings.ToUpper(strings.TrimSpace(disk.Health))
	healthUnread := normalizedHealth == "" || normalizedHealth == "UNKNOWN"
	healthCheckNeeded := !healthUnread && normalizedHealth != "PASSED" && normalizedHealth != "OK"

	// Skip health alerts for drives with known firmware bugs that cause false reports
	// These drives may report FAILED status due to firmware issues even when healthy
	// We still monitor wearout below, which is more reliable for these drives
	if healthCheckNeeded && storagehealth.HasKnownFirmwareBug(disk.Model) {
		log.Debug().
			Str("node", node).
			Str("disk", disk.DevPath).
			Str("model", disk.Model).
			Str("health", disk.Health).
			Msg("Skipping health alert for drive with known firmware bug - health status unreliable")

		// Clear any existing health alert since we now recognize this is a false positive.
		// Older installs may still have the legacy alert key persisted on disk.
		clearDiskAlert(alertID, canonicalHealthAlertID)
		healthCheckNeeded = false // Skip to wearout check
	}

	if healthCheckNeeded {
		spec, err := buildCanonicalHealthAssessmentSpec(canonicalResourceID+"-health", canonicalResourceID, resourceName, resourceType, "proxmox-disk-health", nil, false)
		if err != nil {
			log.Warn().
				Err(err).
				Str("node", node).
				Str("disk", disk.DevPath).
				Msg("Skipping invalid canonical proxmox disk health spec")
		} else {
			metadata := proxmoxDiskAlertMetadata(disk)
			metadata["disk_health"] = disk.Health

			result, _ := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
				Spec: spec,
				Evidence: alertspecs.AlertEvidence{
					ObservedAt: m.policyNow(),
					HealthAssessment: &alertspecs.HealthAssessmentEvidence{
						Signal:   "proxmox-disk-health",
						Severity: alertspecs.AlertSeverityCritical,
						Codes:    []string{normalizedHealth},
					},
				},
				AlertID:      alertID,
				AlertType:    "disk-health",
				ResourceID:   resourceID,
				ResourceName: resourceName,
				Node:         node,
				Instance:     instance,
				Message:      fmt.Sprintf("Disk health check failed: %s", disk.Health),
				Metadata:     metadata,
				AddToRecent:  true,
				AddToHistory: true,
			})

			// Every disk poll re-evaluates a failed disk, so log at error
			// only when the alert opens, not on each poll after it.
			if diskAlertOpened(result) {
				log.Error().
					Str("node", node).
					Str("disk", disk.DevPath).
					Str("model", disk.Model).
					Str("health", disk.Health).
					Msg("Disk health alert created")
			} else {
				log.Debug().
					Str("node", node).
					Str("disk", disk.DevPath).
					Str("health", disk.Health).
					Msg("Disk health check still failing")
			}
		}
	} else if healthUnread && !storagehealth.HasKnownFirmwareBug(disk.Model) && m.diskAlertIsAbout(canonicalHealthAlertID, disk) {
		// SMART could not be read, as with a sleeping disk. The failed disk is
		// still there and nothing says it recovered.
		log.Debug().
			Str("node", node).
			Str("disk", disk.DevPath).
			Msg("Disk health could not be read, keeping the open alert")
	} else {
		// Disk is healthy or another disk took its place, clear alert if it exists
		clearDiskAlert(alertID, canonicalHealthAlertID)
	}

	// Check wearout only when the disk reports endurance. Unknown readings
	// cannot prove recovery; 0 from an SSD is a real, fully spent reading,
	// whereas -1 and rotational 0 are absent evidence.
	//
	// Unverified Proxmox wearout=1 readings on Kingston A400 drives come from
	// normalized SMART attribute 231 (which reports 1 while raw life is ~99%).
	// Treat that specific unverified reading as unreported and clear any stale
	// unverified 1% alert carried over from an earlier release, while preserving
	// real 0% readings, agent-verified wearout, and other faults (#7665).
	wearout := disk.Wearout
	if !disk.WearoutVerified && storagehealth.IsUnreliableProxmoxWearout(disk.Model, wearout) {
		wearout = -1
	}

	if storagehealth.WearoutReported(wearout, disk.Type) || storagehealth.WearoutSpent(disk.WearoutSpent, wearout, disk.Type) {
		if wearout > proxmoxDiskWearoutThreshold &&
			storagehealth.HasKnownUnreliableProxmoxWearout(disk.Model) &&
			m.diskWearoutAlertIsUnreliableReading(wearoutAlertID, canonicalWearoutAlertID, disk) {
			clearDiskAlert(wearoutAlertID, canonicalWearoutAlertID)
		}

		// Wearout is percent life remaining, not percent worn, so the
		// message names it as life remaining, in the host-agent SMART
		// wording. The threshold travels in the alert's Threshold field.
		message := fmt.Sprintf("SSD life remaining is %d%%", wearout)
		spec, err := buildCanonicalSeverityThresholdSpecWithDirection(canonicalResourceID+"-wearout", canonicalResourceID, resourceName, resourceType, "wearout-remaining", alertspecs.ThresholdDirectionBelow, proxmoxDiskWearoutThreshold, 0, false)
		if err != nil {
			log.Warn().
				Err(err).
				Str("node", node).
				Str("disk", disk.DevPath).
				Msg("Skipping invalid canonical proxmox disk wearout spec")
		} else {
			metadata := proxmoxDiskAlertMetadata(disk)
			metadata["disk_wearout"] = wearout
			if disk.WearoutVerified {
				metadata["disk_wearout_verified"] = true
			}

			result, _ := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
				Spec: spec,
				// Endurance cannot normally improve on the same disk. Require
				// sustained healthy-looking polls before resolving a worn-disk
				// occurrence; a new low reading resets the recovery run (#2112).
				RecoveryConfirmations: 3,
				Evidence: alertspecs.AlertEvidence{
					ObservedAt: m.policyNow(),
					SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
						Metric:    "wearout-remaining",
						Direction: alertspecs.ThresholdDirectionBelow,
						Observed:  float64(wearout),
					},
				},
				AlertID:      wearoutAlertID,
				AlertType:    "disk-wearout",
				ResourceID:   resourceID,
				ResourceName: resourceName,
				Node:         node,
				Instance:     instance,
				Message:      message,
				Value:        float64(wearout),
				Threshold:    proxmoxDiskWearoutThreshold,
				Metadata:     metadata,
				AddToRecent:  true,
				AddToHistory: true,
			})

			if diskAlertOpened(result) {
				log.Warn().
					Str("node", node).
					Str("disk", disk.DevPath).
					Str("model", disk.Model).
					Int("lifeRemaining", wearout).
					Msg("Disk wearout alert created")
			} else if wearout <= proxmoxDiskWearoutThreshold {
				log.Debug().
					Str("node", node).
					Str("disk", disk.DevPath).
					Int("lifeRemaining", wearout).
					Msg("Disk life remaining still at or below wearout threshold")
			}
		}
	} else if storagehealth.HasKnownUnreliableProxmoxWearout(disk.Model) &&
		m.diskWearoutAlertIsUnreliableReading(wearoutAlertID, canonicalWearoutAlertID, disk) {
		log.Debug().
			Str("node", node).
			Str("disk", disk.DevPath).
			Str("model", disk.Model).
			Msg("Clearing unreliable Proxmox 1% wearout alert for Kingston A400")
		clearDiskAlert(wearoutAlertID, canonicalWearoutAlertID)
	} else {
		// Missing wearout readings (e.g. standby -1) are an observation gap,
		// so restart any in-flight recovery confirmation run without clearing
		// an active worn-disk alert.
		m.mu.Lock()
		if m.core != nil {
			m.core.InterruptDiscreteRun(canonicalResourceID, canonicalResourceID+"-wearout")
		}
		m.mu.Unlock()
	}
}

// diskWearoutAlertIsUnreliableReading reports whether an open wearout alert for
// this disk was opened from an unverified 1% Proxmox reading (rather than a
// real 0% reading, another low wearout value, or an agent-verified reading).
func (m *Manager) diskWearoutAlertIsUnreliableReading(legacyID, canonicalID string, disk proxmox.Disk) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, id := range []string{canonicalID, legacyID} {
		if id == "" {
			continue
		}
		alert, ok := m.getActiveAlertNoLock(id)
		if !ok || alert == nil {
			continue
		}
		serial := metadataStringValue(alert.Metadata, unifiedresources.MetadataDiskSerial)
		if serial != "" && disk.Serial != "" && serial != disk.Serial {
			continue
		}
		if verified, ok := alert.Metadata["disk_wearout_verified"].(bool); ok && verified {
			continue
		}
		if observed, ok := alertWearoutValue(alert); ok && observed == 1 {
			return true
		}
	}
	return false
}

func alertWearoutValue(alert *Alert) (int, bool) {
	if alert == nil {
		return 0, false
	}
	if alert.Metadata != nil {
		if raw, exists := alert.Metadata["disk_wearout"]; exists {
			switch v := raw.(type) {
			case int:
				return v, true
			case int64:
				return int(v), true
			case float64:
				if float64(int(v)) == v {
					return int(v), true
				}
				return 0, false
			}
		}
	}
	if alert.Value == float64(int(alert.Value)) {
		return int(alert.Value), true
	}
	return 0, false
}

// diskAlertIsAbout reports whether the alert is open and not known to be about
// another disk that was at the same path.
func (m *Manager) diskAlertIsAbout(alertID string, disk proxmox.Disk) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	alert, ok := m.getActiveAlertNoLock(alertID)
	if !ok || alert == nil {
		return false
	}
	serial := metadataStringValue(alert.Metadata, unifiedresources.MetadataDiskSerial)
	return serial == "" || disk.Serial == "" || serial == disk.Serial
}

// diskAlertOpened reports whether this evaluation opened the alert, as
// opposed to re-evaluating one that is already active, pending, or
// suppressed.
func diskAlertOpened(result alertspecs.EvaluationResult) bool {
	return result.Transition != nil && result.Transition.Kind == alertspecs.EvaluationTransitionActivated
}

package alerts

import (
	"fmt"
	"strings"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/storagehealth"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// hostZFSAssessmentCodes are the pool faults an agent's machine raises one
// alert for. A running scrub is left out: it is routine.
var hostZFSAssessmentCodes = []string{
	"zfs_pool_state",
	"zfs_pool_errors",
	"zfs_data_errors",
	"zfs_device_state",
	"zfs_device_errors",
	"zfs_resilver_active",
}

func hostZFSPoolSpecPrefix(hostID string) string {
	return hostResourceID(hostID) + "/zfs-pool:"
}

// hostZFSAlertPoolKey returns the sanitized pool an active alert belongs to, or
// "" when it is not about a pool this host's agent reported.
func hostZFSAlertPoolKey(alert *Alert, hostID string) string {
	if alert == nil || alert.Type != "zfs-pool-state" {
		return ""
	}
	prefix := hostZFSPoolSpecPrefix(hostID)
	if !strings.HasPrefix(alert.CanonicalSpecID, prefix) {
		return ""
	}
	return strings.TrimSuffix(strings.TrimPrefix(alert.CanonicalSpecID, prefix), "-health")
}

// checkHostZFSPools raises one alert for each unhealthy pool the agent read
// from zpool. Proxmox reports the pools of its own nodes, so a linked agent
// leaves them to the node.
func (m *Manager) checkHostZFSPools(host models.Host, resourceName, nodeName, instanceName string, baseMetadata map[string]interface{}) {
	if strings.TrimSpace(host.LinkedNodeID) != "" {
		m.clearHostZFSAlerts(host.ID)
		return
	}
	for _, reported := range host.ZFSPools {
		pool := reported.Health
		if pool == nil {
			continue
		}
		specResourceID := hostZFSPoolSpecPrefix(host.ID) + sanitizeHostComponent(pool.Name)
		assessment := storagehealth.AssessZFSPool(*pool)
		reasons := filterStorageHealthReasonsByCodes(assessment.Reasons, hostZFSAssessmentCodes)
		if len(reasons) == 0 && !pool.DetailsRead {
			// Only the pool's state is known. It cannot show that the
			// errors behind an open alert are gone.
			continue
		}

		metadata := hostChildAlertMetadata(baseMetadata, hostStorageAlertResourceType)
		metadata["metric"] = "zfs-pool-state"
		metadata["pool_name"] = pool.Name
		metadata["pool_state"] = pool.State
		metadata["read_errors"] = pool.ReadErrors
		metadata["write_errors"] = pool.WriteErrors
		metadata["checksum_errors"] = pool.ChecksumErrors
		metadata["data_errors"] = pool.DataErrors
		metadata["riskCodes"] = storageHealthReasonCodes(reasons)

		_, _ = m.syncCanonicalHealthAssessmentAlert(canonicalHealthAssessmentAlertParams{
			SpecID:         specResourceID + "-health",
			Signal:         "host-zfs",
			Codes:          hostZFSAssessmentCodes,
			Reasons:        reasons,
			AlertID:        fmt.Sprintf("host-%s-zfs-%s", host.ID, sanitizeHostComponent(pool.Name)),
			AlertType:      "zfs-pool-state",
			SpecResourceID: specResourceID,
			ResourceID:     specResourceID,
			ResourceName:   fmt.Sprintf("%s - %s (ZFS)", resourceName, pool.Name),
			ResourceType:   unifiedresources.ResourceTypeAgent,
			Node:           nodeName,
			Instance:       instanceName,
			Metadata:       metadata,
			MessageBuilder: func(alertspecs.EvaluationResult) (string, float64, float64) {
				return strings.Join(storageHealthReasonSummaries(reasons), "; "), 0, 0
			},
		})
	}
	m.reconcileRetiredHostZFSAlerts(host)
}

// reconcileRetiredHostZFSAlerts releases alerts for pools that were exported or
// destroyed, after as many complete lists without them as a retired md array.
func (m *Manager) reconcileRetiredHostZFSAlerts(host models.Host) {
	if !host.ZFSPoolInventoryComplete {
		m.resetHostStorageAbsences(hostZFSPoolSpecPrefix(host.ID))
		return
	}
	present := make(map[string]struct{}, len(host.ZFSPools))
	for _, pool := range host.ZFSPools {
		if pool.Health != nil {
			present[sanitizeHostComponent(pool.Name)] = struct{}{}
		}
	}
	m.releaseAbsentHostStorageAlerts(hostZFSPoolSpecPrefix(host.ID), present, func(alert *Alert) string {
		return hostZFSAlertPoolKey(alert, host.ID)
	})
}

func (m *Manager) clearHostZFSAlerts(hostID string) {
	if hostID == "" {
		return
	}
	var clears alertClearDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		clears.emit()
	}()
	m.resetHostStorageAbsencesNoLock(hostZFSPoolSpecPrefix(hostID))
	for storageKey, alert := range m.activeAlerts {
		if hostZFSAlertPoolKey(alert, hostID) != "" {
			clears.resolveNoLock(m, storageKey)
		}
	}
}

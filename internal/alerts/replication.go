package alerts

import (
	"fmt"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rs/zerolog/log"
)

const (
	// ReplicationFailedAlertType is a Proxmox replication job that keeps failing.
	ReplicationFailedAlertType = "replication-failed"

	replicationFailuresMetric = "replication-consecutive-failures"
	// A single failure is often over by the next try. Proxmox counts failures in
	// a row itself, so a second one needs no timer here and survives a restart.
	replicationFailureThreshold = 2
	replicationErrorMaxRunes    = 300
)

// CheckReplicationJobs raises and clears the replication alerts of one Proxmox
// connection from its complete job inventory. A job that was deleted, disabled
// or is being removed has nothing left to fix. A job whose status could not be
// read, or whose guest is not listed, keeps the alert it has and gets no new one.
func (m *Manager) CheckReplicationJobs(instanceName string, jobs []models.ReplicationJob, guestsByKey map[string]GuestLookup) {
	m.mu.RLock()
	enabled := m.config.Enabled
	m.mu.RUnlock()
	if !enabled {
		m.interruptAllRunsWhileDisabled()
		return
	}

	retained := make(map[string]struct{})
	for _, job := range jobs {
		if !job.Enabled || job.RemoveJob != "" || job.GuestID <= 0 {
			continue
		}
		guestID := BuildGuestKey(job.Instance, job.GuestNode, job.GuestID)
		lookup, listed := guestsByKey[guestID]
		guest := guestSnapshotFromLookup(lookup, job.GuestName)
		if listed {
			m.mu.RLock()
			off := m.config.DisableAllGuests ||
				m.resolveGuestAlertPolicyNoLock(guest).SuppressionReason != "" ||
				m.getGuestThresholds(guest, guestID).Disabled
			m.mu.RUnlock()
			if off {
				continue
			}
		}
		spec, err := buildCanonicalSeverityThresholdSpec(
			guestID+"-replication:"+job.JobID, guestID, guest.Name+" replication",
			canonicalGuestResourceType(job.GuestType), replicationFailuresMetric, replicationFailureThreshold, 0, false)
		if err != nil {
			log.Warn().Err(err).Str("job", job.ID).Msg("Skipping invalid replication alert spec")
			continue
		}
		retained[canonicalTrackingKeyForSpec(spec, "")] = struct{}{}

		known := job.LastSyncStatus == "ok" || (job.LastSyncStatus == "error" && job.FailCount > 0)
		if !listed || !known {
			continue
		}
		failures := float64(job.FailCount)
		summary := replicationFailureSummary(job)
		m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec,
			Evidence: alertspecs.AlertEvidence{
				ObservedAt: time.Now(),
				SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
					Metric:    replicationFailuresMetric,
					Direction: alertspecs.ThresholdDirectionAbove,
					Observed:  failures,
				},
			},
			AlertType:    ReplicationFailedAlertType,
			ResourceID:   guestID,
			ResourceName: guest.Name,
			Node:         job.GuestNode,
			Instance:     job.Instance,
			Message:      fmt.Sprintf("%s '%s': %s", guest.displayType(), guest.Name, summary),
			Summary:      summary,
			// The message says what the count means, so there is no limit to show.
			Value: failures,
			Metadata: map[string]interface{}{
				"guestName":        guest.Name,
				"guestType":        guest.displayType(),
				"guestInstance":    job.Instance,
				"guestNode":        job.GuestNode,
				"guestVmid":        job.GuestID,
				"tags":             append([]string(nil), guest.Tags...),
				"monitorOnly":      parsePulseTags(guest.Tags).MonitorOnly,
				"replicationJobId": job.JobID,
				"targetNode":       job.TargetNode,
			},
			AddToRecent:   true,
			AddToHistory:  true,
			RateLimit:     true,
			DispatchAsync: true,
		})
	}
	m.clearUnretainedRecoveryAlerts(ReplicationFailedAlertType, instanceName, retained)
}

func replicationFailureSummary(job models.ReplicationJob) string {
	summary := fmt.Sprintf("Replication to %s failed %d times in a row", job.TargetNode, job.FailCount)
	if job.LastSyncTime != nil {
		summary += ". Last good sync: " + job.LastSyncTime.Local().Format("Jan 2, 2006 at 3:04 PM MST")
	} else {
		summary += ". No good sync is recorded"
	}
	if reason := []rune(strings.Join(strings.Fields(job.Error), " ")); len(reason) > replicationErrorMaxRunes {
		summary += ". Proxmox error: " + string(reason[:replicationErrorMaxRunes]) + "…"
	} else if len(reason) > 0 {
		summary += ". Proxmox error: " + string(reason)
	}
	return summary
}

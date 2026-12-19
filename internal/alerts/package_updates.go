package alerts

import (
	"fmt"
	"time"

	alertconfig "github.com/rcourtman/pulse-go-rewrite/internal/alerts/config"
	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const (
	packageAlertsAvailable = alertconfig.DevelopmentPackageAlerts
	packageUpdateAlert     = "package-updates"
)

// AllowsPackageNotification keeps delayed delivery tied to the same active
// occurrence. A retired warning has no resolution receipt, so retries cannot
// rely on the usual cancellation after recovery. Other alert families retain
// their existing delivery policy.
func (a *Alert) AllowsPackageNotification(resolved bool, lookup func(string, time.Time) NotificationOccurrenceLifecycle) bool {
	if a == nil || a.Type != packageUpdateAlert {
		return true
	}
	if !packageAlertsAvailable {
		return false
	}
	if resolved {
		return true
	}
	return lookup != nil && lookup(a.ID, a.StartTime).State == NotificationOccurrenceActive
}

func (m *Manager) packageAlertsEnabledNoLock() bool {
	return packageAlertsAvailable && m.config.Enabled && m.config.PackageUpdateMinimum > 0
}

// Keep the last warning bound to its consenting reporter during a missing
// first result or failed simulation. This is not a cached package count.
type packageCheck struct {
	agentID, machineID string
	checkedAt, expires time.Time
	interrupted        *Alert
}

type packageObservation struct {
	count int
	known bool
	gap   bool
	check packageCheck
}

// Only a verified count can fire or recover. A guest never borrows a node
// count, and a valid node observation does not require an agent.
func observePackageUpdates(r *unifiedresources.Resource, now time.Time) packageObservation {
	var result packageObservation
	if r.Status != unifiedresources.StatusOnline && r.Status != unifiedresources.StatusWarning ||
		r.Health != nil && r.Health.Verdict == unifiedresources.HealthStale {
		return result
	}
	current := func(at time.Time) bool {
		return !at.IsZero() && !at.After(now) && now.Sub(at) <= 24*time.Hour
	}
	delivering := func(source unifiedresources.DataSource) bool {
		s := r.SourceStatus[source]
		return (s.Status == "" || s.Status == "online") && s.Error == ""
	}
	if a := r.Agent; a != nil && a.APTCheckState == "enabled" && !a.Stale && a.IdentityConflict == nil && delivering(unifiedresources.SourceAgent) {
		p := a.PackageUpdates
		result.check = packageCheck{agentID: a.AgentID, machineID: a.MachineID}
		switch {
		case p == nil:
			result.gap = true
		case p.Supported && p.Manager == "apt" && p.APTMetadataIssue == "" && current(p.CheckedAt):
			if p.Error != "" {
				result.gap = true
				result.check.checkedAt = p.CheckedAt
			} else if p.PendingCount >= len(p.Packages) && current(p.APTRefreshMarkerAt) && !p.APTRefreshMarkerAt.After(p.CheckedAt) {
				result.count, result.known = p.PendingCount, true
				result.check.checkedAt = p.CheckedAt
				result.check.expires = p.APTRefreshMarkerAt.Add(24 * time.Hour)
			}
		}
	}
	if p := r.Proxmox; p != nil && r.Type == unifiedresources.ResourceTypeAgent &&
		delivering(unifiedresources.SourceProxmox) && p.PendingUpdatesStatus == "checked" &&
		p.PendingUpdatesReason == "" && p.PendingUpdatesCheckedAt != nil && current(*p.PendingUpdatesCheckedAt) && p.PendingUpdates >= 0 {
		if result.known && result.count != p.PendingUpdates {
			return packageObservation{}
		}
		result.count, result.known, result.gap = p.PendingUpdates, true, false
	}
	return result
}

func (c packageCheck) sameReporter(other packageCheck) bool {
	return c.agentID == other.agentID && c.machineID == other.machineID
}

// Run under the evaluator lock after policy admission. Older observations
// cannot overwrite a newer check, even when the newer check failed.
func (m *Manager) preparePackageCheckNoLock(key, id string, next packageCheck, now time.Time, logs *notificationPolicyDiagnostics) bool {
	prev, tracked := m.packageChecks[id]
	if tracked && !next.checkedAt.IsZero() && prev.sameReporter(next) && next.checkedAt.Before(prev.checkedAt) {
		return false
	}
	delete(m.packageChecks, id)
	if next.checkedAt.IsZero() {
		// An independent Proxmox count cannot resume an interrupted agent check.
		return true
	}
	if m.packageChecks == nil {
		m.packageChecks = make(map[string]packageCheck)
	}
	m.packageChecks[id] = next
	if !tracked {
		return true
	}
	if !prev.sameReporter(next) || now.After(prev.expires) {
		if a, active := m.getActiveAlertNoLock(key); active {
			m.mirrorForgetAlertNoLock(a)
			m.retireActiveAlertNoLock(key, "package-reporter-or-evidence-changed", logs)
			m.saveActiveAlertsAsync("retired package alert")
		}
	} else if prev.interrupted != nil && !m.hasActiveAlertNoLock(key) {
		m.setActiveAlertNoLock(key, prev.interrupted)
	}
	return true
}

func packageUpdateText(name string, count int, minimum uint32) (string, string) {
	noun := "package updates"
	if count == 1 {
		noun = "package update"
	}
	summary := fmt.Sprintf("%d %s available", count, noun)
	if uint64(count) < uint64(minimum) {
		return fmt.Sprintf("%s has %d %s pending, below the minimum of %d", name, count, noun, minimum),
			fmt.Sprintf("%d %s (minimum %d)", count, noun, minimum)
	}
	return name + " has " + summary, summary
}

func (m *Manager) packagePolicyAllowsNoLock(q alertPolicyQuery) bool {
	if guest, ok := q.Guest.(guestSnapshot); ok && m.resolveGuestAlertPolicyNoLock(guest).SuppressionReason != "" {
		return false
	}
	policy := m.effectiveAlertPolicyNoLock(q)
	return !policy.AllDisabled && !policy.Thresholds.Disabled
}

// SyncPackageUpdateAlerts consumes a complete registry generation. Only a
// current count below the configured minimum produces a recovery event.
func (m *Manager) SyncPackageUpdateAlerts(resources []unifiedresources.Resource) {
	if !packageAlertsAvailable {
		return
	}
	m.packageSyncMu.Lock()
	defer m.packageSyncMu.Unlock()
	m.mu.RLock()
	enabled, minimum := m.packageAlertsEnabledNoLock(), m.config.PackageUpdateMinimum
	m.mu.RUnlock()
	if !enabled {
		return
	}

	now := time.Now()
	observed := make(map[string]bool)
	gaps := make(map[string]packageCheck)
	for i := range resources {
		r := &resources[i]
		switch r.Type {
		case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG:
		default:
			continue
		}
		id := unifiedresources.CanonicalResourceID(r.ID)
		if id == "" || observed[id] {
			continue
		}
		observation := observePackageUpdates(r, now)
		if !observation.known {
			if observation.gap {
				gaps[id] = observation.check
			}
			continue
		}
		count := observation.count
		if uint64(count) < uint64(minimum) {
			m.mu.RLock()
			active := m.hasActiveAlertNoLock(buildCanonicalStateID(id, id+"-package-updates")) || m.packageChecks[id].interrupted != nil
			m.mu.RUnlock()
			if !active {
				continue
			}
		}
		name := unifiedResourceAlertName(*r)
		node := unifiedResourceAlertNode(*r)
		q := alertPolicyQuery{TypeKey: string(r.Type), ResourceID: id}
		instance := unifiedResourceAlertInstance(*r, q.TypeKey)
		if p := r.Proxmox; p != nil {
			instance = p.Instance
			if r.Type == unifiedresources.ResourceTypeAgent {
				q.TypeKey = "node"
			}
		}
		meta := map[string]any{"resourceType": q.TypeKey}
		if isGuestThresholdResourceType(q.TypeKey) {
			guest := guestSnapshotFromIdentity(id, r.Name, node, instance, q.TypeKey, string(r.Status))
			if r.Proxmox != nil {
				guest.VMID = r.Proxmox.VMID
			}
			guest.Tags = r.Tags
			q.Guest = guest
			meta["guestVmid"] = guest.VMID
			meta["tags"] = append([]string(nil), r.Tags...)
		}
		spec, err := buildCanonicalSeverityThresholdSpec(id+"-package-updates", id, name, r.Type, packageUpdateAlert, float64(minimum), 0, false)
		if err != nil {
			continue
		}
		message, summary := packageUpdateText(name, count, minimum)
		_, admitted := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec, AlertID: buildCanonicalStateID(id, spec.ID), AlertType: packageUpdateAlert,
			ResourceID: id, ResourceName: name, Instance: instance, Node: node,
			Value: float64(count), Threshold: float64(minimum), Summary: summary, Message: message, PackageCheck: &observation.check,
			Metadata: meta, AddToHistory: true, AddToRecent: true, RateLimit: true,
			PolicyDisabledNoLock: func() bool {
				return !m.packageAlertsEnabledNoLock() || m.config.PackageUpdateMinimum != minimum || !m.packagePolicyAllowsNoLock(q)
			},
			Evidence: alertspecs.AlertEvidence{ObservedAt: now, SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
				Metric: packageUpdateAlert, Direction: alertspecs.ThresholdDirectionAbove, Observed: float64(count),
			}},
		})
		observed[id] = admitted
	}
	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.config.PackageUpdateMinimum == minimum {
		for id, prev := range m.packageChecks {
			key := buildCanonicalStateID(id, id+"-package-updates")
			a, active := m.getActiveAlertNoLock(key)
			if observed[id] && (active || prev.interrupted != nil) {
				continue
			}
			if gap, ok := gaps[id]; ok && prev.sameReporter(gap) && !now.After(prev.expires) {
				if gap.checkedAt.After(prev.checkedAt) {
					prev.checkedAt = gap.checkedAt
				}
				if active {
					prev.interrupted = a
				}
				if prev.interrupted != nil && m.packageAlertAllowedNoLock(prev.interrupted) {
					m.packageChecks[id] = prev
					continue
				}
			}
			delete(m.packageChecks, id)
		}
		m.retirePackageAlertsNoLock(observed, &logs)
	}
}

func (m *Manager) packageAlertAllowedNoLock(a *Alert) bool {
	if !m.packageAlertsEnabledNoLock() || a.Value < float64(m.config.PackageUpdateMinimum) {
		return false
	}
	q := alertPolicyQuery{TypeKey: alertMetadataResourceType(a), ResourceID: a.ResourceID}
	if isGuestThresholdResourceType(q.TypeKey) {
		q.Guest = guestSnapshotFromAlert(a, a.ResourceID)
	}
	return m.packagePolicyAllowsNoLock(q)
}

// A nil set denotes a policy edit, not an empty inventory. Retire silently
// when permission, coverage or policy disappears. Never send a false recovery.
func (m *Manager) retirePackageAlertsNoLock(observed map[string]bool, logs *notificationPolicyDiagnostics) {
	if !packageAlertsAvailable {
		return
	}
	if observed == nil {
		for id, check := range m.packageChecks {
			if check.interrupted != nil && !m.packageAlertAllowedNoLock(check.interrupted) {
				delete(m.packageChecks, id)
			}
		}
	}
	changed := false
	for key, a := range m.activeAlerts {
		if a == nil || a.Type != packageUpdateAlert {
			continue
		}
		if observed != nil {
			if observed[a.ResourceID] {
				continue
			}
		} else if m.packageAlertAllowedNoLock(a) {
			continue
		} else {
			delete(m.packageChecks, a.ResourceID)
		}
		m.mirrorForgetAlertNoLock(a)
		m.retireActiveAlertNoLock(key, "package-evidence-or-policy-withdrawn", logs)
		changed = true
	}
	if changed {
		m.saveActiveAlertsAsync("retired package alerts")
	}
}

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

// packageUpdateCount uses the two independent observations already published
// for Software updates. A missing check cannot establish zero. A Proxmox node
// does not need an agent, and a guest never borrows the node's count.
func packageUpdateCount(r *unifiedresources.Resource, now time.Time) (int, bool) {
	if r.Status != unifiedresources.StatusOnline && r.Status != unifiedresources.StatusWarning ||
		r.Health != nil && r.Health.Verdict == unifiedresources.HealthStale {
		return 0, false
	}
	current := func(at time.Time) bool {
		return !at.IsZero() && !at.After(now) && now.Sub(at) <= 24*time.Hour
	}
	delivering := func(source unifiedresources.DataSource) bool {
		s := r.SourceStatus[source]
		return (s.Status == "" || s.Status == "online") && s.Error == ""
	}
	count, known := 0, false
	if a := r.Agent; a != nil && a.APTCheckState == "enabled" && !a.Stale && a.IdentityConflict == nil && delivering(unifiedresources.SourceAgent) {
		p := a.PackageUpdates
		if p != nil && p.Supported && p.Manager == "apt" && p.Error == "" &&
			p.PendingCount >= len(p.Packages) && current(p.CheckedAt) &&
			p.APTMetadataIssue == "" && current(p.APTRefreshMarkerAt) && !p.APTRefreshMarkerAt.After(p.CheckedAt) {
			count, known = p.PendingCount, true
		}
	}
	if p := r.Proxmox; p != nil && r.Type == unifiedresources.ResourceTypeAgent &&
		delivering(unifiedresources.SourceProxmox) && p.PendingUpdatesStatus == "checked" &&
		p.PendingUpdatesReason == "" && p.PendingUpdatesCheckedAt != nil && current(*p.PendingUpdatesCheckedAt) && p.PendingUpdates >= 0 {
		if known && count != p.PendingUpdates {
			return 0, false
		}
		return p.PendingUpdates, true
	}
	return count, known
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
	m.mu.RLock()
	enabled, minimum := m.packageAlertsEnabledNoLock(), m.config.PackageUpdateMinimum
	m.mu.RUnlock()
	if !enabled {
		return
	}

	now := time.Now()
	observed := make(map[string]bool)
	for i := range resources {
		r := &resources[i]
		switch r.Type {
		case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG:
		default:
			continue
		}
		count, known := packageUpdateCount(r, now)
		if !known {
			continue
		}
		id := unifiedresources.CanonicalResourceID(r.ID)
		if id == "" || observed[id] {
			continue
		}
		if uint64(count) < uint64(minimum) {
			m.mu.RLock()
			active := m.hasActiveAlertNoLock(buildCanonicalStateID(id, id+"-package-updates"))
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
		summary := fmt.Sprintf("%d package updates available", count)
		if count == 1 {
			summary = "1 package update available"
		}
		_, admitted := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
			Spec: spec, AlertID: buildCanonicalStateID(id, spec.ID), AlertType: packageUpdateAlert,
			ResourceID: id, ResourceName: name, Instance: instance, Node: node,
			Value: float64(count), Threshold: float64(minimum), Summary: summary, Message: name + " has " + summary,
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
		m.retirePackageAlertsNoLock(observed, &logs)
	}
}

// A nil set denotes a policy edit, not an empty inventory. Retire silently
// when permission, coverage or policy disappears. Never send a false recovery.
func (m *Manager) retirePackageAlertsNoLock(observed map[string]bool, logs *notificationPolicyDiagnostics) {
	if !packageAlertsAvailable {
		return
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
		} else if m.packageAlertsEnabledNoLock() && a.Value >= float64(m.config.PackageUpdateMinimum) {
			q := alertPolicyQuery{TypeKey: alertMetadataResourceType(a), ResourceID: a.ResourceID}
			if isGuestThresholdResourceType(q.TypeKey) {
				q.Guest = guestSnapshotFromAlert(a, a.ResourceID)
			}
			if m.packagePolicyAllowsNoLock(q) {
				continue
			}
		}
		m.mirrorForgetAlertNoLock(a)
		m.retireActiveAlertNoLock(key, "package-evidence-or-policy-withdrawn", logs)
		changed = true
	}
	if changed {
		m.saveActiveAlertsAsync("retired package alerts")
	}
}

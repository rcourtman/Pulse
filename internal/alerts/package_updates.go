package alerts

import (
	"fmt"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/featurerelease"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const packageUpdateAlert = "package-updates"

var packageAlertsAvailable = featurerelease.SoftwareUpdates()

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

// A machine can have two warnings: one for the number of updates waiting, and
// one for any security update among them.
const (
	packageUpdateSpec  = "-package-updates"
	securityUpdateSpec = "-security-updates"
)

const (
	packageCheckWindow = 24 * time.Hour
	// Debian and Ubuntu refresh their lists once a day at a random time, so two
	// refreshes can be well over a day apart.
	packageListWindow = 48 * time.Hour
	// packageAlertHold keeps a warning open while its machine can't be checked.
	// Closing it sooner would send the same warning again when it comes back.
	packageAlertHold = 72 * time.Hour
	// packageRestoreHold gives machines time to report after Pulse restarts.
	packageRestoreHold = 15 * time.Minute
	packageClockSkew   = 5 * time.Minute
)

// packageMinimumNoLock is the count that starts a warning. Zero means off.
func (m *Manager) packageMinimumNoLock(spec string) uint32 {
	switch {
	case !packageAlertsAvailable || !m.config.Enabled:
		return 0
	case spec != securityUpdateSpec:
		return m.config.PackageUpdateMinimum
	case m.config.SecurityUpdateAlerts:
		return 1
	}
	return 0
}

func packageAlertSpec(a *Alert) string {
	if strings.HasSuffix(a.ID, securityUpdateSpec) {
		return securityUpdateSpec
	}
	return packageUpdateSpec
}

// packageCheck names the agent that made a check, so that another machine's
// report never continues a warning and an older one never replaces a newer.
type packageCheck struct {
	agentID, machineID string
	checkedAt          time.Time
}

// packageCount separates two strengths of evidence. A machine that hasn't
// refreshed its lists can still show updates it hasn't installed, but it can't
// show that none are left.
type packageCount struct {
	count int
	// waiting means at least this many are waiting, so it can start a warning.
	waiting bool
	// known means the count is also complete, so it can end one.
	known bool
}

type packageObservation struct {
	updates, security packageCount
	// withdrawn means this machine no longer lets Pulse look, or Pulse can't
	// tell whose report it is.
	withdrawn bool
	// unreported means a container has no report from its node, either because
	// the node lost permission or because it hasn't reported since a restart.
	unreported bool
	check      packageCheck
}

func (o packageObservation) counted(spec string) packageCount {
	if spec == securityUpdateSpec {
		return o.security
	}
	return o.updates
}

// observePackageUpdates reads what a machine, its Proxmox node or the agent on
// that node last found. A guest never borrows a node's own count.
func observePackageUpdates(r *unifiedresources.Resource, now time.Time) packageObservation {
	var result packageObservation
	a := r.Agent
	if a != nil {
		result.check = packageCheck{agentID: a.AgentID, machineID: a.MachineID}
		result.withdrawn = a.APTCheckState != "enabled" || a.IdentityConflict != nil
	}
	if r.Status != unifiedresources.StatusOnline && r.Status != unifiedresources.StatusWarning ||
		r.Health != nil && r.Health.Verdict == unifiedresources.HealthStale {
		return result
	}
	within := func(at time.Time, window time.Duration) bool {
		return !at.IsZero() && !at.After(now.Add(packageClockSkew)) && now.Sub(at) <= window
	}
	delivering := func(source unifiedresources.DataSource) bool {
		s := r.SourceStatus[source]
		return (s.Status == "" || s.Status == "online") && s.Error == ""
	}
	count := func(p *unifiedresources.AgentPackageUpdateMeta, listsCurrent bool) {
		if p.Error != "" || p.PendingCount < len(p.Packages) {
			return
		}
		security := 0
		for _, pkg := range p.Packages {
			if pkg.Security {
				security++
			}
		}
		result.updates = packageCount{p.PendingCount, p.PendingCount > 0, listsCurrent}
		// Versions can be left out of a long report.
		result.security = packageCount{security, security > 0, listsCurrent && len(p.Packages) == p.PendingCount}
	}
	usable := func(p *unifiedresources.AgentPackageUpdateMeta) bool {
		return p != nil && p.Supported && p.Manager == "apt" && within(p.CheckedAt, packageCheckWindow)
	}
	if a != nil && !result.withdrawn && !a.Stale && delivering(unifiedresources.SourceAgent) {
		if p := a.PackageUpdates; usable(p) {
			result.check.checkedAt = p.CheckedAt
			count(p, !p.StaleLists && p.APTMetadataIssue == "" && within(p.APTRefreshMarkerAt, packageListWindow) && !p.APTRefreshMarkerAt.After(p.CheckedAt))
		}
	}
	p := r.Proxmox
	if p == nil {
		return result
	}
	switch r.Type {
	case unifiedresources.ResourceTypeSystemContainer:
		// The node's agent looks inside its containers. An agent that runs in
		// the container itself knows better.
		result.unreported = a == nil && p.PackageUpdates == nil
		if a == nil && usable(p.PackageUpdates) {
			result.check.checkedAt = p.PackageUpdates.CheckedAt
			count(p.PackageUpdates, !p.PackageUpdates.StaleLists)
		}
	case unifiedresources.ResourceTypeAgent:
		// Proxmox also counts updates that need a new package, which the agent
		// leaves out. Its number is the one shown where the node is updated.
		if delivering(unifiedresources.SourceProxmox) && p.PendingUpdatesStatus == "checked" &&
			p.PendingUpdatesReason == "" && p.PendingUpdatesCheckedAt != nil &&
			within(*p.PendingUpdatesCheckedAt, packageCheckWindow) && p.PendingUpdates >= 0 {
			result.updates = packageCount{p.PendingUpdates, p.PendingUpdates > 0, true}
		}
	}
	return result
}

func (c packageCheck) sameReporter(other packageCheck) bool {
	return c.agentID == other.agentID && c.machineID == other.machineID
}

// preparePackageCheckNoLock runs under the evaluator lock, after the policy has
// admitted the check. It reports false for one that is older than the last.
func (m *Manager) preparePackageCheckNoLock(id string, next packageCheck, logs *notificationPolicyDiagnostics) bool {
	prev, tracked := m.packageChecks[id]
	switch {
	case tracked && !prev.sameReporter(next):
		for _, spec := range []string{packageUpdateSpec, securityUpdateSpec} {
			key := buildCanonicalStateID(id, id+spec)
			if a, active := m.getActiveAlertNoLock(key); active {
				m.mirrorForgetAlertNoLock(a)
				m.retireActiveAlertNoLock(key, "package-reporter-changed", logs)
				m.saveActiveAlertsAsync("retired package alert")
			}
		}
	case tracked && next.checkedAt.IsZero():
		// Proxmox counted these updates. The agent's last check still stands.
		return true
	case tracked && next.checkedAt.Before(prev.checkedAt):
		return false
	}
	if m.packageChecks == nil {
		m.packageChecks = make(map[string]packageCheck)
	}
	m.packageChecks[id] = next
	return true
}

func packageUpdateText(spec, name string, count int, minimum uint32) (string, string) {
	noun := "package update"
	if spec == securityUpdateSpec {
		noun = "security update"
	}
	if count != 1 {
		noun += "s"
	}
	if spec == securityUpdateSpec {
		if count == 0 {
			return name + " has no security updates waiting", "No security updates waiting"
		}
		summary := fmt.Sprintf("%d %s waiting", count, noun)
		return name + " has " + summary, summary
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

func packagePolicy(r *unifiedresources.Resource, id string) (alertPolicyQuery, string, string) {
	node := unifiedResourceAlertNode(*r)
	q := alertPolicyQuery{TypeKey: string(r.Type), ResourceID: id}
	instance := unifiedResourceAlertInstance(*r, q.TypeKey)
	if p := r.Proxmox; p != nil {
		instance = p.Instance
		if r.Type == unifiedresources.ResourceTypeAgent {
			q.TypeKey = "node"
		}
	}
	if isGuestThresholdResourceType(q.TypeKey) {
		guest := guestSnapshotFromIdentity(id, r.Name, node, instance, q.TypeKey, string(r.Status))
		if r.Proxmox != nil {
			guest.VMID = r.Proxmox.VMID
		}
		guest.Tags = r.Tags
		q.Guest = guest
	}
	return q, node, instance
}

type packageSource struct {
	resource *unifiedresources.Resource
	id       string
	packageObservation
}

// Choose an occurrence per warning, not per report. A shorter list can
// still have more security updates. Never sum overlapping inventories.
func (m *Manager) linkedPackageSource(agent, guest packageSource, spec string, minimum uint32) packageSource {
	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	allowed := func(s packageSource) bool {
		q, _, _ := packagePolicy(s.resource, s.id)
		return !s.withdrawn && m.packagePolicyAllowsNoLock(q)
	}
	if !allowed(agent) {
		return guest
	}
	if !allowed(guest) {
		return agent
	}

	// Keep each clock independent. A delayed peer cannot provide recovery.
	current := func(s packageSource) packageCount {
		if !m.preparePackageCheckNoLock(s.id, s.check, &logs) {
			return packageCount{}
		}
		return s.counted(spec)
	}
	a, g := current(agent), current(guest)
	active := func(s packageSource) bool {
		return m.hasActiveAlertNoLock(buildCanonicalStateID(s.id, s.id+spec))
	}
	// Prefer the agent on a tie, but keep an existing warning (including
	// its acknowledgement) on its original resource across alternating polls.
	owner := agent
	if !active(agent) && (active(guest) || uint64(a.count) < uint64(minimum) && uint64(g.count) >= uint64(minimum)) {
		owner = guest
	}
	count := a
	if g.count > a.count {
		count = g
	}
	count.known = a.known && g.known
	if spec == securityUpdateSpec {
		owner.security = count
	} else {
		owner.updates = count
	}
	return owner
}

// SyncPackageUpdateAlerts consumes a complete registry generation. Only a
// complete count below the minimum produces a recovery event.
func (m *Manager) SyncPackageUpdateAlerts(resources []unifiedresources.Resource) {
	if !packageAlertsAvailable {
		return
	}
	m.packageSyncMu.Lock()
	defer m.packageSyncMu.Unlock()
	now := time.Now()
	if m.packageSyncStarted.IsZero() {
		m.packageSyncStarted = now
	}
	minimums := make(map[string]uint32, 2)
	m.mu.RLock()
	for _, spec := range []string{packageUpdateSpec, securityUpdateSpec} {
		if minimum := m.packageMinimumNoLock(spec); minimum > 0 {
			minimums[spec] = minimum
		}
	}
	m.mu.RUnlock()
	if len(minimums) == 0 {
		return
	}

	// An agent inside a guest reports as a machine of its own, and the warning
	// belongs to that machine.
	covered := make(map[string]int)
	containers := make(map[string]*unifiedresources.Resource)
	for i := range resources {
		r := &resources[i]
		if r.Type == unifiedresources.ResourceTypeSystemContainer && r.Agent == nil && r.Proxmox != nil && r.Proxmox.PackageUpdates != nil && r.Proxmox.SourceID != "" {
			containers[r.Proxmox.SourceID] = r
		}
		if a := resources[i].Agent; a != nil && resources[i].Type == unifiedresources.ResourceTypeAgent {
			covered[a.LinkedVMID]++
			covered[a.LinkedContainerID]++
		}
	}
	delete(covered, "")

	evaluated := make(map[string]bool)
	duplicateKeys := make(map[string]bool)
	seen := make(map[string]packageObservation)
	for i := range resources {
		r := &resources[i]
		switch r.Type {
		case unifiedresources.ResourceTypeAgent, unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer, unifiedresources.ResourceTypePBS, unifiedresources.ResourceTypePMG:
		default:
			continue
		}
		if r.Type != unifiedresources.ResourceTypeAgent && r.Proxmox != nil && covered[r.Proxmox.SourceID] > 0 {
			continue
		}
		id := unifiedresources.CanonicalResourceID(r.ID)
		if _, duplicate := seen[id]; id == "" || duplicate {
			continue
		}
		observation := observePackageUpdates(r, now)
		seen[id] = observation
		var guest packageSource
		if r.Type == unifiedresources.ResourceTypeAgent && r.Agent != nil {
			if ct := containers[r.Agent.LinkedContainerID]; ct != nil && covered[r.Agent.LinkedContainerID] == 1 {
				if cid := unifiedresources.CanonicalResourceID(ct.ID); cid != "" && cid != id {
					guest = packageSource{ct, cid, observePackageUpdates(ct, now)}
					seen[cid] = guest.packageObservation
				}
			}
		}
		for spec, minimum := range minimums {
			src := packageSource{r, id, observation}
			if guest.resource != nil {
				src = m.linkedPackageSource(src, guest, spec, minimum)
				other := guest.id
				if src.id == guest.id {
					other = id
				}
				duplicateKeys[buildCanonicalStateID(other, other+spec)] = true
			}
			key := buildCanonicalStateID(src.id, src.id+spec)
			if m.evaluatePackageUpdates(src.resource, src.id, spec, minimum, src.packageObservation, now) {
				evaluated[key] = true
			}
		}
	}

	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.retirePackageAlertsNoLock("package-evidence-withdrawn", &logs, func(key string, a *Alert) (keep bool) {
		if evaluated[key] {
			return true
		}
		defer func() {
			if keep {
				// The daily cleanup would otherwise drop one somebody has
				// acknowledged, and it would come back with the machine.
				a.HeldAt = now
			}
		}()
		if duplicateKeys[key] || !m.packageAlertAllowedNoLock(a) || now.Sub(a.LastSeen) > packageAlertHold {
			return false
		}
		previous, tracked := m.packageChecks[a.ResourceID]
		observation, present := seen[a.ResourceID]
		if !present || observation.unreported {
			// After a restart, a machine isn't listed until it reports again.
			return !tracked && now.Sub(m.packageSyncStarted) < packageRestoreHold
		}
		hasReporter := observation.check.agentID != "" || observation.check.machineID != ""
		return !(observation.withdrawn && !observation.updates.known) &&
			!(tracked && hasReporter && !previous.sameReporter(observation.check))
	})
	for id := range m.packageChecks {
		if _, present := seen[id]; !present {
			delete(m.packageChecks, id)
		}
	}
}

// evaluatePackageUpdates reports whether the count was good enough to decide on.
func (m *Manager) evaluatePackageUpdates(r *unifiedresources.Resource, id, spec string, minimum uint32, observation packageObservation, now time.Time) bool {
	counted := observation.counted(spec)
	count := counted.count
	if uint64(count) < uint64(minimum) {
		if !counted.known {
			return false
		}
		m.mu.RLock()
		active := m.hasActiveAlertNoLock(buildCanonicalStateID(id, id+spec))
		m.mu.RUnlock()
		if !active {
			return false
		}
	} else if !counted.waiting {
		return false
	}
	name := unifiedResourceAlertName(*r)
	q, node, instance := packagePolicy(r, id)
	meta := map[string]any{"resourceType": q.TypeKey}
	if guest, ok := q.Guest.(guestSnapshot); ok {
		meta["guestVmid"] = guest.VMID
		meta["tags"] = append([]string(nil), r.Tags...)
	}
	alertSpec, err := buildCanonicalSeverityThresholdSpec(id+spec, id, name, r.Type, packageUpdateAlert, float64(minimum), 0, false)
	if err != nil {
		return false
	}
	message, summary := packageUpdateText(spec, name, count, minimum)
	_, admitted := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: alertSpec, AlertID: buildCanonicalStateID(id, alertSpec.ID), AlertType: packageUpdateAlert,
		ResourceID: id, ResourceName: name, Instance: instance, Node: node,
		Value: float64(count), Threshold: float64(minimum), Summary: summary, Message: message, PackageCheck: &observation.check,
		Metadata: meta, AddToHistory: true, AddToRecent: true, RateLimit: true,
		PolicyDisabledNoLock: func() bool {
			return m.packageMinimumNoLock(spec) != minimum || !m.packagePolicyAllowsNoLock(q)
		},
		Evidence: alertspecs.AlertEvidence{ObservedAt: now, SeverityThreshold: &alertspecs.SeverityThresholdEvidence{
			Metric: packageUpdateAlert, Direction: alertspecs.ThresholdDirectionAbove, Observed: float64(count),
		}},
	})
	return admitted
}

func (m *Manager) packageAlertAllowedNoLock(a *Alert) bool {
	minimum := m.packageMinimumNoLock(packageAlertSpec(a))
	if minimum == 0 || a.Value < float64(minimum) {
		return false
	}
	q := alertPolicyQuery{TypeKey: alertMetadataResourceType(a), ResourceID: a.ResourceID}
	if isGuestThresholdResourceType(q.TypeKey) {
		q.Guest = guestSnapshotFromAlert(a, a.ResourceID)
	}
	return m.packagePolicyAllowsNoLock(q)
}

// retirePackageAlertsNoLock silently closes the warnings that keep turns down.
// Losing permission, coverage or a policy is not a recovery.
func (m *Manager) retirePackageAlertsNoLock(reason string, logs *notificationPolicyDiagnostics, keep func(string, *Alert) bool) {
	if !packageAlertsAvailable {
		return
	}
	changed := false
	for key, a := range m.activeAlerts {
		if a == nil || a.Type != packageUpdateAlert || keep(key, a) {
			continue
		}
		m.mirrorForgetAlertNoLock(a)
		m.retireActiveAlertNoLock(key, reason, logs)
		changed = true
	}
	if changed {
		m.saveActiveAlertsAsync("retired package alerts")
	}
}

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

func (c packageCheck) hasReporter() bool {
	return c.agentID != "" || c.machineID != ""
}

// preparePackageCheckNoLock runs under the evaluator lock, after the policy has
// admitted the check. It reports false for one that is older than the last.
func (m *Manager) preparePackageCheckNoLock(id string, next packageCheck, logs *notificationPolicyDiagnostics) bool {
	if !next.hasReporter() && next.checkedAt.IsZero() {
		// Proxmox counted these, and its agent has not reported yet, as after a
		// restart. That is no other reporter.
		return true
	}
	prev, tracked := m.packageChecks[id]
	switch {
	case tracked && !prev.sameReporter(next):
		for _, spec := range []string{packageUpdateSpec, securityUpdateSpec} {
			key := buildCanonicalStateID(id, id+spec)
			if _, active := m.getActiveAlertNoLock(key); active {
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

type packageEval struct {
	id               string
	resourceName     string
	resourceType     unifiedresources.ResourceType
	resourceTypeKey  string
	node             string
	instance         string
	policyResource   *unifiedresources.Resource
	policyID         string
	linkedSourceID   string
	observation      packageObservation
	skipPackageCheck bool
}

func (s packageSource) toEval(linkedSourceID string) packageEval {
	q, node, instance := packagePolicy(s.resource, s.id)
	return packageEval{
		id:              s.id,
		resourceName:    unifiedResourceAlertName(*s.resource),
		resourceType:    s.resource.Type,
		resourceTypeKey: q.TypeKey,
		node:            node,
		instance:        instance,
		policyResource:  s.resource,
		policyID:        s.id,
		linkedSourceID:  linkedSourceID,
		observation:     s.packageObservation,
	}
}

func alertBackedEval(a *Alert, guest packageSource, obs packageObservation, linkedSourceID string) packageEval {
	_, gNode, gInstance := packagePolicy(guest.resource, guest.id)
	typeKey := alertMetadataResourceType(a)
	if typeKey == "" {
		typeKey = string(unifiedresources.ResourceTypeAgent)
	}
	node, instance := a.Node, a.Instance
	if node == "" {
		node = gNode
	}
	if instance == "" {
		instance = gInstance
	}
	return packageEval{
		id:               a.ResourceID,
		resourceName:     a.ResourceName,
		resourceType:     unifiedresources.ResourceType(typeKey),
		resourceTypeKey:  typeKey,
		node:             node,
		instance:         instance,
		policyResource:   guest.resource,
		policyID:         guest.id,
		linkedSourceID:   linkedSourceID,
		observation:      obs,
		skipPackageCheck: true,
	}
}

func withPackageCount(obs packageObservation, spec string, count packageCount) packageObservation {
	if spec == securityUpdateSpec {
		obs.security = count
	} else {
		obs.updates = count
	}
	return obs
}

func (m *Manager) activeLinkedPackageAlertNoLock(sourceID, spec string, excludeKeys ...string) *Alert {
	if sourceID == "" {
		return nil
	}
	var best *Alert
	for key, a := range m.activeAlerts {
		if a == nil || a.Type != packageUpdateAlert || packageAlertSpec(a) != spec {
			continue
		}
		if alertMetadataString(a, "linkedContainerSourceId") != sourceID {
			continue
		}
		excluded := false
		for _, ex := range excludeKeys {
			if key == ex {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		if best == nil || a.StartTime.Before(best.StartTime) || (a.StartTime.Equal(best.StartTime) && a.ID < best.ID) {
			best = a
		}
	}
	return best
}

// Choose an occurrence per warning, not per report. A shorter list can
// still have more security updates. Never sum overlapping inventories.
func (m *Manager) linkedPackageEval(agent, guest packageSource, spec string, minimum uint32) (eval packageEval, dupKeys []string, holdKey string) {
	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	allowed := func(s packageSource) bool {
		q, _, _ := packagePolicy(s.resource, s.id)
		return !s.withdrawn && m.packagePolicyAllowsNoLock(q)
	}
	agentAllowed, guestAllowed := allowed(agent), allowed(guest)
	agentKey := buildCanonicalStateID(agent.id, agent.id+spec)
	guestKey := buildCanonicalStateID(guest.id, guest.id+spec)
	linkedSourceID := ""
	if guest.resource.Proxmox != nil {
		linkedSourceID = strings.TrimSpace(guest.resource.Proxmox.SourceID)
	}
	if !agentAllowed && !guestAllowed {
		retire := []string{agentKey, guestKey}
		if prev := m.activeLinkedPackageAlertNoLock(linkedSourceID, spec, agentKey, guestKey); prev != nil {
			retire = append(retire, prev.ID)
		}
		return packageEval{}, retire, ""
	}

	// Keep each clock independent. A delayed peer cannot provide recovery.
	current := func(s packageSource) packageCount {
		if !m.preparePackageCheckNoLock(s.id, s.check, &logs) {
			return packageCount{}
		}
		return s.counted(spec)
	}

	if agentAllowed && !guestAllowed {
		a := current(agent)
		eval = agent.toEval(linkedSourceID)
		eval.observation = withPackageCount(agent.packageObservation, spec, a)
		eval.skipPackageCheck = true
		return eval, []string{guestKey}, ""
	}
	if !agentAllowed && guestAllowed {
		g := current(guest)
		guestObs := withPackageCount(guest.packageObservation, spec, g)
		if existing, active := m.getActiveAlertNoLock(agentKey); active && !m.hasActiveAlertNoLock(guestKey) {
			eval = agent.toEval(linkedSourceID)
			eval.policyResource, eval.policyID = guest.resource, guest.id
			eval.observation = guestObs
			eval.skipPackageCheck = true
			if !guest.unreported && existing.Value >= float64(minimum) {
				holdKey = agentKey
			}
			return eval, []string{guestKey}, holdKey
		}
		if prev := m.activeLinkedPackageAlertNoLock(linkedSourceID, spec, agentKey, guestKey); prev != nil && !m.hasActiveAlertNoLock(guestKey) {
			eval = alertBackedEval(prev, guest, guestObs, linkedSourceID)
			if !guest.unreported && prev.Value >= float64(minimum) {
				holdKey = prev.ID
			}
			return eval, []string{agentKey, guestKey}, holdKey
		}
		eval = guest.toEval("")
		eval.observation = guestObs
		eval.skipPackageCheck = true
		return eval, []string{agentKey}, ""
	}

	a, g := current(agent), current(guest)
	count := a
	if g.count > a.count {
		count = g
	}
	count.known = a.known && g.known

	agentActive := m.hasActiveAlertNoLock(agentKey)
	guestActive := m.hasActiveAlertNoLock(guestKey)
	if !agentActive && !guestActive {
		if prev := m.activeLinkedPackageAlertNoLock(linkedSourceID, spec, agentKey, guestKey); prev != nil {
			obs := withPackageCount(guest.packageObservation, spec, count)
			eval = alertBackedEval(prev, guest, obs, linkedSourceID)
			if prev.Value >= float64(minimum) {
				holdKey = prev.ID
			}
			return eval, []string{agentKey, guestKey}, holdKey
		}
	}

	// Prefer the agent on a tie, but keep an existing warning (including
	// its acknowledgement) on its original resource across alternating polls.
	owner := agent
	otherKey := guestKey
	ownerLinked := linkedSourceID
	if !agentActive && (guestActive || uint64(a.count) < uint64(minimum) && uint64(g.count) >= uint64(minimum)) {
		owner = guest
		otherKey = agentKey
		ownerLinked = ""
	}
	eval = owner.toEval(ownerLinked)
	eval.observation = withPackageCount(owner.packageObservation, spec, count)
	eval.skipPackageCheck = true
	return eval, []string{otherKey}, ""
}

func (m *Manager) unlinkedContainerEval(guest packageSource, spec string, minimum uint32) (eval packageEval, holdKey, retireKey string, handled bool) {
	if guest.resource.Type != unifiedresources.ResourceTypeSystemContainer || guest.resource.Agent != nil || guest.resource.Proxmox == nil {
		return packageEval{}, "", "", false
	}
	sourceID := strings.TrimSpace(guest.resource.Proxmox.SourceID)
	if sourceID == "" {
		return packageEval{}, "", "", false
	}
	var logs notificationPolicyDiagnostics
	defer logs.emit()
	m.mu.Lock()
	defer m.mu.Unlock()
	guestKey := buildCanonicalStateID(guest.id, guest.id+spec)
	if m.hasActiveAlertNoLock(guestKey) {
		return packageEval{}, "", "", false
	}
	prev := m.activeLinkedPackageAlertNoLock(sourceID, spec, guestKey)
	if prev == nil {
		return packageEval{}, "", "", false
	}
	q, _, _ := packagePolicy(guest.resource, guest.id)
	if guest.withdrawn || !m.packagePolicyAllowsNoLock(q) {
		return packageEval{}, "", prev.ID, true
	}
	if guest.unreported || guest.resource.Proxmox.PackageUpdates == nil {
		return packageEval{}, "", "", true
	}
	var g packageCount
	if m.preparePackageCheckNoLock(guest.id, guest.check, &logs) {
		g = guest.counted(spec)
	}
	eval = alertBackedEval(prev, guest, withPackageCount(guest.packageObservation, spec, g), sourceID)
	if prev.Value >= float64(minimum) {
		holdKey = prev.ID
	}
	return eval, holdKey, "", true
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
	heldByLinkedGuest := make(map[string]bool)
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
		linkedSourceID := ""
		if r.Type == unifiedresources.ResourceTypeAgent && r.Agent != nil {
			linkedSourceID = strings.TrimSpace(r.Agent.LinkedContainerID)
			if ct := containers[linkedSourceID]; ct != nil && covered[linkedSourceID] == 1 {
				if cid := unifiedresources.CanonicalResourceID(ct.ID); cid != "" && cid != id {
					guest = packageSource{ct, cid, observePackageUpdates(ct, now)}
					seen[cid] = guest.packageObservation
				}
			}
		}
		for spec, minimum := range minimums {
			src := packageSource{r, id, observation}
			var ev packageEval
			var holdKey string
			switch {
			case guest.resource != nil:
				var dups []string
				ev, dups, holdKey = m.linkedPackageEval(src, guest, spec, minimum)
				for _, dup := range dups {
					duplicateKeys[dup] = true
				}
			default:
				var retireKey string
				var handled bool
				ev, holdKey, retireKey, handled = m.unlinkedContainerEval(src, spec, minimum)
				if retireKey != "" {
					duplicateKeys[retireKey] = true
				}
				if !handled {
					ev = src.toEval(linkedSourceID)
				}
			}
			if holdKey != "" {
				heldByLinkedGuest[holdKey] = true
			}
			if ev.id == "" {
				continue
			}
			key := buildCanonicalStateID(ev.id, ev.id+spec)
			if m.evaluatePackageUpdates(ev, spec, minimum, now) {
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
		if duplicateKeys[key] || now.Sub(a.LastSeen) > packageAlertHold {
			return false
		}
		if heldByLinkedGuest[key] {
			return true
		}
		if !m.packageAlertAllowedNoLock(a) {
			return false
		}
		previous, tracked := m.packageChecks[a.ResourceID]
		observation, present := seen[a.ResourceID]
		if !present || observation.unreported {
			// After a restart, a machine isn't listed until it reports again.
			return !tracked && now.Sub(m.packageSyncStarted) < packageRestoreHold
		}
		return !(observation.withdrawn && !observation.updates.known) &&
			!(tracked && observation.check.hasReporter() && !previous.sameReporter(observation.check))
	})
	for id := range m.packageChecks {
		if _, present := seen[id]; !present {
			delete(m.packageChecks, id)
		}
	}
}

// evaluatePackageUpdates reports whether the count was good enough to decide on.
func (m *Manager) evaluatePackageUpdates(ev packageEval, spec string, minimum uint32, now time.Time) bool {
	counted := ev.observation.counted(spec)
	count := counted.count
	if uint64(count) < uint64(minimum) {
		if !counted.known {
			return false
		}
		m.mu.RLock()
		active := m.hasActiveAlertNoLock(buildCanonicalStateID(ev.id, ev.id+spec))
		m.mu.RUnlock()
		if !active {
			return false
		}
	} else if !counted.waiting {
		return false
	}
	q, _, _ := packagePolicy(ev.policyResource, ev.policyID)
	meta := map[string]any{"resourceType": ev.resourceTypeKey}
	if guest, ok := q.Guest.(guestSnapshot); ok && ev.policyID == ev.id {
		meta["guestVmid"] = guest.VMID
		meta["tags"] = append([]string(nil), ev.policyResource.Tags...)
	}
	if ev.linkedSourceID != "" {
		meta["linkedContainerSourceId"] = ev.linkedSourceID
	}
	alertSpec, err := buildCanonicalSeverityThresholdSpec(ev.id+spec, ev.id, ev.resourceName, ev.resourceType, packageUpdateAlert, float64(minimum), 0, false)
	if err != nil {
		return false
	}
	var pkgCheck *packageCheck
	if !ev.skipPackageCheck {
		pkgCheck = &ev.observation.check
	}
	message, summary := packageUpdateText(spec, ev.resourceName, count, minimum)
	_, admitted := m.evaluateCanonicalStatefulAlert(canonicalStatefulAlertParams{
		Spec: alertSpec, AlertID: buildCanonicalStateID(ev.id, alertSpec.ID), AlertType: packageUpdateAlert,
		ResourceID: ev.id, ResourceName: ev.resourceName, Instance: ev.instance, Node: ev.node,
		Value: float64(count), Threshold: float64(minimum), Summary: summary, Message: message, PackageCheck: pkgCheck,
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
		m.retireActiveAlertNoLock(key, reason, logs)
		changed = true
	}
	if changed {
		m.saveActiveAlertsAsync("retired package alerts")
	}
}

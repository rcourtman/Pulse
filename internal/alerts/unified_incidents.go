package alerts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts/eventlog"
	"strconv"
	"strings"
	"time"

	alertspecs "github.com/rcourtman/pulse-go-rewrite/internal/alerts/specs"
	"github.com/rcourtman/pulse-go-rewrite/internal/operationaltrust"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

const unifiedIncidentAlertPrefix = "unified-incident-"

// SyncUnifiedResourceIncidents mirrors canonical unified-resource incidents into
// the live alert manager so provider-native storage incidents participate in the
// standard alert pipeline.
func (m *Manager) SyncUnifiedResourceIncidents(resources []unifiedresources.Resource) {
	if m == nil {
		return
	}

	desired := make(map[string]*Alert)
	observedConditions := make(map[string]struct{})
	resourcesByID := make(map[string]unifiedresources.Resource, len(resources))
	for _, resource := range resources {
		canonical := resource
		canonical.ID = unifiedresources.CanonicalResourceID(resource.ID)
		canonical.Type = unifiedresources.CanonicalResourceType(resource.Type)
		if canonical.ParentID != nil {
			parentID := unifiedresources.CanonicalResourceID(strings.TrimSpace(*canonical.ParentID))
			if parentID == "" {
				canonical.ParentID = nil
			} else {
				canonical.ParentID = &parentID
			}
		}
		resourcesByID[canonical.ID] = canonical
	}
	canonicalSpecs := alertspecs.BuildUnifiedResourceAlertSpecs(resources)
	providerSpecsByResource := make(map[string][]alertspecs.ResourceAlertSpec, len(canonicalSpecs))
	for _, spec := range canonicalSpecs {
		if spec.Kind != alertspecs.AlertSpecKindProviderIncident {
			continue
		}
		providerSpecsByResource[spec.ResourceID] = append(providerSpecsByResource[spec.ResourceID], spec)
	}

	type incidentCandidate struct {
		storageKey string
		resource   unifiedresources.Resource
		incident   unifiedresources.ResourceIncident
		spec       alertspecs.ResourceAlertSpec
		alert      *Alert
	}
	now := m.now()
	candidates := make([]incidentCandidate, 0, len(canonicalSpecs))
	for _, spec := range canonicalSpecs {
		if spec.Kind != alertspecs.AlertSpecKindProviderIncident {
			continue
		}
		resource, ok := resourcesByID[spec.ResourceID]
		if !ok || !resourceSupportsUnifiedIncidentAlerts(resource) {
			continue
		}
		incident, ok := incidentForProviderSpec(resource, spec)
		if !ok {
			continue
		}
		level, ok := alertLevelFromCanonicalSeverity(spec.Severity)
		if !ok {
			continue
		}
		// TrueNAS informational conditions remain visible on the resource,
		// but do not require acknowledgement as actionable incidents. NOTICE
		// shares the monitor risk level but remains notification-worthy.
		if strings.EqualFold(strings.TrimSpace(incident.Provider), "truenas") && level == AlertLevelInfo &&
			!strings.EqualFold(strings.TrimSpace(incident.NativeSeverity), "NOTICE") {
			continue
		}
		alert := unifiedIncidentAlert(resource, incident, level, now)
		applyCanonicalIdentity(alert, spec.ID, string(spec.Kind))
		storageKey := canonicalTrackingKeyForSpec(spec, alert.ID)
		candidates = append(candidates, incidentCandidate{
			storageKey: storageKey, resource: resource, incident: incident, spec: spec, alert: alert,
		})
	}

	var clearedIDs []string
	var historyLogs []alertHistoryWriteDiagnostic
	var preservationLogs []alertStatePreservationDiagnostic
	var dispatchLogs notificationPolicyDiagnostics
	m.mu.Lock()
	defer func() {
		m.mu.Unlock()
		// Keep reconciliation atomic without making peer evaluation wait for
		// these diagnostics to be written.
		dispatchLogs.emit()
		for _, id := range clearedIDs {
			logClearedAlert(id)
		}
		for _, diagnostic := range preservationLogs {
			diagnostic.emit()
		}
		for _, diagnostic := range historyLogs {
			diagnostic.emit()
		}
	}()
	enabled := m.config.Enabled
	eligibleConditions := make(map[string]struct{}, len(candidates))
	var pendingMetaByKey map[string]unifiedIncidentPendingMeta
	if enabled {
		for _, c := range candidates {
			observedConditions[c.storageKey] = struct{}{}
			// PBS capacity is evaluated by CheckStorageWithCapacityTrend using
			// storage defaults, aliases, overrides and hysteresis. Keep the
			// condition observed so pre-upgrade duplicates retire as a policy
			// change without claiming that datastore health recovered.
			if strings.EqualFold(strings.TrimSpace(c.incident.Provider), "pulse") &&
				c.incident.Code == "capacity_runway_low" &&
				(c.resource.Type == unifiedresources.ResourceTypePBS ||
					(c.resource.Type == unifiedresources.ResourceTypeStorage && c.resource.Storage != nil &&
						c.resource.Storage.Platform == "pbs" && c.resource.Storage.Type == "pbs-datastore")) {
				continue
			}
			if m.unifiedIncidentDisabledByPolicyNoLock(c.resource, c.incident, c.alert) ||
				shouldSuppressCanonicalUnifiedIncidentSpec(c.spec, providerSpecsByResource) {
				continue
			}
			if len(c.spec.SuppressionKeys) > 0 {
				if c.alert.Metadata == nil {
					c.alert.Metadata = map[string]interface{}{}
				}
				c.alert.Metadata["canonicalSuppressionKeys"] = append([]string(nil), c.spec.SuppressionKeys...)
			}
			eligibleConditions[c.storageKey] = struct{}{}
			desired[c.storageKey] = c.alert
			if alertMetadataInt(c.alert, "confirmationsRequired") > 1 {
				if pendingMetaByKey == nil {
					pendingMetaByKey = make(map[string]unifiedIncidentPendingMeta)
				}
				typeKey, _ := unifiedIncidentPolicyTypeKey(c.resource, c.incident.Provider)
				pendingMetaByKey[c.storageKey] = unifiedIncidentPendingMeta{
					resourceID:     c.resource.ID,
					typeKey:        typeKey,
					isAvailability: c.incident.Provider == string(unifiedresources.SourceAvailability),
				}
			}
		}
	}
	clearIncident := func(storageKey string) {
		if publicID, cleared := m.resolveActiveAlertNoLock(storageKey); cleared {
			clearedIDs = append(clearedIDs, publicID)
		}
	}

	// Availability failure thresholds establish that an incident exists;
	// intent grace is a second, operator-controlled gate before activation.
	// Track observed keys separately so a pending incident is not mistaken for
	// a cleared condition when it is intentionally removed from desired.
	observedAvailability := make(map[string]struct{})
	intentStateChanged := false
	for storageKey, alert := range desired {
		if !isAvailabilityIncidentAlert(alert) {
			continue
		}
		observedAvailability[storageKey] = struct{}{}
		if existing, exists := m.getActiveAlertNoLock(storageKey); exists && existing != nil {
			if _, pending := m.intentPending[storageKey]; pending {
				m.clearIntentPendingNoLock(storageKey)
				intentStateChanged = true
			}
			continue
		}

		decision := m.evaluateIntentNoLock(alert.ResourceID, alertMetadataString(alert, "resourceType"), string(AlertIntentSignalAvailability), storageKey, alert.LastSeen, true, BackupIntentContext{})
		intentStateChanged = intentStateChanged || decision.StateChanged
		if decision.Effective.Explicit && !decision.ShouldActivate {
			delete(desired, storageKey)
			continue
		}
		if pending, ok := m.intentPending[storageKey]; ok && !pending.FirstMatchedAt.IsZero() {
			alert.StartTime = pending.FirstMatchedAt
		}
		if _, ok := m.intentPending[storageKey]; ok {
			m.clearIntentPendingNoLock(storageKey)
			intentStateChanged = true
		}
	}
	for storageKey, pending := range m.intentPending {
		if pending.Signal != string(AlertIntentSignalAvailability) {
			continue
		}
		if _, observed := observedAvailability[storageKey]; observed {
			continue
		}
		m.clearIntentPendingNoLock(storageKey)
		intentStateChanged = true
	}
	if intentStateChanged {
		m.saveActiveAlertsAsync("availability intent state")
	}

	for storageKey, alert := range desired {
		if existing, exists := m.getActiveAlertNoLock(storageKey); exists && existing != nil {
			m.clearUnifiedIncidentPendingNoLock(storageKey)
			delete(m.unifiedIncidentRecoveries, storageKey)
			continue
		}
		nodeNotReady := alertMetadataString(alert, "incidentCode") == unifiedresources.KubernetesNodeNotReadyIncidentCode
		if nodeNotReady && m.nodeNotReadyExplainedNoLock(resourcesByID[unifiedresources.CanonicalResourceID(alert.ResourceID)]) {
			m.clearUnifiedIncidentPendingNoLock(storageKey)
			delete(desired, storageKey)
			continue
		}
		required := alertMetadataInt(alert, "confirmationsRequired")
		if required <= 1 {
			continue
		}
		if _, ok := m.unifiedIncidentFirstSeen[storageKey]; !ok {
			m.unifiedIncidentFirstSeen[storageKey] = alert.StartTime
		}
		if meta, ok := pendingMetaByKey[storageKey]; ok {
			if m.unifiedIncidentPendingMeta == nil {
				m.unifiedIncidentPendingMeta = make(map[string]unifiedIncidentPendingMeta)
			}
			m.unifiedIncidentPendingMeta[storageKey] = meta
		}
		m.unifiedIncidentConfirmations[storageKey]++
		if m.unifiedIncidentConfirmations[storageKey] < required ||
			nodeNotReady && alert.LastSeen.Sub(m.unifiedIncidentFirstSeen[storageKey]) < kubernetesNotReadyGrace {
			delete(desired, storageKey)
			continue
		}
		if firstSeen := m.unifiedIncidentFirstSeen[storageKey]; !firstSeen.IsZero() {
			alert.StartTime = firstSeen
		}
		m.clearUnifiedIncidentPendingNoLock(storageKey)
	}
	for storageKey := range m.unifiedIncidentConfirmations {
		if _, eligible := eligibleConditions[storageKey]; eligible {
			continue
		}
		m.clearUnifiedIncidentPendingNoLock(storageKey)
	}

	m.dropRepeatedPBSDatastoreErrorsNoLock(desired)

	for storageKey, alert := range m.activeAlerts {
		if !strings.HasPrefix(storageKey, unifiedresources.CanonicalResourceID(alert.ResourceID)+canonicalStateSeparator+"alertspec:provider-incident:") {
			continue
		}
		if _, keep := desired[storageKey]; keep {
			delete(m.unifiedIncidentRecoveries, storageKey)
			continue
		}
		if _, stillObserved := observedConditions[storageKey]; stillObserved {
			// Explicit alert disable, resource override, or parent/child
			// suppression changes eligibility without asserting recovery.
			delete(m.unifiedIncidentRecoveries, storageKey)
			clearIncident(storageKey)
			continue
		}
		if !enabled {
			// Turning provider-incident evaluation off is an explicit policy
			// change, not a provider recovery observation.
			delete(m.unifiedIncidentRecoveries, storageKey)
			clearIncident(storageKey)
			continue
		}
		resource, resourceObserved := resourcesByID[unifiedresources.CanonicalResourceID(alert.ResourceID)]
		if vmHaltUndecided(alert, resource) || nodeReadinessUndecided(alert, resource) || availabilityIncidentUndecided(alert, resource) ||
			(!resourceObserved && m.unifiedIncidentAwaitsFirstObservationNoLock(alert)) {
			delete(m.unifiedIncidentRecoveries, storageKey)
			alert.HeldAt = m.now()
			continue
		}
		required := alertMetadataInt(alert, "recoveryConfirmationsRequired")
		if required > 1 {
			if !resourceObserved {
				// Missing provider/resource telemetry is unknown, not recovery
				// for incidents that opt into confirmed recovery; restart any
				// in-flight recovery run so a gap never bridges consecutive polls.
				delete(m.unifiedIncidentRecoveries, storageKey)
				continue
			}
			m.unifiedIncidentRecoveries[storageKey]++
			if m.unifiedIncidentRecoveries[storageKey] < required {
				continue
			}
		}
		delete(m.unifiedIncidentRecoveries, storageKey)
		clearIncident(storageKey)
	}

	// Synthesis replaces its previous links in place. Remember which retained
	// incidents had a primary delivery owner before that information is cleared.
	// If the primary recovers while a symptom remains active, the symptom needs
	// its own first notification even though its occurrence did not restart.
	previouslySupported := make(map[string]bool)
	for storageKey := range desired {
		if existing, exists := m.getActiveAlertNoLock(storageKey); exists && isSupportedInfrastructureSymptom(existing) {
			previouslySupported[storageKey] = true
		}
	}

	// Synthesize over the post-recovery live set before updating or dispatching
	// any detector. Supporting symptoms retain their independent lifecycle but
	// can share one evidence-backed incident presentation and delivery decision.
	m.applyInfrastructureIncidentSynthesisNoLock(resourcesByID, desired)

	for storageKey, alert := range desired {
		if existing, exists := m.getActiveAlertNoLock(storageKey); exists && existing != nil {
			oldLevel := existing.Level
			carryNotifiedPBSDatastores(alert, existing)
			existing.LastSeen = alert.LastSeen
			existing.Level = alert.Level
			existing.ResourceID = alert.ResourceID
			existing.ResourceName = alert.ResourceName
			existing.Node = alert.Node
			existing.NodeDisplayName = m.resolveNodeDisplayName(alert.Instance, alert.Node)
			existing.Instance = alert.Instance
			existing.Message = alert.Message
			existing.Metadata = alert.Metadata
			// Infrastructure synthesis is recomputed from the complete current
			// detector set on every pass. Copy that current result onto the
			// retained lifecycle object; otherwise an existing alert would lose
			// its group after one reconciliation. A pre-existing non-synthesis
			// correlation stays authoritative when this cycle has no replacement.
			if alert.Correlation != nil || existing.Correlation == nil {
				existing.Correlation = cloneAlertCorrelation(alert.Correlation)
			}
			// Each sync re-observes the incident, so carry the cycle's evidence
			// into the live alert. Without this the envelope attached at first
			// raise ages out (availability evidence drifts past its validity
			// window, pre-upgrade alerts keep the legacy partial shim) even
			// though the condition is still directly observed.
			for _, envelope := range alert.Evidence {
				existing.Evidence = appendOperationalEvidence(existing.Evidence, envelope.Clone())
			}
			applyCanonicalIdentity(existing, alert.CanonicalSpecID, alert.CanonicalKind)
			if !m.setActiveAlertNoLock(storageKey, existing) {
				continue
			}
			// A still-failing symptom which loses its supported primary needs its
			// first notification. An alert already dispatched before grouping must
			// not be duplicated when the group dissolves. As with metric alerts, a
			// separate increase to critical may also notify through normal gates.
			newlyIndependent := previouslySupported[storageKey] &&
				!isSupportedInfrastructureSymptom(existing) && existing.LastNotified == nil
			becameCritical := oldLevel != existing.Level && existing.Level == AlertLevelCritical
			if oldLevel != existing.Level {
				m.owedRiseNoLock(existing, storageKey, true)
				m.saveActiveAlertsAsync("unified incident severity changed")
			}
			if newlyIndependent {
				m.holdNotificationNoLock(storageKey)
			}
			notificationReason := "critical-escalation"
			if newlyIndependent {
				notificationReason = "supported-primary-ended"
			}
			if (newlyIndependent || becameCritical) && !existing.Acknowledged &&
				m.allowNotificationByRateLimit(storageKey, existing, notificationReason, &dispatchLogs) {
				m.dispatchRateLimitedWithAsyncNoLock(storageKey, existing, false, &dispatchLogs)
			}
			continue
		}

		if diagnostic := m.preserveAlertState(storageKey, alert); diagnostic.alertID != "" {
			preservationLogs = append(preservationLogs, diagnostic)
		}
		carryNotifiedPBSDatastores(alert, nil)
		if !m.setActiveAlertNoLock(storageKey, alert) {
			continue
		}
		m.recentAlerts[canonicalTrackingKeyForAlert(alert)] = alert
		historyLogs = append(historyLogs, m.historyManager.addAlertWithDeferredLog(*alert, false))
		m.saveActiveAlertsAsync("unified incident create")
		m.recordAlertEventWithDiagnostics(eventlog.TypeFired, alert, storageKey, "unified-incident", alert.Message, nil, &dispatchLogs)
		m.dispatchAlertLocked(alert, false, &dispatchLogs)
	}
}

func (m *Manager) clearUnifiedIncidentPendingNoLock(storageKey string) {
	delete(m.unifiedIncidentConfirmations, storageKey)
	delete(m.unifiedIncidentFirstSeen, storageKey)
	delete(m.unifiedIncidentPendingMeta, storageKey)
}

func unifiedIncidentPolicyTypeKey(resource unifiedresources.Resource, provider string) (string, bool) {
	if provider == string(unifiedresources.SourceK8s) && resource.Type == unifiedresources.ResourceTypeAgent {
		// The machine's agent is shown as one resource with its node, but only
		// Kubernetes speaks here, so the Kubernetes switch decides.
		return "k8s-node", false
	}
	if alertType, hasUnifiedType := unifiedAlertResourceType(resource); hasUnifiedType {
		return alertType, true
	}
	switch resource.Type {
	case unifiedresources.ResourceTypeStorage, unifiedresources.ResourceTypePhysicalDisk, unifiedresources.ResourceTypeCeph:
		return "storage", false
	case unifiedresources.ResourceTypePBS:
		return "pbs", false
	case unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer:
		return "vm", false
	case unifiedresources.ResourceTypeAgent:
		return "agent", false
	case unifiedresources.ResourceTypeAppContainer:
		return "app-container", false
	default:
		return "", false
	}
}

func (m *Manager) unifiedIncidentDisabledByPolicyNoLock(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident, alert *Alert) bool {
	resourceID := resource.ID
	if override, ok := m.thresholdOverrideForResourceNoLock(resourceID); ok && override.Disabled {
		return true
	}
	isAvailability := incident.Provider == string(unifiedresources.SourceAvailability)
	typeKey, hasUnifiedType := unifiedIncidentPolicyTypeKey(resource, incident.Provider)
	if !isAvailability && typeKey != "" {
		if allDisabled, _ := m.alertPolicyTypeSwitchesNoLock(typeKey); allDisabled {
			return true
		}
	}
	if hasUnifiedType {
		return false
	}
	switch resource.Type {
	case unifiedresources.ResourceTypeVM, unifiedresources.ResourceTypeSystemContainer:
		return m.resolveGuestAlertThresholdsNoLock(alert, resourceID).Disabled
	case unifiedresources.ResourceTypeAgent:
		return m.resolveHostAlertThresholdsNoLock(alert, resourceID).Disabled
	case unifiedresources.ResourceTypeAppContainer:
		hostID, containerID := "", ""
		if resource.Docker != nil {
			hostID = strings.TrimSpace(resource.Docker.HostSourceID)
			containerID = strings.TrimSpace(resource.Docker.ContainerID)
		}
		containerName := unifiedIncidentResourceName(resource)
		if !isAvailability && (m.config.DisableAllDockerHosts || m.dockerContainerResourceMutedNoLock(resourceID) ||
			(hostID != "" && m.config.DockerMutedContainerHosts[hostID]) ||
			matchesDockerIgnoredPrefix(containerName, containerID, m.config.DockerIgnoredContainerPrefixes)) {
			return true
		}
		override, ok := m.lookupDockerContainerOverrideNoLock(hostID, containerName, resourceID)
		return ok && override.Disabled
	}
	return false
}

func alertMetadataInt(alert *Alert, key string) int {
	if alert == nil || alert.Metadata == nil {
		return 0
	}
	switch value := alert.Metadata[key].(type) {
	case int:
		return value
	case int64:
		return int(value)
	case float64:
		return int(value)
	default:
		return 0
	}
}

// unifiedIncidentRestoreGrace is how long after a start a restored incident
// waits for its machine to be read again. Sources are first polled at different
// times, and until then a missing machine says nothing.
const unifiedIncidentRestoreGrace = 10 * time.Minute

func (m *Manager) unifiedIncidentAwaitsFirstObservationNoLock(alert *Alert) bool {
	return alert.LastSeen.Before(m.unifiedIncidentTrackingSince) &&
		m.now().Sub(m.unifiedIncidentTrackingSince) < unifiedIncidentRestoreGrace
}

// A VM still in inventory can lack a run state. Check QEMU's own value:
// a deliberate suspension can also map to unknown resource health.
func vmHaltUndecided(alert *Alert, resource unifiedresources.Resource) bool {
	if resource.Type != unifiedresources.ResourceTypeVM || alertMetadataString(alert, "incidentCode") != unifiedresources.VMHaltedIncidentCode {
		return false
	}
	if resource.Proxmox == nil {
		return resource.Status == unifiedresources.StatusUnknown || resource.Status == ""
	}
	state := strings.TrimSpace(resource.Proxmox.RuntimeStatus)
	return state == "" || strings.EqualFold(state, "unknown")
}

// availabilityIncidentUndecided reports whether an availability check that has
// an open alert still lacks the evidence to close it. Failures below the
// threshold, as after a restart, a check that has not run yet and a probe that
// stopped reporting are not a pass.
func availabilityIncidentUndecided(alert *Alert, resource unifiedresources.Resource) bool {
	targetID := availabilityCheckOfAlert(alert)
	if targetID == "" {
		return false
	}
	check := unifiedresources.AvailabilityCheckByTargetID(resource, targetID)
	if check == nil || !check.Enabled {
		return false
	}
	if strings.HasPrefix(alertMetadataString(alert, "incidentCode"), "certificate_") {
		// Only a check that reached the server has read its certificate.
		return check.CertificateMonitoring && !strings.EqualFold(check.TransportOutcome, "reachable")
	}
	if check.Available {
		return false
	}
	if len(check.Locations) == 0 {
		return check.LastChecked == nil || check.ConsecutiveFailures > 0
	}
	for _, location := range check.Locations {
		if location.LastChecked != nil && location.ConsecutiveFailures == 0 {
			return false
		}
	}
	return true
}

func isAvailabilityIncidentAlert(alert *Alert) bool {
	return alertMetadataString(alert, "incidentCode") == "availability_unreachable"
}

func alertMetadataString(alert *Alert, key string) string {
	if alert == nil || alert.Metadata == nil {
		return ""
	}
	value, _ := alert.Metadata[key].(string)
	return strings.TrimSpace(value)
}

func shouldSuppressCanonicalUnifiedIncidentSpec(spec alertspecs.ResourceAlertSpec, providerSpecsByResource map[string][]alertspecs.ResourceAlertSpec) bool {
	if len(spec.SuppressionKeys) == 0 {
		return false
	}

	switch spec.ResourceType {
	case unifiedresources.ResourceTypeAgent:
		for _, childID := range spec.ChildResourceIDs {
			for _, childSpec := range providerSpecsByResource[childID] {
				if childSpec.ResourceType != unifiedresources.ResourceTypeStorage {
					continue
				}
				if hasSharedSuppressionKey(spec.SuppressionKeys, childSpec.SuppressionKeys) {
					return true
				}
			}
		}
	case unifiedresources.ResourceTypePhysicalDisk:
		for _, parentSpec := range providerSpecsByResource[spec.ParentResourceID] {
			if parentSpec.ResourceType != unifiedresources.ResourceTypeStorage {
				continue
			}
			if hasSharedSuppressionKey(spec.SuppressionKeys, parentSpec.SuppressionKeys) {
				return true
			}
		}
	case unifiedresources.ResourceTypeStorage:
		for _, parentSpec := range providerSpecsByResource[spec.ParentResourceID] {
			if parentSpec.ResourceType != unifiedresources.ResourceTypePBS {
				continue
			}
			if hasSharedSuppressionKey(spec.SuppressionKeys, parentSpec.SuppressionKeys) {
				return true
			}
		}
	}
	return false
}

func hasSharedSuppressionKey(left, right []string) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	keys := make(map[string]struct{}, len(left))
	for _, key := range left {
		trimmed := strings.TrimSpace(key)
		if trimmed == "" {
			continue
		}
		keys[trimmed] = struct{}{}
	}
	for _, key := range right {
		if _, ok := keys[strings.TrimSpace(key)]; ok {
			return true
		}
	}
	return false
}

func incidentForProviderSpec(resource unifiedresources.Resource, spec alertspecs.ResourceAlertSpec) (unifiedresources.ResourceIncident, bool) {
	if spec.ProviderIncident == nil {
		return unifiedresources.ResourceIncident{}, false
	}

	for _, incident := range resource.Incidents {
		if strings.TrimSpace(incident.Provider) != strings.TrimSpace(spec.ProviderIncident.Provider) {
			continue
		}
		if len(spec.ProviderIncident.Codes) > 0 && !containsCanonicalString(spec.ProviderIncident.Codes, incident.Code) {
			continue
		}
		if len(spec.ProviderIncident.NativeIDs) > 0 && !containsCanonicalString(spec.ProviderIncident.NativeIDs, incident.NativeID) {
			continue
		}
		return incident, true
	}
	return unifiedresources.ResourceIncident{}, false
}

func containsCanonicalString(values []string, target string) bool {
	target = strings.TrimSpace(target)
	for _, value := range values {
		if strings.TrimSpace(value) == target {
			return true
		}
	}
	return false
}

func resourceSupportsUnifiedIncidentAlerts(resource unifiedresources.Resource) bool {
	if len(unifiedresources.AvailabilityChecksForResource(resource)) > 0 && len(resource.Incidents) > 0 {
		return true
	}
	switch resource.Type {
	case unifiedresources.ResourceTypeStorage, unifiedresources.ResourceTypePhysicalDisk:
		return true
	case unifiedresources.ResourceTypeCeph, unifiedresources.ResourceTypeAppContainer:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypeAgent:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypeVM:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypePBS:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypeNetwork:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypeK8sCluster,
		unifiedresources.ResourceTypeK8sNode,
		unifiedresources.ResourceTypeK8sNamespace,
		unifiedresources.ResourceTypeK8sDeployment,
		unifiedresources.ResourceTypePod:
		return len(resource.Incidents) > 0
	case unifiedresources.ResourceTypeNetworkEndpoint:
		return len(resource.Incidents) > 0
	default:
		return false
	}
}

func alertLevelFromCanonicalSeverity(level alertspecs.AlertSeverity) (AlertLevel, bool) {
	switch level {
	case alertspecs.AlertSeverityCritical:
		return AlertLevelCritical, true
	case alertspecs.AlertSeverityWarning:
		return AlertLevelWarning, true
	case alertspecs.AlertSeverityInfo:
		return AlertLevelInfo, true
	default:
		return "", false
	}
}

func unifiedIncidentAlert(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident, level AlertLevel, now time.Time) *Alert {
	resourceName := unifiedIncidentResourceName(resource)
	nodeName := unifiedIncidentNode(resource)
	instanceName := unifiedIncidentInstance(resource)
	alertType := unifiedIncidentAlertType(resource, incident)
	alertID := unifiedIncidentAlertID(resource, incident)
	message := unifiedIncidentMessage(resource, incident)
	startTime := incident.StartedAt
	if startTime.IsZero() {
		startTime = now
	}

	alert := &Alert{
		ID:           alertID,
		Type:         alertType,
		Level:        level,
		ResourceID:   resource.ID,
		ResourceName: resourceName,
		Node:         nodeName,
		Instance:     instanceName,
		Message:      message,
		Value:        0,
		Threshold:    0,
		StartTime:    startTime,
		LastSeen:     now,
		Metadata:     unifiedIncidentMetadata(resource, incident, alertType),
	}
	if incident.Provider == string(unifiedresources.SourceK8s) && resource.Kubernetes != nil {
		// Lets the alert close when its node or cluster is gone.
		alert.Instance = resource.Kubernetes.ClusterName
		alert.Connection = kubernetesConnectionPrefix + resource.Kubernetes.ClusterID
		alert.Metadata[alertPlatformTypeKey] = unifiedAlertPlatformType("k8s-node")
	}
	if availability := unifiedresources.AvailabilityCheckByTargetID(resource, incident.NativeID); availability != nil && availability.Evidence != nil {
		alert.Evidence = []operationaltrust.EvidenceEnvelope{
			availability.Evidence.Clone(),
		}
	} else if envelope, ok := unifiedIncidentEvidenceEnvelope(resource, incident, now); ok {
		alert.Evidence = []operationaltrust.EvidenceEnvelope{envelope}
	}
	return alert
}

// unifiedIncidentEvidenceEnvelope wraps a provider-reported incident in a
// first-class evidence envelope. The incident is the complete, directly
// observed payload backing the alert, so without this the alert would reach
// the operational contract evidence-less and get the legacy partial shim —
// surfacing "Evidence incomplete" on every provider-incident attention row.
func unifiedIncidentEvidenceEnvelope(
	resource unifiedresources.Resource,
	incident unifiedresources.ResourceIncident,
	observedAt time.Time,
) (operationaltrust.EvidenceEnvelope, bool) {
	payload, err := json.Marshal(incident)
	if err != nil {
		return operationaltrust.EvidenceEnvelope{}, false
	}
	digest := sha256.Sum256(payload)
	digestID := hex.EncodeToString(digest[:])
	provider := strings.TrimSpace(incident.Provider)
	if provider == "" {
		provider = "pulse"
	}
	collector := strings.TrimSpace(incident.Source)
	if collector == "" {
		collector = "unified-resource-incident"
	}
	source := operationaltrust.EvidenceSource{
		Provider:  provider,
		Collector: collector,
	}
	subject := operationaltrust.EvidenceSubject{ResourceID: resource.ID}
	id, err := operationaltrust.NewEvidenceID(source, subject, observedAt, digestID)
	if err != nil {
		return operationaltrust.EvidenceEnvelope{}, false
	}
	envelope := operationaltrust.EvidenceEnvelope{
		ID:           id,
		Source:       source,
		Subject:      subject,
		ObservedAt:   observedAt,
		IngestedAt:   observedAt,
		Completeness: operationaltrust.EvidenceComplete,
		Confidence:   operationaltrust.EvidenceConfirmed,
		Permissions:  operationaltrust.EvidencePermissionsSufficient,
		PayloadRef: &operationaltrust.EvidencePayloadRef{
			Kind: "unified-incident-digest",
			ID:   digestID,
		},
	}
	return envelope, envelope.Validate() == nil
}

func unifiedIncidentAlertID(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident) string {
	keyParts := []string{resource.ID, incident.Provider, incident.NativeID, incident.Code}
	return unifiedIncidentAlertPrefix + sanitizeAlertKey(strings.Join(keyParts, "-"))
}

func unifiedIncidentResourceName(resource unifiedresources.Resource) string {
	if resource.Canonical != nil && strings.TrimSpace(resource.Canonical.DisplayName) != "" {
		return strings.TrimSpace(resource.Canonical.DisplayName)
	}
	if strings.TrimSpace(resource.Name) != "" {
		return strings.TrimSpace(resource.Name)
	}
	return string(resource.Type)
}

func unifiedIncidentNode(resource unifiedresources.Resource) string {
	if strings.TrimSpace(resource.ParentName) != "" {
		return strings.TrimSpace(resource.ParentName)
	}
	if resource.Canonical != nil && strings.TrimSpace(resource.Canonical.Hostname) != "" {
		return strings.TrimSpace(resource.Canonical.Hostname)
	}
	if resource.VMware != nil {
		if strings.TrimSpace(resource.VMware.RuntimeHostName) != "" {
			return strings.TrimSpace(resource.VMware.RuntimeHostName)
		}
		if strings.TrimSpace(resource.VMware.ClusterName) != "" {
			return strings.TrimSpace(resource.VMware.ClusterName)
		}
		if strings.TrimSpace(resource.VMware.DatacenterName) != "" {
			return strings.TrimSpace(resource.VMware.DatacenterName)
		}
		if strings.TrimSpace(resource.VMware.VCenterHost) != "" {
			return strings.TrimSpace(resource.VMware.VCenterHost)
		}
	}
	return unifiedIncidentResourceName(resource)
}

func unifiedIncidentInstance(resource unifiedresources.Resource) string {
	if resource.Proxmox != nil && strings.TrimSpace(resource.Proxmox.Instance) != "" {
		return strings.TrimSpace(resource.Proxmox.Instance)
	}
	switch {
	case resource.TrueNAS != nil:
		return "TrueNAS"
	case resource.PBS != nil:
		return "PBS"
	case resource.VMware != nil:
		if strings.TrimSpace(resource.VMware.ConnectionName) != "" {
			return strings.TrimSpace(resource.VMware.ConnectionName)
		}
		if strings.TrimSpace(resource.VMware.VCenterHost) != "" {
			return strings.TrimSpace(resource.VMware.VCenterHost)
		}
		return "vSphere"
	case len(unifiedresources.AvailabilityChecksForResource(resource)) > 0:
		return "Availability"
	case resource.Storage != nil && strings.TrimSpace(resource.Storage.Platform) != "":
		platform := strings.TrimSpace(resource.Storage.Platform)
		if platform == "" {
			return ""
		}
		lower := strings.ToLower(platform)
		return strings.ToUpper(lower[:1]) + lower[1:]
	default:
		return ""
	}
}

func unifiedIncidentAlertType(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident) string {
	code := strings.ToLower(strings.TrimSpace(incident.Code))
	if strings.HasPrefix(code, "certificate_") {
		return "certificate"
	}
	switch resource.Type {
	case unifiedresources.ResourceTypePhysicalDisk:
		if strings.Contains(code, "wear") {
			return "disk-wearout"
		}
		return "disk-health"
	case unifiedresources.ResourceTypePBS:
		return "backup-posture-incident"
	case unifiedresources.ResourceTypeStorage:
		if unifiedresources.IsBackupStorageResource(resource.Storage) {
			return "backup-storage-incident"
		}
		if resource.Storage != nil && resource.Storage.IsZFS {
			return "zfs-pool-state"
		}
		return "storage-incident"
	default:
		return "resource-incident"
	}
}

func unifiedIncidentMessage(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident) string {
	if resource.Type == unifiedresources.ResourceTypePBS {
		return unifiedIncidentPBSMessage(resource, incident)
	}

	base := strings.TrimSpace(incident.Summary)
	if base == "" {
		base = strings.TrimSpace(incident.Code)
	}
	if resource.Storage == nil || resource.Storage.ConsumerCount <= 0 {
		return base
	}

	summary := unifiedIncidentConsumerSummary(resource.Storage)
	if summary == "" {
		return base
	}
	if base == "" {
		return summary
	}
	return base + ". " + summary
}

func unifiedIncidentPBSMessage(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident) string {
	base := unifiedIncidentPBSBaseMessage(resource, incident)
	summary := unifiedIncidentPBSDatastoreSummary(resource, incident.Code)
	if summary == "" {
		return base
	}
	if base == "" {
		return summary
	}
	return base + ". " + summary
}

func unifiedIncidentPBSBaseMessage(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident) string {
	name := unifiedIncidentResourceName(resource)
	switch strings.TrimSpace(incident.Code) {
	case "capacity_runway_low":
		return "Backup server " + name + " has datastore capacity risk"
	case "pbs_datastore_error":
		return "Backup server " + name + " has datastore errors"
	case "pbs_datastore_state":
		return "Backup server " + name + " has degraded datastore availability"
	default:
		base := strings.TrimSpace(incident.Summary)
		if base != "" {
			return base
		}
		return "Backup server " + name + " has degraded storage posture"
	}
}

func unifiedIncidentPBSDatastoreSummary(resource unifiedresources.Resource, incidentCode string) string {
	if resource.PBS != nil && strings.TrimSpace(resource.PBS.AffectedDatastoreSummary) != "" {
		return strings.TrimSpace(resource.PBS.AffectedDatastoreSummary)
	}
	if resource.PBS == nil || len(resource.PBS.Datastores) == 0 {
		return ""
	}

	names := affectedPBSDatastoreNames(resource.PBS.Datastores, incidentCode)
	if len(names) == 0 {
		return ""
	}

	label := "backup datastore"
	if len(names) != 1 {
		label = "backup datastores"
	}
	return "Affects " + intLabel(len(names)) + " " + label + ": " + strings.Join(names, ", ")
}

func affectedPBSDatastoreNames(datastores []unifiedresources.PBSDatastoreMeta, incidentCode string) []string {
	names := make([]string, 0, len(datastores))
	for _, datastore := range datastores {
		if !pbsDatastoreMatchesIncident(datastore, incidentCode) {
			continue
		}
		name := strings.TrimSpace(datastore.Name)
		if name == "" {
			continue
		}
		names = append(names, name)
	}
	return names
}

func pbsDatastoreMatchesIncident(datastore unifiedresources.PBSDatastoreMeta, incidentCode string) bool {
	switch strings.TrimSpace(incidentCode) {
	case "capacity_runway_low":
		usage := datastore.UsagePercent
		if usage <= 0 && datastore.Total > 0 {
			usage = (float64(datastore.Used) / float64(datastore.Total)) * 100
		}
		return usage >= 90
	case "pbs_datastore_error":
		return strings.TrimSpace(datastore.Error) != ""
	case "pbs_datastore_state":
		switch strings.ToUpper(strings.TrimSpace(datastore.Status)) {
		case "OFFLINE", "UNAVAILABLE", "ERROR", "FAILED", "DEGRADED", "WARN", "WARNING", "READ_ONLY", "NOT_MOUNTED", "MAINTENANCE":
			return true
		default:
			return false
		}
	default:
		return strings.TrimSpace(datastore.Error) != "" || pbsDatastoreMatchesIncident(datastore, "pbs_datastore_state") || pbsDatastoreMatchesIncident(datastore, "capacity_runway_low")
	}
}

func unifiedIncidentConsumerSummary(storage *unifiedresources.StorageMeta) string {
	if storage == nil || storage.ConsumerCount <= 0 {
		return ""
	}
	if summary := strings.TrimSpace(storage.ConsumerImpactSummary); summary != "" {
		return summary
	}

	return unifiedresources.StorageConsumerImpactSummary(storage)
}

func formatProtectedWorkloadRiskSummary(count int, names []string) string {
	if count <= 0 {
		return ""
	}
	workloadLabel := "protected workload"
	if count != 1 {
		workloadLabel = "protected workloads"
	}
	if len(names) > 3 {
		names = names[:3]
	}
	if len(names) == 0 {
		return "Puts backups for " + intLabel(count) + " " + workloadLabel + " at risk"
	}
	if remaining := count - len(names); remaining > 0 {
		return "Puts backups for " + intLabel(count) + " " + workloadLabel + " at risk: " + strings.Join(names, ", ") + ", and " + intLabel(remaining) + " more"
	}
	return "Puts backups for " + intLabel(count) + " " + workloadLabel + " at risk: " + strings.Join(names, ", ")
}

func unifiedIncidentBackupConsumerSummary(storage *unifiedresources.StorageMeta) string {
	if storage == nil || storage.ConsumerCount <= 0 {
		return ""
	}
	names := make([]string, 0, min(len(storage.TopConsumers), 3))
	for _, consumer := range storage.TopConsumers {
		if name := strings.TrimSpace(consumer.Name); name != "" {
			names = append(names, name)
			if len(names) == 3 {
				break
			}
		}
	}
	return formatProtectedWorkloadRiskSummary(storage.ConsumerCount, names)
}

func applyStorageRiskMetadata(metadata map[string]interface{}, risk *unifiedresources.StorageRisk) {
	if risk == nil {
		return
	}
	riskCodes, protectionReduced, rebuildInProgress, protectionSummary, rebuildSummary := storageRiskAlertSemantics(risk)
	if len(riskCodes) > 0 {
		metadata["storageRiskCodes"] = riskCodes
	}
	if protectionReduced {
		metadata["protectionReduced"] = true
	}
	if rebuildInProgress {
		metadata["rebuildInProgress"] = true
	}
	if protectionSummary != "" {
		metadata["protectionSummary"] = protectionSummary
	}
	if rebuildSummary != "" {
		metadata["rebuildSummary"] = rebuildSummary
	}
}

func unifiedIncidentMetadata(resource unifiedresources.Resource, incident unifiedresources.ResourceIncident, alertType string) map[string]interface{} {
	category := unifiedresources.IncidentCategoryForResource(&resource, incident)
	metadata := map[string]interface{}{
		"metric":           alertType,
		"resourceType":     string(resource.Type),
		"incidentProvider": incident.Provider,
		"incidentCode":     incident.Code,
		"incidentCategory": category,
		"incidentLabel":    unifiedresources.IncidentLabelForResource(&resource, incident, category),
		"incidentPriority": unifiedresources.IncidentPriorityForResource(&resource, incident, category),
		"incidentNativeID": incident.NativeID,
		"incidentSource":   incident.Source,
	}
	if incident.ConfirmationsRequired > 1 {
		metadata["confirmationsRequired"] = incident.ConfirmationsRequired
	}
	if incident.RecoveryConfirmationsRequired > 1 {
		metadata["recoveryConfirmationsRequired"] = incident.RecoveryConfirmationsRequired
	}
	if urgency, action := unifiedresources.IncidentActionForResource(&resource, incident, category); urgency != "" {
		metadata["incidentUrgency"] = urgency
		if action != "" {
			metadata["incidentAction"] = action
		}
	}
	if impact := unifiedresources.IncidentImpactSummaryForResource(&resource); impact != "" {
		metadata["incidentImpactSummary"] = impact
	}

	if !incident.StartedAt.IsZero() {
		metadata["incidentStartedAt"] = incident.StartedAt.UTC().Format(time.RFC3339)
	}

	if len(resource.Sources) > 0 {
		sources := make([]string, 0, len(resource.Sources))
		for _, source := range resource.Sources {
			sources = append(sources, string(source))
		}
		metadata["resourceSources"] = sources
	}

	if resource.Storage != nil {
		if platform := strings.TrimSpace(resource.Storage.Platform); platform != "" {
			metadata["storagePlatform"] = platform
		}
		if topology := strings.TrimSpace(resource.Storage.Topology); topology != "" {
			metadata["storageTopology"] = topology
		}
		if protection := strings.TrimSpace(resource.Storage.Protection); protection != "" {
			metadata["storageProtection"] = protection
		}
		applyStorageRiskMetadata(metadata, resource.Storage.Risk)
		if resource.Storage.ConsumerCount > 0 {
			metadata["consumerCount"] = resource.Storage.ConsumerCount
			metadata["consumerImpactSummary"] = unifiedIncidentConsumerSummary(resource.Storage)
		}
		if unifiedresources.IsBackupStorageResource(resource.Storage) {
			metadata["backupTarget"] = true
			if resource.Storage.ConsumerCount > 0 {
				metadata["protectedWorkloadCount"] = resource.Storage.ConsumerCount
				metadata["protectedWorkloadSummary"] = unifiedIncidentBackupConsumerSummary(resource.Storage)
			}
		}
		if len(resource.Storage.ConsumerTypes) > 0 {
			metadata["consumerTypes"] = append([]string(nil), resource.Storage.ConsumerTypes...)
			if unifiedresources.IsBackupStorageResource(resource.Storage) {
				metadata["protectedWorkloadTypes"] = append([]string(nil), resource.Storage.ConsumerTypes...)
			}
		}
		if len(resource.Storage.TopConsumers) > 0 {
			names := make([]string, 0, len(resource.Storage.TopConsumers))
			topConsumers := make([]map[string]interface{}, 0, len(resource.Storage.TopConsumers))
			for _, consumer := range resource.Storage.TopConsumers {
				if name := strings.TrimSpace(consumer.Name); name != "" {
					names = append(names, name)
				}
				topConsumers = append(topConsumers, map[string]interface{}{
					"resourceId":   consumer.ResourceID,
					"resourceType": string(consumer.ResourceType),
					"name":         consumer.Name,
					"diskCount":    consumer.DiskCount,
				})
			}
			if len(names) > 0 {
				metadata["topConsumerNames"] = names
				if unifiedresources.IsBackupStorageResource(resource.Storage) {
					metadata["protectedWorkloadNames"] = append([]string(nil), names...)
				}
			}
			metadata["topConsumers"] = topConsumers
		}
	}

	if resource.PhysicalDisk != nil {
		if devPath := strings.TrimSpace(resource.PhysicalDisk.DevPath); devPath != "" {
			metadata["device"] = devPath
		}
		if model := strings.TrimSpace(resource.PhysicalDisk.Model); model != "" {
			metadata["model"] = model
		}
		if serial := strings.TrimSpace(resource.PhysicalDisk.Serial); serial != "" {
			metadata["serial"] = serial
		}
		if wwn := strings.TrimSpace(resource.PhysicalDisk.WWN); wwn != "" {
			metadata["wwn"] = wwn
		}
	}

	if resource.TrueNAS != nil {
		metadata["storagePlatform"] = "truenas"
		if hostname := strings.TrimSpace(resource.TrueNAS.Hostname); hostname != "" {
			metadata["hostname"] = hostname
		}
	}

	if resource.PBS != nil {
		metadata["storagePlatform"] = "pbs"
		metadata["backupServer"] = true
		metadata["datastoreCount"] = resource.PBS.DatastoreCount
		if hostname := strings.TrimSpace(resource.PBS.Hostname); hostname != "" {
			metadata["hostname"] = hostname
		}
		applyStorageRiskMetadata(metadata, resource.PBS.StorageRisk)
		if names := affectedPBSDatastoreNames(resource.PBS.Datastores, incident.Code); len(names) > 0 {
			metadata["affectedDatastoreCount"] = len(names)
			metadata["affectedDatastores"] = append([]string(nil), names...)
			metadata["backupServerPostureSummary"] = "Affects " + intLabel(len(names)) + " backup datastore"
			if len(names) != 1 {
				metadata["backupServerPostureSummary"] = "Affects " + intLabel(len(names)) + " backup datastores"
			}
		}
		if resource.PBS.ProtectedWorkloadCount > 0 {
			metadata["consumerCount"] = resource.PBS.ProtectedWorkloadCount
			metadata["protectedWorkloadCount"] = resource.PBS.ProtectedWorkloadCount
			metadata["consumerImpactSummary"] = unifiedIncidentPBSProtectedWorkloadSummary(resource.PBS)
			metadata["protectedWorkloadSummary"] = unifiedIncidentPBSProtectedWorkloadSummary(resource.PBS)
		}
		if len(resource.PBS.ProtectedWorkloadTypes) > 0 {
			metadata["consumerTypes"] = append([]string(nil), resource.PBS.ProtectedWorkloadTypes...)
			metadata["protectedWorkloadTypes"] = append([]string(nil), resource.PBS.ProtectedWorkloadTypes...)
		}
		if len(resource.PBS.ProtectedWorkloadNames) > 0 {
			metadata["topConsumerNames"] = append([]string(nil), resource.PBS.ProtectedWorkloadNames...)
			metadata["protectedWorkloadNames"] = append([]string(nil), resource.PBS.ProtectedWorkloadNames...)
		}
	}

	if resource.VMware != nil {
		if connectionID := strings.TrimSpace(resource.VMware.ConnectionID); connectionID != "" {
			metadata["vmwareConnectionId"] = connectionID
		}
		if connectionName := strings.TrimSpace(resource.VMware.ConnectionName); connectionName != "" {
			metadata["vmwareConnectionName"] = connectionName
		}
		if vcenterHost := strings.TrimSpace(resource.VMware.VCenterHost); vcenterHost != "" {
			metadata["vmwareVcenterHost"] = vcenterHost
		}
		if entityType := strings.TrimSpace(resource.VMware.EntityType); entityType != "" {
			metadata["vmwareEntityType"] = entityType
		}
		if managedObjectID := strings.TrimSpace(resource.VMware.ManagedObjectID); managedObjectID != "" {
			metadata["vmwareManagedObjectId"] = managedObjectID
		}
		if overallStatus := strings.TrimSpace(resource.VMware.OverallStatus); overallStatus != "" {
			metadata["vmwareOverallStatus"] = overallStatus
		}
		if alarmCount := resource.VMware.ActiveAlarmCount; alarmCount > 0 {
			metadata["vmwareActiveAlarmCount"] = alarmCount
		}
		if summary := strings.TrimSpace(resource.VMware.ActiveAlarmSummary); summary != "" {
			metadata["vmwareActiveAlarmSummary"] = summary
		}
		if taskCount := resource.VMware.RecentTaskCount; taskCount > 0 {
			metadata["vmwareRecentTaskCount"] = taskCount
		}
		if summary := strings.TrimSpace(resource.VMware.RecentTaskSummary); summary != "" {
			metadata["vmwareRecentTaskSummary"] = summary
		}
		if snapshotCount := resource.VMware.SnapshotCount; snapshotCount > 0 {
			metadata["vmwareSnapshotCount"] = snapshotCount
		}
	}

	return metadata
}

func intLabel(value int) string {
	return strconv.Itoa(value)
}

func unifiedIncidentPBSProtectedWorkloadSummary(pbs *unifiedresources.PBSData) string {
	if pbs == nil || pbs.ProtectedWorkloadCount <= 0 {
		return ""
	}
	if summary := strings.TrimSpace(pbs.ProtectedWorkloadSummary); summary != "" {
		return summary
	}
	return formatProtectedWorkloadRiskSummary(pbs.ProtectedWorkloadCount, pbs.ProtectedWorkloadNames)
}

func storageRiskAlertSemantics(risk *unifiedresources.StorageRisk) ([]string, bool, bool, string, string) {
	return unifiedresources.StorageRiskSemantics(risk)
}

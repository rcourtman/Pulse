// patrol_findings.go manages the finding lifecycle: creation, resolution, dismissal,
// investigation-triggered action artifact capture and verification,
// and the adapter types that bridge patrol findings to the investigation subsystem.
package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rs/zerolog/log"
)

const (
	patrolRuntimeFindingKey = "ai-patrol-error"
	patrolRuntimeResourceID = "ai-service"
)

func patrolFindingUsesSyntheticRuntimeResource(f *Finding) bool {
	return f != nil && (f.Key == patrolRuntimeFindingKey || f.ResourceID == patrolRuntimeResourceID)
}

// patrolRegistryMintedResourceID reports whether id has the form of an ID the
// unified resource registry mints: a resource type, a dash and 16 hex digits
// (unifiedresources.SourceSpecificID and the other buildHashID callers).
func patrolRegistryMintedResourceID(id string) bool {
	id = strings.TrimSpace(id)
	dash := strings.LastIndexByte(id, '-')
	if dash <= 0 || len(id)-dash-1 != 16 {
		return false
	}
	for _, c := range id[dash+1:] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// findingResourceInInventory reports whether the resource a finding is about
// is still collected. known holds every current resource's IDs, the earlier
// IDs the registry says it superseded, and its names.
//
// A registry ID is the resource's identity. When no current resource carries
// it, the resource is gone, whatever now has its name: a container recreated
// by an image update keeps the name and gets a new ID, and the registry does
// not treat the new one as a continuation of the old. Left open by the shared
// name, the old finding took in every report about the new container, and its
// finished investigation meant the new container was never investigated.
//
// A finding whose ID has another form (a source ID, a rollup key, a name used
// as the ID) is still tied to its resource by name.
func findingResourceInInventory(f *Finding, known map[string]bool) bool {
	if f == nil {
		return false
	}
	if known[f.ResourceID] {
		return true
	}
	if patrolRegistryMintedResourceID(f.ResourceID) {
		return false
	}
	return known[f.ResourceName]
}

func patrolRuntimeFindingManualActionError(action string) error {
	return fmt.Errorf(
		"Patrol runtime findings cannot be %s manually; fix Patrol provider configuration in Pulse Intelligence settings and rerun Patrol",
		action,
	)
}

// recordFinding stores a finding, syncs it to the unified store, and triggers follow-up actions.
func (p *PatrolService) recordFinding(f *Finding) bool {
	return p.recordFindingWithInvestigation(f, true)
}

// recordFindingDuringPatrol records a model-reported finding without starting
// Pro investigation while the Watch run's finding adapter is still installed
// on the shared chat executor. The completed run dispatches investigation only
// after its durable run record has been written and the adapter has been
// cleared.
func (p *PatrolService) recordFindingDuringPatrol(f *Finding) bool {
	return p.recordFindingWithInvestigation(f, false)
}

func (p *PatrolService) recordFindingWithInvestigation(f *Finding, investigate bool) bool {
	if p == nil || p.findings == nil || f == nil {
		return false
	}

	before := p.findings.Get(f.ID)
	isNew := p.findings.Add(f)
	stored := p.findings.Get(f.ID)
	if stored == nil {
		// Folded into an open finding that says the same under another name.
		// That one can have become more serious.
		if merged := p.findings.equivalentOpen(f); merged != nil {
			p.noticeFinding(merged, merged)
			if p.unifiedFindingCallback != nil {
				p.unifiedFindingCallback(merged)
			}
		}
		return false
	}

	if isNew {
		log.Info().
			Str("finding_id", stored.ID).
			Str("severity", string(stored.Severity)).
			Str("resource", stored.ResourceName).
			Str("title", stored.Title).
			Msg("AI Patrol: New finding")

		// Findings are evidence. Pulse does not manufacture remediation plans
		// from category/title heuristics; the selected model owns diagnosis and
		// remediation reasoning, with Pulse enforcing approval/verification gates
		// after the model proposes an action.
	}
	p.noticeFinding(before, stored)

	// Keep unified store in sync even when findings transition to snoozed/dismissed/resolved.
	// The unified UI can filter by status; losing updates here makes the patrol loop look broken.
	if p.unifiedFindingCallback != nil {
		p.unifiedFindingCallback(stored)
	}

	if investigate {
		// Trigger autonomous investigation if enabled and finding warrants it.
		p.MaybeInvestigateFinding(stored)
	}

	return isNew
}

// stampCapacityForecasts joins the deterministic capacity forecasts computed
// during a run onto matching active findings. This makes the trend/eta a
// first-class structured signal on the finding instead of relying on the
// model to optionally mention it in prose. When several metrics forecast the
// same resource, the most urgent (soonest to fill) wins. No-op without
// forecasts or a findings store.
func (p *PatrolService) stampCapacityForecasts(forecasts []seedForecast) {
	resources := 0
	for _, sf := range forecasts {
		if strings.TrimSpace(sf.resourceID) != "" {
			resources++
		}
	}
	log.Info().
		Int("forecasts", len(forecasts)).
		Int("resources", resources).
		Msg("AI Patrol: Capacity forecasts available for stamping")

	if p == nil || p.findings == nil || len(forecasts) == 0 {
		return
	}
	best := make(map[string]CapacityForecast, len(forecasts))
	for _, sf := range forecasts {
		rid := strings.TrimSpace(sf.resourceID)
		if rid == "" {
			continue
		}
		want := CapacityForecast{
			Metric:      sf.metric,
			CurrentPct:  sf.current,
			DailyChange: sf.dailyChange,
			DaysToFull:  sf.daysToFull,
		}
		if cur, ok := best[rid]; !ok || forecastMoreUrgent(want, cur) {
			best[rid] = want
		}
	}
	if len(best) == 0 {
		return
	}
	changed := p.findings.StampCapacityForecasts(best)
	log.Info().
		Int("forecasts", len(forecasts)).
		Int("resources", len(best)).
		Int("stamped", changed).
		Msg("AI Patrol: Stamped capacity forecasts onto findings")
}

// forecastMoreUrgent reports whether forecast a is more urgent than b: a
// filling (positive days-to-full) estimate beats a stable/declining one, and
// among filling estimates the soonest wins. Among non-filling estimates the
// faster-rising one wins as a tiebreaker.
func forecastMoreUrgent(a, b CapacityForecast) bool {
	aFilling := a.DaysToFull > 0
	bFilling := b.DaysToFull > 0
	if aFilling != bFilling {
		return aFilling
	}
	if aFilling {
		return a.DaysToFull < b.DaysToFull
	}
	return a.DailyChange > b.DailyChange
}

// RejectManualActionForRuntimeFinding fails closed when a manual lifecycle action targets
// a Patrol-owned runtime finding such as the synthetic ai-service provider/runtime error.
func (p *PatrolService) RejectManualActionForRuntimeFinding(findingID string, action string) error {
	if p == nil || p.findings == nil {
		return fmt.Errorf("finding not found: %s", findingID)
	}
	finding := p.findings.Get(findingID)
	if finding == nil {
		return fmt.Errorf("finding not found: %s", findingID)
	}
	if patrolFindingUsesSyntheticRuntimeResource(finding) {
		return patrolRuntimeFindingManualActionError(action)
	}
	return nil
}

func (p *PatrolService) setBlockedReasonWithCause(reason string, cause PatrolFailureCause) {
	if reason == "" {
		return
	}
	p.mu.Lock()
	p.lastBlockedReason = reason
	p.lastBlockedCause = cause
	p.lastBlockedAt = time.Now()
	p.mu.Unlock()
}

func (p *PatrolService) clearBlockedReason() {
	p.mu.Lock()
	p.lastBlockedReason = ""
	p.lastBlockedCause = ""
	p.lastBlockedAt = time.Time{}
	p.mu.Unlock()
}

// GetFindingsForResource returns active findings for a specific resource
func (p *PatrolService) GetFindingsForResource(resourceID string) []*Finding {
	findings := p.findings.GetByResource(resourceID)
	normalizeFindingResourceTypes(findings)
	return findings
}

// GetFindingsSummary returns a summary of all findings
func (p *PatrolService) GetFindingsSummary() FindingsSummary {
	return p.findings.GetSummary()
}

// GetFindingsTrustSummary returns a snapshot of how currently-tracked
// findings have resolved. See FindingsTrustSummary for snapshot semantics.
func (p *PatrolService) GetFindingsTrustSummary() FindingsTrustSummary {
	return p.findings.GetTrustSummary()
}

// ResolveFinding marks a finding as resolved with a resolution note
// This is called when the AI successfully fixes an issue
func (p *PatrolService) ResolveFinding(findingID string, resolutionNote string) error {
	if findingID == "" {
		return fmt.Errorf("finding ID is required")
	}

	// Get the finding first to update its resolution note
	finding := p.findings.Get(findingID)
	if finding == nil {
		return fmt.Errorf("finding not found: %s", findingID)
	}

	// Update the user note with the resolution
	finding.UserNote = resolutionNote

	// Mark as resolved (not auto-resolved since user/AI initiated it)
	if !p.findings.Resolve(findingID, false) {
		return fmt.Errorf("failed to resolve finding: %s", findingID)
	}

	p.mu.RLock()
	resolveUnified := p.unifiedFindingResolver
	p.mu.RUnlock()
	if resolveUnified != nil {
		resolveUnified(findingID)
	}

	log.Info().
		Str("finding_id", findingID).
		Str("resolution_note", resolutionNote).
		Msg("AI resolved finding")

	return nil
}

// DismissFinding dismisses a finding with a reason and note
// This is called when the AI determines the finding is not actually an issue
// For reasons "expected_behavior" or "not_an_issue", a suppression rule is automatically created
func (p *PatrolService) DismissFinding(findingID string, reason string, note string) error {
	if findingID == "" {
		return fmt.Errorf("finding ID is required")
	}

	// Validate reason
	validReasons := map[string]bool{"not_an_issue": true, "expected_behavior": true, "will_fix_later": true}
	if !validReasons[reason] {
		return fmt.Errorf("invalid reason: %s", reason)
	}

	// Check that the finding exists
	finding := p.findings.Get(findingID)
	if finding == nil {
		return fmt.Errorf("finding not found: %s", findingID)
	}
	if patrolFindingUsesSyntheticRuntimeResource(finding) {
		return patrolRuntimeFindingManualActionError("dismissed")
	}

	// Dismiss the finding:
	// - "not_an_issue" creates permanent suppression (true false positive)
	// - "expected_behavior" and "will_fix_later" just acknowledge (stays visible but marked)
	if !p.findings.Dismiss(findingID, reason, note) {
		return fmt.Errorf("failed to dismiss finding: %s", findingID)
	}

	log.Info().
		Str("finding_id", findingID).
		Str("reason", reason).
		Str("note", note).
		Bool("permanently_suppressed", reason == "not_an_issue").
		Msg("AI dismissed finding")

	return nil
}

// GetRunHistory returns the history of patrol runs
// If limit is > 0, returns at most that many records
func (p *PatrolService) GetRunHistory(limit int) []PatrolRunRecord {
	runs := filterPatrolRunRecordsForRuntimeEvidence(p.runHistoryStore.GetAll())
	return limitPatrolRunRecords(runs, limit)
}

// GetRunByID returns a single patrol run from history.
func (p *PatrolService) GetRunByID(id string) (PatrolRunRecord, bool) {
	if strings.TrimSpace(id) == "" {
		return PatrolRunRecord{}, false
	}
	run, ok := p.runHistoryStore.GetByID(id)
	if !ok {
		return PatrolRunRecord{}, false
	}
	if !IsDemoMode() && isDemoPatrolRunRecord(run) {
		return PatrolRunRecord{}, false
	}
	return run, true
}

// GetAllFindings returns all active findings sorted by severity
// Only returns critical and warning findings - watch/info are filtered out as noise
func (p *PatrolService) GetAllFindings() []*Finding {
	findings := p.findings.GetActive(FindingSeverityWarning)
	normalizeFindingResourceTypes(findings)

	// Sort by severity (critical first) then by time
	severityOrder := map[FindingSeverity]int{
		FindingSeverityCritical: 0,
		FindingSeverityWarning:  1,
		FindingSeverityWatch:    2,
		FindingSeverityInfo:     3,
	}

	sort.Slice(findings, func(i, j int) bool {
		if severityOrder[findings[i].Severity] != severityOrder[findings[j].Severity] {
			return severityOrder[findings[i].Severity] < severityOrder[findings[j].Severity]
		}
		return findings[i].DetectedAt.After(findings[j].DetectedAt)
	})

	return findings
}

// GetAllFindingsIncludingResolved returns active + resolved + dismissed +
// snoozed findings at warning severity or higher, sorted by severity then
// recency. Used by the Resolved tab in the Patrol UI so operators can audit
// the auto_resolved set credited in the trust strip — without this path
// the strip surfaced "8 auto-resolved" but the operator could not click
// through to see what those eight were.
func (p *PatrolService) GetAllFindingsIncludingResolved() []*Finding {
	all := p.findings.GetAll(nil)
	normalizeFindingResourceTypes(all)

	// Two orderings — they look similar but they're inverse:
	//   filterOrder is "low-to-high severity" (info=0, ..., critical=3) so
	//     `>= minOrder` keeps everything at or above the floor. This is the
	//     same convention FindingsStore.GetActive uses.
	//   sortOrder is "high-to-low priority" (critical=0, ..., info=3) so a
	//     `<` comparison surfaces critical first in the result slice.
	// Conflating the two earlier let watch-severity findings leak through
	// the warning floor in the test, because watch's "sort priority"
	// number was higher than warning's even though its severity is lower.
	filterOrder := map[FindingSeverity]int{
		FindingSeverityInfo:     0,
		FindingSeverityWatch:    1,
		FindingSeverityWarning:  2,
		FindingSeverityCritical: 3,
	}
	sortOrder := map[FindingSeverity]int{
		FindingSeverityCritical: 0,
		FindingSeverityWarning:  1,
		FindingSeverityWatch:    2,
		FindingSeverityInfo:     3,
	}
	minOrder := filterOrder[FindingSeverityWarning]

	filtered := make([]*Finding, 0, len(all))
	for _, f := range all {
		if filterOrder[f.Severity] >= minOrder {
			filtered = append(filtered, f)
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		// Active first, then resolved — operator typically wants to review
		// the live set before drilling into history.
		ai := filtered[i].IsActive()
		aj := filtered[j].IsActive()
		if ai != aj {
			return ai
		}
		if sortOrder[filtered[i].Severity] != sortOrder[filtered[j].Severity] {
			return sortOrder[filtered[i].Severity] < sortOrder[filtered[j].Severity]
		}
		// Most recent activity first within each bucket.
		return filtered[i].LastSeenAt.After(filtered[j].LastSeenAt)
	})

	return filtered
}

func normalizeFindingResourceTypes(findings []*Finding) {
	for _, f := range findings {
		if f == nil {
			continue
		}
		if strings.TrimSpace(f.ResourceType) == "" {
			f.ResourceType = inferFindingResourceType(f.ResourceID, f.ResourceName)
			continue
		}
		if normalized := canonicalFindingResourceType(f.ResourceType); normalized != "" {
			f.ResourceType = normalized
			continue
		}
		f.ResourceType = inferFindingResourceType(f.ResourceID, f.ResourceName)
	}
}

// GetFindingsHistory returns all findings including resolved ones for history display
// Optionally filter by startTime
func (p *PatrolService) GetFindingsHistory(startTime *time.Time) []*Finding {
	findings := p.findings.GetAll(startTime)
	normalizeFindingResourceTypes(findings)

	// Sort by detected time (newest first)
	sort.Slice(findings, func(i, j int) bool {
		return findings[i].DetectedAt.After(findings[j].DetectedAt)
	})

	return findings
}

// PatrolRunAcceptance is the durable acknowledgement returned when a manual
// run has reserved the single Patrol execution slot.
type PatrolRunAcceptance struct {
	RunID     string
	StartedAt time.Time
}

// ForcePatrol atomically accepts and starts an immediate patrol run.
// The reservation is visible through GetStatus before this method returns, so
// callers never have to infer backend acceptance from the first provider event.
// The detached context lets the accepted run continue after the HTTP request
// that initiated it has completed.
func (p *PatrolService) ForcePatrol(ctx context.Context) (PatrolRunAcceptance, bool) {
	runCtx := context.Background()
	if ctx != nil {
		runCtx = context.WithoutCancel(ctx)
	}
	runStart, accepted := p.beginRun("full")
	if !accepted {
		return PatrolRunAcceptance{}, false
	}
	go p.runPatrolWithTriggerStart(runCtx, TriggerReasonManual, nil, runStart)
	return PatrolRunAcceptance{
		RunID:     runStart.id,
		StartedAt: runStart.startedAt,
	}, true
}

// ForceScopedPatrol atomically reserves and starts a manual targeted run. It
// mirrors ForcePatrol's acknowledgement contract: success means the run has a
// durable identity and owns the single execution slot before the API replies.
// Callers receive accepted=false while another run owns that slot and can
// retry without mistaking a dropped best-effort trigger for accepted work.
func (p *PatrolService) ForceScopedPatrol(ctx context.Context, scope PatrolScope) (PatrolRunAcceptance, bool) {
	runCtx := context.Background()
	if ctx != nil {
		runCtx = context.WithoutCancel(ctx)
	}
	runStart, accepted := p.beginRun("scoped")
	if !accepted {
		return PatrolRunAcceptance{}, false
	}
	go p.runScopedPatrolWithStart(runCtx, scope, runStart, false)
	return PatrolRunAcceptance{
		RunID:     runStart.id,
		StartedAt: runStart.startedAt,
	}, true
}

// chatServiceExecutorAccessor is satisfied by *chat.Service, allowing patrol to
// access the executor without adding GetExecutor to the ChatServiceProvider interface.
type chatServiceExecutorAccessor interface {
	GetExecutor() *tools.PulseToolExecutor
}

// patrolFindingCreatorAdapter implements tools.PatrolFindingCreator by wrapping
// the PatrolService's existing FindingsStore and recordFinding method.
type patrolFindingCreatorAdapter struct {
	patrol           *PatrolService
	snap             patrolRuntimeState
	objectiveContext *aicontracts.PatrolObjectiveContext
	// findingScope is the resolved caller-requested resource identity set for a
	// scoped run. The runtime snapshot may also contain related parent/host
	// resources so the model can reason across dependencies, but those context
	// resources must not silently join the finding lifecycle. A targeted Watch
	// of one workload should not refresh an unrelated host finding merely
	// because Pulse supplied the host as supporting evidence.
	findingScope            map[string]bool
	findingsMu              sync.Mutex
	findings                []*Finding
	newFindingIDs           []string
	assessments             []PatrolFindingAssessment
	queriedFindingIDs       []string
	queriedFindings         []tools.PatrolFindingInfo
	resolvedIDs             []string
	rejectedCount           int
	checkedFindings         bool
	completeFindingSnapshot bool
}

func (a *patrolFindingCreatorAdapter) setFindingScope(resourceIDs []string) {
	if a == nil {
		return
	}
	scope := make(map[string]bool, len(resourceIDs))
	for _, resourceID := range resourceIDs {
		if resourceID = strings.TrimSpace(resourceID); resourceID != "" {
			scope[resourceID] = true
		}
	}
	a.findingScope = scope
}

func newPatrolFindingCreatorAdapterState(p *PatrolService, snap patrolRuntimeState, objectiveContexts ...*aicontracts.PatrolObjectiveContext) *patrolFindingCreatorAdapter {
	var objectiveContext *aicontracts.PatrolObjectiveContext
	if len(objectiveContexts) > 0 {
		objectiveContext = objectiveContexts[0]
	}
	return &patrolFindingCreatorAdapter{
		patrol:           p,
		snap:             snap,
		objectiveContext: clonePatrolObjectiveContext(objectiveContext),
	}
}

func (a *patrolFindingCreatorAdapter) CreateFinding(input tools.PatrolFindingInput) (string, bool, error) {
	if err := a.validateFindingResourceIdentity(input); err != nil {
		return "", false, err
	}
	if canonical, repaired := a.canonicalizeUnknownFindingResource(input); repaired {
		log.Info().
			Str("submitted_resource_id", input.ResourceID).
			Str("canonical_resource_id", canonical.ResourceID).
			Str("resource_type", canonical.ResourceType).
			Msg("AI Patrol: Repaired unknown finding resource ID from exact scoped identity")
		input = canonical
	}
	if canonical, repaired := a.canonicalizeNameAsFindingID(input); repaired {
		log.Info().
			Str("submitted_resource_id", input.ResourceID).
			Str("canonical_resource_id", canonical.ResourceID).
			Msg("AI Patrol: Filed a finding given a resource name as its ID under that resource's ID")
		input = canonical
	}
	if !a.findingInCurrentScope(&Finding{ResourceID: input.ResourceID, ResourceName: input.ResourceName}) {
		return "", false, a.findingScopeRejection(input)
	}

	// Map severity
	var sev FindingSeverity
	switch strings.ToLower(input.Severity) {
	case "critical":
		sev = FindingSeverityCritical
	case "warning":
		sev = FindingSeverityWarning
	case "watch":
		sev = FindingSeverityWatch
	default:
		sev = FindingSeverityInfo
	}

	// Map category
	var cat FindingCategory
	switch strings.ToLower(input.Category) {
	case "performance":
		cat = FindingCategoryPerformance
	case "capacity":
		cat = FindingCategoryCapacity
	case "reliability":
		cat = FindingCategoryReliability
	case "backup":
		cat = FindingCategoryBackup
	case "security":
		cat = FindingCategorySecurity
	default:
		cat = FindingCategoryGeneral
	}

	// Normalize key for stable dedup
	normalizedKey := normalizeFindingKey(input.Key)
	if normalizedKey == "" {
		normalizedKey = normalizeFindingKey(input.Title)
		if normalizedKey == "" {
			normalizedKey = "llm-finding"
		}
	}

	// Generate stable ID
	id := generateFindingID(input.ResourceID, string(cat), normalizedKey)
	if a.patrol != nil && a.patrol.findings != nil {
		id = a.patrol.findings.continuedFindingID(id, input.ResourceID, cat, normalizedKey)
	}
	if a.isNewFindingID(id) {
		return id, true, &tools.PatrolFindingAlreadyReportedError{FindingID: id}
	}

	finding := &Finding{
		ID:               id,
		Key:              normalizedKey,
		Severity:         sev,
		Category:         cat,
		ResourceID:       input.ResourceID,
		ResourceName:     input.ResourceName,
		ResourceType:     input.ResourceType,
		Node:             a.storageNode(input.ResourceID),
		Title:            input.Title,
		Description:      input.Description,
		Impact:           input.Impact,
		Recommendation:   input.Recommendation,
		Evidence:         input.Evidence,
		Source:           "ai-analysis",
		ObjectiveContext: clonePatrolObjectiveContext(a.objectiveContext),
	}
	if a.findingOwnedByAlerts(finding) {
		return id, false, &tools.PatrolFindingOwnedByAlertsError{FindingID: id}
	}
	if err := a.patrol.proxmoxGuestStopOwnsFinding(finding); err != nil {
		return id, false, err
	}

	// Inline validation: check if finding is actionable against current metrics
	if !a.isActionable(finding) {
		// Determine which metric caused rejection for logging and metrics
		rejectedMetric := "unknown"
		keyLower := strings.ToLower(finding.Key)
		titleLower := strings.ToLower(finding.Title)
		if strings.Contains(keyLower, "cpu") || strings.Contains(titleLower, "cpu") {
			rejectedMetric = "cpu"
		} else if strings.Contains(keyLower, "memory") || strings.Contains(keyLower, "mem") || strings.Contains(titleLower, "memory") {
			rejectedMetric = "memory"
		} else if strings.Contains(keyLower, "disk") || strings.Contains(keyLower, "storage") || strings.Contains(titleLower, "disk") {
			rejectedMetric = "disk"
		}
		a.findingsMu.Lock()
		a.rejectedCount++
		a.findingsMu.Unlock()
		GetPatrolMetrics().RecordFindingRejected(input.ResourceType, rejectedMetric)
		log.Info().
			Str("finding_id", id).
			Str("title", input.Title).
			Str("resource", input.ResourceName).
			Str("resource_type", input.ResourceType).
			Str("rejected_metric", rejectedMetric).
			Msg("AI Patrol: Finding rejected by threshold validation")

		// Broadcast rejection to stream consumers
		a.patrol.broadcast(PatrolStreamEvent{
			Type:    "finding_rejected",
			Content: fmt.Sprintf("Finding rejected: %s on %s (metric %s below threshold)", input.Title, input.ResourceName, rejectedMetric),
		})

		return id, false, fmt.Errorf("finding rejected: metrics do not support this finding (below actionable thresholds)")
	}

	// Record finding via PatrolService
	isNew := a.patrol.recordFindingDuringPatrol(finding)
	if a.patrol.findings.Get(id) == nil {
		// Folded into an open finding: that one is what this run reported.
		if merged := a.patrol.findings.equivalentOpen(finding); merged != nil {
			id, finding = merged.ID, merged
		}
	}

	// Track for run stats
	a.trackCollectedFinding(finding)
	if isNew {
		a.trackNewFindingID(id)
	}

	return id, isNew, nil
}

// storageNode is the node a storage is on, or "" when resourceID is not a
// storage, its node is unknown, or the nodes share it.
func (a *patrolFindingCreatorAdapter) storageNode(resourceID string) string {
	token := canonicalPatrolScopeToken(resourceID)
	if token == "" {
		return ""
	}
	if rs := a.snap.readState; rs != nil {
		for _, storage := range rs.StoragePools() {
			if canonicalPatrolScopeToken(storage.ID()) != token && canonicalPatrolScopeToken(storage.SourceID()) != token {
				continue
			}
			if storage.Shared() {
				return ""
			}
			return storage.Node()
		}
		return ""
	}
	for _, storage := range a.snap.Storage {
		if canonicalPatrolScopeToken(storage.ID) == token && !storage.Shared {
			return strings.TrimSpace(storage.Node)
		}
	}
	return ""
}

// validateFindingResourceIdentity rejects a model-authored resource ID/name
// pair when each value resolves uniquely to a different same-type runtime
// resource. Either value can be copied incorrectly, so core must not guess
// which one the provider intended. Returning a validation error lets the
// bounded finding repair turn submit one coherent canonical identity instead
// of persisting duplicate incidents against sibling resources.
func (a *patrolFindingCreatorAdapter) validateFindingResourceIdentity(input tools.PatrolFindingInput) error {
	if a == nil || strings.TrimSpace(input.ResourceID) == "" || strings.TrimSpace(input.ResourceName) == "" {
		return nil
	}

	resourceIDToken := canonicalPatrolScopeToken(input.ResourceID)
	resourceNameToken := canonicalPatrolScopeToken(input.ResourceName)
	resourceTypeToken := canonicalPatrolScopeToken(input.ResourceType)
	idMatches := make([]int, 0, 1)
	nameMatches := make([]int, 0, 1)
	recordIndex := 0

	patrolVisitRuntimeResources(a.snap, func(record patrolRuntimeResourceRecord) bool {
		currentIndex := recordIndex
		recordIndex++
		if resourceTypeToken != "" && canonicalPatrolScopeToken(record.resourceType) != resourceTypeToken {
			return true
		}

		for _, value := range append(append([]string(nil), record.ids...), record.aliases...) {
			if canonicalPatrolScopeToken(value) == resourceIDToken {
				idMatches = append(idMatches, currentIndex)
				break
			}
		}
		for _, alias := range record.aliases {
			if canonicalPatrolScopeToken(alias) == resourceNameToken {
				nameMatches = append(nameMatches, currentIndex)
				break
			}
		}
		return true
	})

	if len(idMatches) == 1 && len(nameMatches) == 1 && idMatches[0] != nameMatches[0] {
		return fmt.Errorf(
			"resource identity mismatch: resource_id %q and resource_name %q identify different %s resources; submit one canonical ID/name pair",
			input.ResourceID,
			input.ResourceName,
			input.ResourceType,
		)
	}
	return nil
}

// canonicalizeNameAsFindingID files a report whose resource_id is a
// resource's exact name, and none of its IDs, under that resource's ID. The
// name admits the report to scope either way, but the ID owns deduplication:
// a guest reported once as "gitea" and once by its ID was two findings. The
// name must name exactly one runtime resource of the submitted type, and that
// resource must be in the lifecycle scope.
func (a *patrolFindingCreatorAdapter) canonicalizeNameAsFindingID(input tools.PatrolFindingInput) (tools.PatrolFindingInput, bool) {
	if a == nil {
		return input, false
	}
	idToken := canonicalPatrolScopeToken(input.ResourceID)
	typeToken := canonicalPatrolScopeToken(input.ResourceType)
	if idToken == "" {
		return input, false
	}
	// A resource already has findings filed under this name: keep their
	// lineage (and any dismissal or snooze) rather than start a second one.
	if a.patrol != nil && a.patrol.findings != nil && a.patrol.findings.HasFindingsForResource(strings.TrimSpace(input.ResourceID)) {
		return input, false
	}
	inScope := a.lifecycleScope()
	isID := false
	named := 0
	canonicalID := ""
	patrolVisitRuntimeResources(a.snap, func(record patrolRuntimeResourceRecord) bool {
		for _, id := range record.ids {
			if canonicalPatrolScopeToken(id) == idToken {
				isID = true
			}
		}
		if typeToken != "" && canonicalPatrolScopeToken(record.resourceType) != typeToken {
			return true
		}
		for _, alias := range record.aliases {
			if canonicalPatrolScopeToken(alias) != idToken {
				continue
			}
			named++
			canonicalID = patrolRecordScopedID(record, inScope)
			break
		}
		return true
	})
	if isID || named != 1 || canonicalID == "" {
		return input, false
	}
	input.ResourceID = canonicalID
	return input, true
}

// lifecycleScope reports whether an ID is in the finding lifecycle scope, as
// findingInCurrentScope reads it for an ID alone, with the inventory built once.
func (a *patrolFindingCreatorAdapter) lifecycleScope() func(string) bool {
	if len(a.findingScope) > 0 {
		return func(id string) bool { return a.findingScope[id] }
	}
	scoped := patrolRuntimeKnownResources(a.snap)
	return func(id string) bool { return len(scoped) == 0 || scoped[id] }
}

// patrolRecordScopedID is a record's first ID in the lifecycle scope. Records
// list their canonical ID first, so a full run and a scoped run file under the
// same ID.
func patrolRecordScopedID(record patrolRuntimeResourceRecord, inScope func(string) bool) string {
	for _, id := range record.ids {
		if id = strings.TrimSpace(id); id != "" && inScope(id) {
			return id
		}
	}
	return ""
}

// findingScopeRejection explains a refused report. A resource_id that names
// no resource is not out of scope, it is a guess: the triage tables name
// resources without IDs, and a model filed "ct/gitea" for three guests at once,
// was told the resource was outside the scope, and gave up. That answer names
// the in-scope resources the report mentions, with their IDs.
func (a *patrolFindingCreatorAdapter) findingScopeRejection(input tools.PatrolFindingInput) error {
	idToken := canonicalPatrolScopeToken(input.ResourceID)
	mentioned := " " + patrolFindingWords(input.ResourceID+" "+input.ResourceName) + " "
	known := false
	var candidates []string
	seen := map[string]bool{}
	inScope := a.lifecycleScope()
	patrolVisitRuntimeResources(a.snap, func(record patrolRuntimeResourceRecord) bool {
		for _, value := range append(append([]string(nil), record.ids...), record.aliases...) {
			if idToken != "" && canonicalPatrolScopeToken(value) == idToken {
				known = true
			}
		}
		id := patrolRecordScopedID(record, inScope)
		if id == "" || seen[id] {
			return true
		}
		for _, alias := range record.aliases {
			words := patrolFindingWords(alias)
			if len(words) < 3 || !strings.Contains(mentioned, " "+words+" ") {
				continue
			}
			seen[id] = true
			candidates = append(candidates, fmt.Sprintf("%s is %s (%s)", strings.TrimSpace(alias), id, record.resourceType))
			break
		}
		return true
	})
	if known {
		return fmt.Errorf("resource %s is outside the requested patrol finding scope", input.ResourceID)
	}
	sort.Strings(candidates)
	if len(candidates) > 5 {
		candidates = candidates[:5]
	}
	hint := "pulse_query gives each resource's ID."
	if len(candidates) > 0 {
		hint = "In this run: " + strings.Join(candidates, "; ") + "."
	}
	return fmt.Errorf("resource_id %q is not a Pulse resource ID. %s File one finding per resource, under its own resource_id and resource_name", input.ResourceID, hint)
}

// patrolFindingWords lowercases a value and keeps only its letters and digits,
// one space between words.
func patrolFindingWords(value string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(value), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// canonicalizeUnknownFindingResource repairs only a redundant model-authored
// ID transcription error. The submitted ID must match no current resource,
// while the exact submitted name must resolve to one same-type runtime record
// that is already admitted to the finding lifecycle scope. A real out-of-scope
// ID, an ambiguous name, or a type mismatch remains rejected. This preserves
// the scope boundary without making stable finding identity depend on perfect
// copying of a long canonical handle.
func (a *patrolFindingCreatorAdapter) canonicalizeUnknownFindingResource(input tools.PatrolFindingInput) (tools.PatrolFindingInput, bool) {
	if a == nil || strings.TrimSpace(input.ResourceID) == "" || strings.TrimSpace(input.ResourceName) == "" {
		return input, false
	}
	if a.findingInCurrentScope(&Finding{ResourceID: input.ResourceID}) {
		return input, false
	}
	// The name alone can admit a report, and an ID that names nothing is a
	// miscopy or a guess either way: a registry ID filed as is would be closed
	// as removed by the next run (findingResourceInInventory), and a guess such
	// as "node/pmxlab" would split the resource's findings from those filed
	// under its ID. Findings already filed under the submitted ID keep it.
	if a.patrol != nil && a.patrol.findings != nil && a.patrol.findings.HasFindingsForResource(strings.TrimSpace(input.ResourceID)) {
		return input, false
	}

	resourceIDToken := canonicalPatrolScopeToken(input.ResourceID)
	resourceNameToken := canonicalPatrolScopeToken(input.ResourceName)
	resourceTypeToken := canonicalPatrolScopeToken(input.ResourceType)
	type match struct {
		canonicalID string
	}
	matches := make([]match, 0, 1)
	submittedIDKnown := false
	nameMatchCount := 0

	patrolVisitRuntimeResources(a.snap, func(record patrolRuntimeResourceRecord) bool {
		for _, value := range append(append([]string(nil), record.ids...), record.aliases...) {
			if canonicalPatrolScopeToken(value) == resourceIDToken {
				submittedIDKnown = true
			}
		}
		if resourceTypeToken != "" && canonicalPatrolScopeToken(record.resourceType) != resourceTypeToken {
			return true
		}

		nameMatches := false
		for _, alias := range record.aliases {
			if canonicalPatrolScopeToken(alias) == resourceNameToken {
				nameMatches = true
				break
			}
		}
		if !nameMatches {
			return true
		}
		nameMatchCount++

		recordInScope := len(a.findingScope) == 0
		canonicalID := ""
		for _, id := range record.ids {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if canonicalID == "" {
				canonicalID = id
			}
			if a.findingScope[id] {
				recordInScope = true
				canonicalID = id
				break
			}
		}
		if recordInScope && canonicalID != "" {
			matches = append(matches, match{canonicalID: canonicalID})
		}
		return true
	})

	if submittedIDKnown || nameMatchCount != 1 || len(matches) != 1 {
		return input, false
	}
	input.ResourceID = matches[0].canonicalID
	return input, true
}

func (a *patrolFindingCreatorAdapter) findingOwnedByAlerts(finding *Finding) bool {
	if finding == nil || finding.ResourceType != "app-container" || finding.Category != FindingCategoryReliability {
		return false
	}

	state := ""
	finishedJob := false
	for _, row := range patrolAppContainerRows(a.snap, nil) {
		if row.id == finding.ResourceID || row.name == finding.ResourceID || row.name == finding.ResourceName {
			state = strings.ToLower(strings.TrimSpace(row.status))
			finishedJob = row.finishedJob
			break
		}
	}
	switch state {
	case "exited", "stopped", "dead", "offline":
	default:
		return false
	}
	// The alert subsystem raises no state alert for a container it reads as a
	// finished job, so no alert owns this stopped state and none will. A
	// report that the container should be running is then the only word
	// Pulse has on it, and dropping it as alert-owned would leave the
	// operator with neither.
	if finishedJob {
		return false
	}

	// The stable key is the finding's machine-readable classification. Keep
	// this boundary deterministic and deliberately avoid scanning prose:
	// deeper issues often mention that a container stopped in their evidence,
	// but keys such as oom-killed or invalid-configuration describe separate
	// operator work and must remain reportable.
	keyParts := strings.FieldsFunc(normalizeFindingKey(finding.Key), func(r rune) bool { return r == '-' })
	for i, part := range keyParts {
		switch part {
		case "exited", "stopped", "dead", "offline", "unavailable", "down":
			return true
		case "not":
			if i+1 < len(keyParts) && keyParts[i+1] == "running" {
				return true
			}
		}
	}
	return false
}

func (a *patrolFindingCreatorAdapter) findingInCurrentScope(finding *Finding) bool {
	if finding == nil {
		return false
	}
	// Runtime findings are deliberately seeded into every Patrol run because
	// they describe Patrol's own ability to observe the requested scope rather
	// than an inventory resource. Keep lifecycle scope aligned with that seed:
	// the model may record a terminal assessment, while the existing runtime
	// finding guards still prohibit manual or infrastructure remediation.
	if patrolFindingUsesSyntheticRuntimeResource(finding) {
		return true
	}
	if len(a.findingScope) > 0 {
		return a.findingScope[finding.ResourceID] || a.findingScope[finding.ResourceName]
	}
	scopedResources := patrolRuntimeKnownResources(a.snap)
	return len(scopedResources) == 0 || scopedResources[finding.ResourceID] || scopedResources[finding.ResourceName]
}

func (a *patrolFindingCreatorAdapter) trackCollectedFinding(finding *Finding) {
	if finding == nil {
		return
	}
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	for index, existing := range a.findings {
		if existing != nil && existing.ID == finding.ID {
			a.findings[index] = finding
			return
		}
	}
	a.findings = append(a.findings, finding)
}

func (a *patrolFindingCreatorAdapter) trackNewFindingID(findingID string) {
	if findingID == "" {
		return
	}
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	for _, existingID := range a.newFindingIDs {
		if existingID == findingID {
			return
		}
	}
	a.newFindingIDs = append(a.newFindingIDs, findingID)
}

func (a *patrolFindingCreatorAdapter) isNewFindingID(findingID string) bool {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	for _, newFindingID := range a.newFindingIDs {
		if newFindingID == findingID {
			return true
		}
	}
	return false
}

// AssessFinding records the model's explicit terminal verdict for an existing
// finding in this run. Present refreshes the durable finding heartbeat and
// current evidence, resolved delegates to the existing fail-closed verifier,
// and uncertain remains a run-owned assessment without mutating the finding.
func (a *patrolFindingCreatorAdapter) AssessFinding(input tools.PatrolFindingAssessmentInput) error {
	finding := a.patrol.findings.Get(input.FindingID)
	if finding == nil || !finding.IsActive() {
		finding = a.resolveAssessableFinding(input.FindingID)
	}
	if finding == nil {
		return fmt.Errorf(
			"finding %s not found or no longer active; pass one of the active finding ids exactly: %s",
			input.FindingID, strings.Join(a.activeScopedFindingIDs(), ", "))
	}
	if !a.findingInCurrentScope(finding) {
		return fmt.Errorf("finding %s is outside the current patrol scope", input.FindingID)
	}
	if a.isNewFindingID(finding.ID) {
		return &tools.PatrolFindingAlreadyDecidedError{FindingID: finding.ID}
	}

	verdict := strings.ToLower(strings.TrimSpace(input.Verdict))
	assessment := PatrolFindingAssessment{
		FindingID:  finding.ID,
		Verdict:    verdict,
		Evidence:   strings.TrimSpace(input.Evidence),
		Reason:     strings.TrimSpace(input.Reason),
		AssessedAt: time.Now().UTC(),
	}
	a.findingsMu.Lock()
	for _, existing := range a.assessments {
		if existing.FindingID == assessment.FindingID {
			a.findingsMu.Unlock()
			return fmt.Errorf("finding %s already has verdict %s in this patrol run", assessment.FindingID, existing.Verdict)
		}
	}
	a.findingsMu.Unlock()

	switch verdict {
	case "present":
		refreshed := *finding
		refreshed.Evidence = assessment.Evidence
		if a.objectiveContext != nil {
			refreshed.ObjectiveContext = clonePatrolObjectiveContext(a.objectiveContext)
		}
		if a.patrol.recordFindingDuringPatrol(&refreshed) {
			return fmt.Errorf("finding %s unexpectedly became a new finding during assessment", assessment.FindingID)
		}
		if stored := a.patrol.findings.Get(assessment.FindingID); stored != nil {
			a.trackCollectedFinding(stored)
		}
	case "resolved":
		if err := a.ResolveFinding(assessment.FindingID, assessment.Reason+": "+assessment.Evidence); err != nil {
			return err
		}
	case "uncertain":
		// Intentionally no finding mutation. The run-owned assessment protects
		// this ID from absence-based stale reconciliation and keeps it active.
	default:
		return fmt.Errorf("invalid finding assessment verdict %q", verdict)
	}

	a.findingsMu.Lock()
	a.assessments = append(a.assessments, assessment)
	a.findingsMu.Unlock()
	log.Info().
		Str("finding_id", assessment.FindingID).
		Str("verdict", assessment.Verdict).
		Msg("AI Patrol: Existing finding assessed")
	return nil
}

// resolveAssessableFinding maps a model-mangled finding ID onto the single
// active in-scope finding it unambiguously identifies. Weak models routinely
// drop the key prefix ("update-analysis-docker:") or the digest tail from the
// long canonical IDs, which used to fail the whole run's verdict contract.
// Only an unambiguous match resolves; hallucinated or ambiguous IDs stay
// unresolved so the fail-closed contract holds.
func (a *patrolFindingCreatorAdapter) resolveAssessableFinding(rawID string) *Finding {
	id := strings.TrimSpace(rawID)
	// Short fragments are too likely to collide to trust as identification.
	if len(id) < 8 {
		return nil
	}
	var match *Finding
	for _, f := range a.patrol.findings.GetActive(FindingSeverityInfo) {
		if f == nil || !f.IsActive() || !a.findingInCurrentScope(f) {
			continue
		}
		candidate := strings.EqualFold(f.ID, id) ||
			strings.HasSuffix(f.ID, ":"+id) ||
			strings.HasSuffix(f.ID, "/"+id) ||
			strings.HasPrefix(f.ID, id) ||
			strings.Contains(f.ID, ":"+id+"/")
		if !candidate {
			continue
		}
		if match != nil {
			return nil
		}
		match = f
	}
	return match
}

// activeScopedFindingIDs lists the assessable finding IDs so a failed lookup
// tells the model exactly what to retry with instead of leaving it guessing.
func (a *patrolFindingCreatorAdapter) activeScopedFindingIDs() []string {
	const maxListed = 20
	var ids []string
	for _, f := range a.patrol.findings.GetActive(FindingSeverityInfo) {
		if f == nil || !f.IsActive() || !a.findingInCurrentScope(f) {
			continue
		}
		ids = append(ids, f.ID)
		if len(ids) == maxListed {
			break
		}
	}
	if len(ids) == 0 {
		return []string{"(none active in scope)"}
	}
	return ids
}

// actionabilityThreshold returns the threshold below which a metric finding is rejected as noise.
// It reads user-configured PatrolThresholds (Watch level = lowest alarm tier) and falls back
// to hardcoded defaults (50/60/70) if the threshold is zero or unset.
// The resourceType parameter selects between node-level and guest-level thresholds where both exist.
func (a *patrolFindingCreatorAdapter) actionabilityThreshold(metric, resourceType string) float64 {
	a.patrol.mu.RLock()
	thresholds := a.patrol.thresholds
	a.patrol.mu.RUnlock()

	isNode := resourceType == "node"

	switch metric {
	case "cpu":
		// Only node-level CPU threshold exists; used for all resource types.
		if thresholds.NodeCPUWatch > 0 {
			return thresholds.NodeCPUWatch
		}
		return 50.0
	case "memory":
		if isNode {
			if thresholds.NodeMemWatch > 0 {
				return thresholds.NodeMemWatch
			}
		} else {
			if thresholds.GuestMemWatch > 0 {
				return thresholds.GuestMemWatch
			}
		}
		return 60.0
	case "disk":
		if thresholds.GuestDiskWatch > 0 {
			return thresholds.GuestDiskWatch
		}
		return 70.0
	case "storage":
		if thresholds.StorageWatch > 0 {
			return thresholds.StorageWatch
		}
		return 70.0
	default:
		return 50.0
	}
}

// isBaselineAnomaly checks if the given value is anomalously high compared to the learned
// baseline for this resource/metric. Returns true only for upward anomalies (rising above
// baseline), since dropping usage is not concerning. Returns false if baseline data is
// unavailable or insufficient.
func (a *patrolFindingCreatorAdapter) isBaselineAnomaly(resourceID, metric string, value float64) bool {
	a.patrol.mu.RLock()
	store := a.patrol.baselineStore
	a.patrol.mu.RUnlock()

	if store == nil {
		return false
	}

	severity, _, bl := store.CheckAnomaly(resourceID, metric, value)
	if severity == baseline.AnomalyNone || bl == nil {
		return false
	}

	// Only flag upward anomalies (value above baseline mean)
	return value > bl.Mean
}

// isActionable validates a finding against current metrics (inline version of the old
// validateAIFindings + isActionableFinding logic).
// Uses user-configured thresholds from PatrolThresholds and baseline anomaly detection
// as a second-chance check for findings below the threshold but statistically anomalous.
func (a *patrolFindingCreatorAdapter) isActionable(f *Finding) bool {
	resourceMetrics, hasInventory := a.actionabilityResourceMetrics()

	// Reject findings for resources that no longer exist in the current infrastructure.
	// Only enforce when we have state data (avoid rejecting during empty/error states).
	metrics, hasMetrics := resourceMetrics[f.ResourceID]
	if !hasMetrics {
		// The metric tables cover Proxmox nodes, guests, storage and disks. A
		// container, a standalone machine or a backup server is in the
		// inventory without being in them, and must not borrow the readings of
		// a guest that happens to share its name.
		known := patrolRuntimeKnownResources(a.snap)
		if !known[f.ResourceID] {
			metrics, hasMetrics = resourceMetrics[f.ResourceName]
			if !hasMetrics && hasInventory && !known[f.ResourceName] {
				// Resource not found — it may have been deleted. Reject the finding.
				return false
			}
		}
	}

	// Allow critical findings without metric threshold checks
	if f.Severity == FindingSeverityCritical {
		return true
	}
	// Allow backup and reliability findings without metric threshold checks
	if f.Category == FindingCategoryBackup || f.Category == FindingCategoryReliability {
		return true
	}

	if !hasMetrics {
		return true // no readings to judge against — benefit of doubt
	}

	key := strings.ToLower(f.Key)
	titleLower := strings.ToLower(f.Title)

	// CPU check
	if strings.Contains(key, "cpu") || strings.Contains(titleLower, "cpu") {
		if cpu, ok := metrics["cpu"]; ok && cpu < a.actionabilityThreshold("cpu", f.ResourceType) {
			// Below threshold — check if anomalous (statistically unusual spike)
			if a.isBaselineAnomaly(f.ResourceID, "cpu", cpu) {
				return true
			}
			return false
		}
	}
	// Memory check
	if strings.Contains(key, "memory") || strings.Contains(key, "mem") || strings.Contains(titleLower, "memory") {
		if mem, ok := metrics["memory"]; ok && mem < a.actionabilityThreshold("memory", f.ResourceType) {
			if a.isBaselineAnomaly(f.ResourceID, "memory", mem) {
				return true
			}
			return false
		}
	}
	// Disk/storage check
	if strings.Contains(key, "disk") || strings.Contains(key, "storage") || strings.Contains(titleLower, "disk") {
		if disk, ok := metrics["disk"]; ok && disk < a.actionabilityThreshold("disk", f.ResourceType) {
			if a.isBaselineAnomaly(f.ResourceID, "disk", disk) {
				return true
			}
			return false
		}
		if usage, ok := metrics["usage"]; ok && usage < a.actionabilityThreshold("storage", f.ResourceType) {
			if a.isBaselineAnomaly(f.ResourceID, "storage", usage) {
				return true
			}
			return false
		}
	}

	return true
}

func (a *patrolFindingCreatorAdapter) actionabilityResourceMetrics() (map[string]map[string]float64, bool) {
	return patrolActionabilityResourceMetrics(a.snap)
}

func (a *patrolFindingCreatorAdapter) ResolveFinding(findingID, reason string) error {
	finding := a.patrol.findings.Get(findingID)
	if finding == nil {
		return fmt.Errorf("finding %s not found or already resolved", findingID)
	}

	if !a.findingInCurrentScope(finding) {
		return fmt.Errorf("finding %s is outside the current patrol scope", findingID)
	}

	// A model-owned lifecycle verdict must not override contradictory current
	// provider state. Container health is already present in the exact Patrol
	// snapshot and needs no heuristic verifier or model interpretation: when a
	// health finding's resource still reports a non-healthy value, closure is
	// false and must fail before any durable mutation. This also protects the
	// legacy direct-resolve compatibility handler if an older caller reaches it.
	if findingDescribesAppContainerHealth(finding) {
		for _, row := range patrolAppContainerRows(a.snap, nil) {
			if row.id != finding.ResourceID && row.name != finding.ResourceID && row.name != finding.ResourceName {
				continue
			}
			health := strings.ToLower(strings.TrimSpace(row.health))
			if health != "" && health != "healthy" {
				return fmt.Errorf(
					"cannot resolve %s: current provider state still reports container health %s",
					findingID, health,
				)
			}
			break
		}
	}

	if IsPatrolWatchFinding(finding) {
		return fmt.Errorf("cannot resolve %s: it comes from a watch the operator set, which clears it when its own checks pass", findingID)
	}
	if IsPatrolRequestedFinding(finding) {
		return fmt.Errorf("cannot resolve %s: it comes from an update schedule the operator set, and clears when they save that again", findingID)
	}

	// Event/persistent categories (backup, reliability, security, general)
	// must not be auto-resolved on absence — see the contract at
	// findings.go:CategorySupportsStaleAutoResolve. Before today's gate,
	// the LLM could call patrol_resolve_finding for a backup-failed finding
	// because its current investigation didn't surface a fresh failure
	// signal, and the next run's detector would re-detect the same
	// unresolved task. The "Backup failed" finding flapped 10x in a day
	// before this gate landed.
	//
	// For these categories, when a deterministic verifier exists for the
	// finding's key, run it before honoring the LLM's resolve. If the
	// verifier says the failure signal is still present, reject — the
	// underlying issue hasn't actually cleared. If the verifier confirms
	// the signal is gone, the LLM's resolve is grounded in real evidence.
	// Findings without a verifier fall through to the current trust-the-LLM
	// behavior to avoid regressing categories we haven't built verifiers
	// for yet.
	if !CategorySupportsStaleAutoResolve(finding.Category) && a.patrol.hasDeterministicVerifierForKey(finding.Key) {
		verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer verifyCancel()
		verified, verifyErr := a.patrol.VerifyFixResolved(verifyCtx, finding.ResourceID, finding.ResourceType, finding.Key, findingID)
		if verifyErr != nil {
			// Fail closed. Resolution of an event/persistent finding is
			// effectively permanent (next detection will register as a
			// regression, inflating counters and re-running the cycle the
			// rest of this branch's work spent commits closing). If the
			// deterministic verifier cannot confidently say the failure
			// signal is gone, we don't have grounds to honor the LLM's
			// judgment, even charitably — the LLM's "current investigation
			// didn't surface a fresh failure" is exactly the signal that
			// produced the bogus auto_resolved → re-detected cycles in
			// the first place. Surfacing the error back to the tool lets
			// the LLM choose to retry or escalate to the operator instead.
			log.Info().
				Err(verifyErr).
				Str("finding_id", findingID).
				Str("category", string(finding.Category)).
				Str("key", finding.Key).
				Msg("AI Patrol: rejected LLM resolve — deterministic verifier was inconclusive (fail closed)")
			return fmt.Errorf("cannot resolve %s: deterministic verification was inconclusive (%v). Confirm the underlying issue is actually fixed by running the verifier separately, or let the operator mark resolved", findingID, verifyErr)
		}
		if !verified {
			log.Info().
				Str("finding_id", findingID).
				Str("category", string(finding.Category)).
				Str("key", finding.Key).
				Msg("AI Patrol: rejected LLM resolve — deterministic verifier still detects the failure signal")
			return fmt.Errorf("cannot resolve %s: the failure signal is still present according to deterministic verification. Fix the underlying issue and re-run, do not resolve based on absence in the current investigation", findingID)
		}
	}

	// Performance and capacity findings may clear when a reading is no longer
	// there, but not while the current reading still shows the problem.
	if CategorySupportsStaleAutoResolve(finding.Category) && a.patrol.hasDeterministicVerifierForKey(finding.Key) {
		verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer verifyCancel()
		if recovered, err := a.patrol.verifyFixDeterministically(verifyCtx, finding, finding.ResourceID, finding.ResourceType, finding.Key, findingID); err == nil && !recovered {
			return fmt.Errorf("cannot resolve %s: the current reading still shows the problem. Assess it as present, or as uncertain if other evidence disagrees", findingID)
		}
	}

	resolved := a.patrol.findings.Resolve(findingID, true)
	if !resolved {
		return fmt.Errorf("finding %s not found or already resolved", findingID)
	}

	// Notify unified store
	a.patrol.mu.RLock()
	resolveUnified := a.patrol.unifiedFindingResolver
	a.patrol.mu.RUnlock()
	if resolveUnified != nil {
		resolveUnified(findingID)
	}

	a.findingsMu.Lock()
	a.resolvedIDs = append(a.resolvedIDs, findingID)
	a.findingsMu.Unlock()

	log.Info().
		Str("finding_id", findingID).
		Str("reason", reason).
		Msg("AI Patrol: Finding resolved via patrol tool")
	return nil
}

func findingDescribesAppContainerHealth(finding *Finding) bool {
	if finding == nil || finding.ResourceType != "app-container" {
		return false
	}
	classification := strings.ToLower(strings.Join([]string{
		finding.Key,
		finding.Title,
		finding.Description,
	}, " "))
	return strings.Contains(classification, "health")
}

func (a *patrolFindingCreatorAdapter) GetActiveFindings(resourceID, minSeverity string) []tools.PatrolFindingInfo {
	a.findingsMu.Lock()
	a.checkedFindings = true
	if strings.TrimSpace(resourceID) == "" {
		minimum := strings.ToLower(strings.TrimSpace(minSeverity))
		if minimum == "" || minimum == "info" {
			a.completeFindingSnapshot = true
		}
	}
	a.findingsMu.Unlock()

	var minSev FindingSeverity
	switch strings.ToLower(minSeverity) {
	case "critical":
		minSev = FindingSeverityCritical
	case "warning":
		minSev = FindingSeverityWarning
	case "watch":
		minSev = FindingSeverityWatch
	default:
		minSev = FindingSeverityInfo
	}

	active := a.patrol.findings.GetActive(minSev)
	var result []tools.PatrolFindingInfo
	for _, f := range active {
		if resourceID != "" && f.ResourceID != resourceID && f.ResourceName != resourceID {
			continue
		}
		if !a.findingInCurrentScope(f) {
			continue
		}
		info := tools.PatrolFindingInfo{
			ID:           f.ID,
			Key:          f.Key,
			Severity:     string(f.Severity),
			Category:     string(f.Category),
			ResourceID:   f.ResourceID,
			ResourceName: f.ResourceName,
			ResourceType: f.ResourceType,
			Title:        f.Title,
			Description:  f.Description,
			DetectedAt:   f.DetectedAt.Format("2006-01-02 15:04"),
		}
		result = append(result, info)
		a.findingsMu.Lock()
		seen := false
		for _, findingID := range a.queriedFindingIDs {
			if findingID == f.ID {
				seen = true
				break
			}
		}
		if !seen {
			a.queriedFindingIDs = append(a.queriedFindingIDs, f.ID)
			a.queriedFindings = append(a.queriedFindings, info)
		}
		a.findingsMu.Unlock()
	}
	return result
}

// establishCoreFindingSnapshot loads the complete active-finding set for the
// exact caller-requested lifecycle scope before the model runs. This is core
// plumbing, not a diagnostic decision: the resulting snapshot is the same
// deduplication and assessment boundary previously established by a mandatory
// patrol_get_findings model call.
func (a *patrolFindingCreatorAdapter) establishCoreFindingSnapshot() []tools.PatrolFindingInfo {
	if a == nil {
		return nil
	}
	return a.GetActiveFindings("", "")
}

func (a *patrolFindingCreatorAdapter) HasCheckedFindings() bool {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	return a.checkedFindings
}

func (a *patrolFindingCreatorAdapter) HasCompleteFindingSnapshot() bool {
	if a == nil {
		return false
	}
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	return a.completeFindingSnapshot
}

// getCollectedFindings returns all findings created during this patrol run.
func (a *patrolFindingCreatorAdapter) getCollectedFindings() []*Finding {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	result := make([]*Finding, len(a.findings))
	copy(result, a.findings)
	return result
}

// getResolvedCount returns the number of findings resolved during this patrol run.
func (a *patrolFindingCreatorAdapter) getResolvedCount() int {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	return len(a.resolvedIDs)
}

// getReportedFindingIDs returns the IDs of all findings created/re-reported this run.
func (a *patrolFindingCreatorAdapter) getReportedFindingIDs() []string {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	ids := make([]string, len(a.findings))
	for i, f := range a.findings {
		ids[i] = f.ID
	}
	return ids
}

// getNewFindingIDs returns findings whose durable lifecycle began in this run.
// Re-reported findings are intentionally excluded because they still require
// an explicit existing-finding verdict.
func (a *patrolFindingCreatorAdapter) getNewFindingIDs() []string {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	result := make([]string, len(a.newFindingIDs))
	copy(result, a.newFindingIDs)
	return result
}

// getResolvedIDs returns the IDs of findings explicitly resolved by the LLM this run.
func (a *patrolFindingCreatorAdapter) getResolvedIDs() []string {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	result := make([]string, len(a.resolvedIDs))
	copy(result, a.resolvedIDs)
	return result
}

func (a *patrolFindingCreatorAdapter) getAssessments() []PatrolFindingAssessment {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	result := make([]PatrolFindingAssessment, len(a.assessments))
	copy(result, a.assessments)
	return result
}

func (a *patrolFindingCreatorAdapter) getQueriedFindingIDs() []string {
	a.findingsMu.Lock()
	defer a.findingsMu.Unlock()
	result := make([]string, len(a.queriedFindingIDs))
	copy(result, a.queriedFindingIDs)
	return result
}

// dispatchPatrolInvestigations advances model-reported findings from the
// completed Watch stage into Pro investigation. It must be called only after
// the Watch run record is durable and run-scoped executor state has unwound.
func (p *PatrolService) dispatchPatrolInvestigations(result *AIAnalysisResult) {
	if p == nil || p.findings == nil {
		return
	}
	// A slot can also free without one of Patrol's own investigations ending,
	// for example after a manual re-investigation. The end of a run is the
	// backstop for findings still waiting, and they go first: they were
	// turned away before this run's findings existed.
	p.startDeferredInvestigations()
	if result == nil {
		return
	}
	seen := make(map[string]bool, len(result.Findings))
	for _, candidate := range result.Findings {
		if candidate == nil || candidate.ID == "" || seen[candidate.ID] {
			continue
		}
		seen[candidate.ID] = true
		if stored := p.findings.Get(candidate.ID); stored != nil {
			p.MaybeInvestigateFinding(stored)
		}
	}
}

// findingKeyAliases maps directional synonyms the LLM plausibly assigns onto
// the canonical verifier vocabulary (the verifyFixDeterministically switch),
// so deduplication and deterministic verification meet on one key. Only
// unambiguous aliases belong here — node-offline is NOT guest-unreachable
// and pbs-job-failed is NOT backup-failed; mapping those would point the
// verifier at the wrong resource model.
var findingKeyAliases = map[string]string{
	"app-container-health-check-failed": "health-check-failed",
	"app-container-unhealthy":           "health-check-failed",
	"container-health-check-failed":     "health-check-failed",
	"container-health-failed":           "health-check-failed",
	"container-health-failing":          "health-check-failed",
	"container-health-unhealthy":        "health-check-failed",
	"container-unhealthy":               "health-check-failed",
	"failing-health-check":              "health-check-failed",
	"health-check-failing":              "health-check-failed",
	"healthcheck-failed":                "health-check-failed",
	"high-cpu":                          "cpu-high",
	"high-memory":                       "memory-high",
	"high-disk":                         "disk-high",
	"unhealthy-container":               "health-check-failed",
}

func isContainerHealthFailureKey(key string) bool {
	hasHealth := false
	hasContainerOrCheck := false
	hasFailure := false
	for _, token := range strings.Split(key, "-") {
		switch token {
		case "app", "docker":
			// Bounded resource-family modifiers.
		case "container", "check":
			hasContainerOrCheck = true
		case "healthcheck":
			hasHealth = true
			hasContainerOrCheck = true
		case "health":
			hasHealth = true
		case "failed", "failing", "failure", "unhealthy":
			hasFailure = true
		default:
			return false
		}
	}
	return hasHealth && hasContainerOrCheck && hasFailure
}

func normalizeFindingKey(key string) string {
	if key == "" {
		return ""
	}
	key = strings.TrimSpace(strings.ToLower(key))
	if key == "" {
		return ""
	}
	key = strings.ReplaceAll(key, "_", "-")
	key = strings.ReplaceAll(key, " ", "-")
	var b strings.Builder
	for _, r := range key {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	normalized := strings.Trim(b.String(), "-")
	if isContainerHealthFailureKey(normalized) {
		return "health-check-failed"
	}
	if canonical, ok := findingKeyAliases[normalized]; ok {
		return canonical
	}
	return normalized
}

// investigationRunGrace covers work after the orchestrator's own deadline,
// such as recording the failure, before Patrol treats a run as abandoned.
const investigationRunGrace = 5 * time.Minute

// investigationRunCeiling is the longest one investigation may legitimately
// run: the effective configured timeout plus grace.
func (p *PatrolService) investigationRunCeiling() time.Duration {
	timeout := aicontracts.DefaultInvestigationConfig().Timeout
	if p.aiService != nil {
		if cfg := p.aiService.GetConfig(); cfg != nil {
			timeout = cfg.GetPatrolInvestigationTimeout()
		}
	}
	return timeout + investigationRunGrace
}

// recoverStuckInvestigations releases findings left in "running" by a run that
// is no longer live, so they can be investigated again. This handles an
// investigation goroutine that panicked or hung, and a run cut short by a
// restart before it could update the finding.
func (p *PatrolService) recoverStuckInvestigations() {
	if p.findings == nil {
		return
	}
	ceiling := p.investigationRunCeiling()
	orchestrator := p.GetInvestigationOrchestrator()
	now := time.Now()
	active := p.findings.GetActive(FindingSeverityWarning)
	recovered := 0
	for _, f := range active {
		if f.InvestigationStatus != string(InvestigationStatusRunning) {
			continue
		}
		result, stuck := stuckInvestigationResult(f, orchestrator, ceiling, now)
		if !stuck || !p.findings.RecoverStuckInvestigation(f.ID, f.InvestigationSessionID, result.runStartedAt, result.status, result.outcome, now) {
			continue
		}
		recovered++
		log.Warn().
			Str("finding_id", f.ID).
			Str("resource", f.ResourceName).
			Str("outcome", string(result.outcome)).
			Msg("AI Patrol: Recovered stuck investigation")
		// The recovered run is finalized here: a run whose session closed
		// without its close reaching the finding, such as one a restart
		// interrupted after it planned a fix, and a run that ran past its limit
		// without closing. If that run does close later, its close lands and
		// finalizes it again with its own result.
		if result.session != nil {
			p.closeInvestigationRun(f.ID, result.session)
		}
	}
	if recovered > 0 {
		log.Info().Int("recovered", recovered).
			Msg("AI Patrol: Recovered stuck investigations")
	}
}

// stuckInvestigation is how to close a run that is no longer live.
// runStartedAt is the start of the run's session, zero when the orchestrator
// holds none, so the store can check the run belongs to the finding's current
// occurrence before it applies the session's result. session is the run's
// session as it is finalized after recovery: closed, or failed as of the sweep
// for a run that ran past its limit.
type stuckInvestigation struct {
	status       InvestigationStatus
	outcome      InvestigationOutcome
	runStartedAt time.Time
	session      *InvestigationSession
}

// stuckInvestigationResult reports whether a finding marked as running has a
// run that is no longer live, and how to close it. The orchestrator's session
// for that run decides liveness and, once the run is closed, its result.
// Restarts are recorded as interrupted rather than timed out, but the run
// still spends its attempt: a run that crashes Pulse must not retry forever.
func stuckInvestigationResult(f *Finding, orchestrator InvestigationOrchestrator, ceiling time.Duration, now time.Time) (stuckInvestigation, bool) {
	if orchestrator == nil {
		// No session to consult: measure from the last recorded investigation.
		if f.LastInvestigatedAt == nil || now.Sub(*f.LastInvestigatedAt) < ceiling {
			return stuckInvestigation{}, false
		}
		return stuckInvestigation{status: InvestigationStatusFailed, outcome: InvestigationOutcomeTimedOut}, true
	}
	session, known := recordedInvestigationSession(orchestrator, f)
	if !known {
		return stuckInvestigation{}, false
	}
	if session == nil {
		// The orchestrator records its session before it marks the finding as
		// running, so a run it holds no record of ended with an earlier process.
		return stuckInvestigation{status: InvestigationStatusFailed, outcome: InvestigationOutcomeInterrupted}, true
	}
	closed := stuckInvestigation{status: InvestigationStatusFailed, outcome: InvestigationOutcomeTimedOut, runStartedAt: session.StartedAt}
	switch session.Status {
	case aicontracts.InvestigationStatusPending, aicontracts.InvestigationStatusRunning:
		// A live run keeps the timeout it started with, so a timeout lowered
		// since then does not cut it short.
		limit := session.StartedAt.Add(ceiling)
		if session.Deadline != nil {
			limit = session.Deadline.Add(investigationRunGrace)
		}
		if now.Before(limit) {
			return stuckInvestigation{}, false
		}
		closed.session = abandonedInvestigationSession(session, now)
		return closed, true
	}
	closed.session = session
	if session.Outcome == aicontracts.OutcomeInterrupted {
		// Closed when the orchestrator restarted, or cancelled by shutdown.
		closed.outcome = InvestigationOutcomeInterrupted
		return closed, true
	}
	// The orchestrator closed the run without updating the finding. Its own
	// update follows the close at once, so give it time to land first.
	closedAt := session.StartedAt
	if session.CompletedAt != nil {
		closedAt = *session.CompletedAt
	}
	if now.Sub(closedAt) < investigationRunGrace {
		return stuckInvestigation{}, false
	}
	if session.Outcome != "" {
		// The session holds the run's result; the finding never received it.
		// Without one the run closed with no result, such as past its limit.
		closed.status = InvestigationStatus(session.Status)
		closed.outcome = InvestigationOutcome(session.Outcome)
	}
	return closed, true
}

// abandonedRunError is the error a run the stuck-run sweep gave up on shows.
const abandonedRunError = "Patrol stopped waiting for this investigation after it ran past its time limit."

// abandonedInvestigationSession is a run's session as the stuck-run sweep gives
// the run up at now: failed and timed out, because it ran past its limit without
// closing. The orchestrator's own session is left as it is.
func abandonedInvestigationSession(session *InvestigationSession, now time.Time) *InvestigationSession {
	abandoned := *session
	abandoned.Status = aicontracts.InvestigationStatusFailed
	if abandoned.Outcome == "" {
		abandoned.Outcome = aicontracts.OutcomeTimedOut
	}
	abandoned.CompletedAt = &now
	if strings.TrimSpace(abandoned.Error) == "" {
		abandoned.Error = abandonedRunError
	}
	return &abandoned
}

// investigationStoreProvider is implemented by orchestrators that expose their
// session store, which holds every recorded run of a finding.
type investigationStoreProvider interface {
	GetStore() aicontracts.InvestigationStore
}

// recordedInvestigationSession returns the orchestrator's session for the run
// a finding names, or nil when the orchestrator holds no record of it. known
// is false when the orchestrator cannot tell: it does not expose its store,
// and a different run is the finding's latest.
func recordedInvestigationSession(orchestrator InvestigationOrchestrator, f *Finding) (session *InvestigationSession, known bool) {
	if provider, ok := orchestrator.(investigationStoreProvider); ok {
		if store := provider.GetStore(); store != nil {
			return aicontracts.FindInvestigationSessionByFindingAndSessionID(store, f.ID, f.InvestigationSessionID), true
		}
	}
	latest := orchestrator.GetInvestigationByFinding(f.ID)
	switch {
	case latest == nil:
		return nil, true
	case latest.SessionID == f.InvestigationSessionID:
		return latest, true
	default:
		return nil, false
	}
}

// retryTimedOutInvestigations re-triggers investigation for findings that failed due to timeout.
// Called at the end of each patrol run to give timed-out investigations another chance
// without waiting for the full 1-hour cooldown.
func (p *PatrolService) retryTimedOutInvestigations() {
	if p.findings == nil {
		return
	}
	active := p.findings.GetActive(FindingSeverityWarning)
	retried := 0
	for _, f := range active {
		if f.InvestigationStatus != string(InvestigationStatusFailed) {
			continue
		}
		if f.InvestigationOutcome != string(InvestigationOutcomeTimedOut) {
			continue
		}
		p.MaybeInvestigateFinding(f)
		retried++
	}
	if retried > 0 {
		log.Info().Int("retried", retried).
			Msg("AI Patrol: Retried timed-out investigations")
	}
}

// maxPatrolActivationBacklogInvestigations bounds the one-time catch-up that
// runs when Patrol moves out of Watch Only. Existing findings can be numerous;
// activation must not turn that backlog into an unbounded burst of model work.
const maxPatrolActivationBacklogInvestigations = 3

// ReconcileActionableFindingBacklog starts a bounded, deterministic set of
// investigations for findings that were detected while Patrol was in Watch
// Only. Normal patrol runs continue to own subsequent retry and discovery.
func (p *PatrolService) ReconcileActionableFindingBacklog() int {
	if p == nil || p.findings == nil {
		return 0
	}
	p.mu.RLock()
	orchestrator := p.investigationOrchestrator
	aiService := p.aiService
	p.mu.RUnlock()
	if orchestrator == nil || aiService == nil || aiService.GetConfig() == nil ||
		aiService.GetEffectivePatrolAutonomyLevel() == "monitor" {
		return 0
	}

	available := maxPatrolActivationBacklogInvestigations - orchestrator.GetRunningCount()
	if available <= 0 {
		return 0
	}
	findings := p.findings.GetActive(FindingSeverityWarning)
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].Severity != findings[j].Severity {
			return findings[i].Severity == FindingSeverityCritical
		}
		if !findings[i].DetectedAt.Equal(findings[j].DetectedAt) {
			return findings[i].DetectedAt.Before(findings[j].DetectedAt)
		}
		return findings[i].ID < findings[j].ID
	})

	started := 0
	for _, finding := range findings {
		if started >= available {
			break
		}
		if p.maybeInvestigateFinding(finding) {
			started++
		}
	}
	if started > 0 {
		log.Info().Int("started", started).Int("eligible_backlog", len(findings)).
			Msg("AI Patrol: Reconciled actionable findings after autonomy activation")
	}
	return started
}

// MaybeInvestigateFinding checks if a finding should be investigated and triggers investigation if so
// This is called both during scheduled patrol runs and when alert-triggered findings are created
func (p *PatrolService) MaybeInvestigateFinding(f *Finding) {
	p.maybeInvestigateFinding(f)
}

func (p *PatrolService) maybeInvestigateFinding(f *Finding) bool {
	if p == nil || f == nil {
		return false
	}
	p.mu.RLock()
	orchestrator := p.investigationOrchestrator
	aiService := p.aiService
	p.mu.RUnlock()

	// No orchestrator configured
	if orchestrator == nil {
		return false
	}

	// Get autonomy level from AI config
	if aiService == nil {
		return false
	}
	// Findings and freed slots still arrive here after AI is turned off, from
	// a check or an investigation that was going on. They start nothing new.
	if cfg := aiService.GetConfig(); cfg == nil || !cfg.Enabled {
		return false
	}
	autonomyLevel := aiService.GetEffectivePatrolAutonomyLevel()

	// Check if finding should be investigated
	if !f.ShouldInvestigate(autonomyLevel) {
		return false
	}

	// Check if we can start another investigation (concurrency limit). A
	// finding turned away here is owed an investigation: remember it and start
	// it when a slot frees, instead of waiting for a later run to report it.
	if !orchestrator.CanStartInvestigation() {
		deferred := p.findings != nil && p.findings.DeferInvestigation(f.ID, time.Now())
		log.Info().
			Str("finding_id", f.ID).
			Bool("queued", deferred).
			Msg("Investigation slot busy: finding will be investigated when a slot frees")
		return false
	}

	// Convert Finding to shared finding type for the investigation orchestrator
	invFinding := f.ToCoreFinding()

	// Attach the operator-set state for the finding's resource so the
	// orchestrator's reasoning can incorporate the operator's
	// commitments (intentionally offline, never auto-remediate, active
	// maintenance window). Without this, Patrol can propose fixes that
	// contradict the operator's intent — the action broker refuses
	// them downstream (slice 33's `resource_remediation_locked:`), but
	// the proposal shouldn't have happened in the first place. The
	// projection is also the data path "Pulse uses the privileged
	// context" that defines the product's differentiation.
	if p.findings != nil {
		now := time.Now()
		if projection, ok := p.findings.OperatorStateProjectionFor(f.ResourceID, now); ok {
			ctx := &aicontracts.FindingOperatorContext{
				IntentionallyOffline: projection.IntentionallyOffline,
				NeverAutoRemediate:   projection.NeverAutoRemediate,
			}
			if window := projection.MaintenanceWindow; window != nil {
				ctx.MaintenanceWindowActive = !now.Before(window.StartAt) && now.Before(window.EndAt)
				start := window.StartAt
				end := window.EndAt
				ctx.MaintenanceStartAt = &start
				ctx.MaintenanceEndAt = &end
				ctx.MaintenanceReason = window.Reason
			}
			// Attach only when something meaningful is set —
			// otherwise leave the field nil so the orchestrator can
			// branch on absence rather than on zero values.
			if ctx.IntentionallyOffline ||
				ctx.NeverAutoRemediate ||
				ctx.MaintenanceStartAt != nil ||
				ctx.MaintenanceWindowActive {
				invFinding.OperatorContext = ctx
			}
		}
	}

	// Trigger investigation in background with a timeout to prevent indefinite runs.
	// Track with WaitGroup so graceful shutdown can wait for completion.
	p.investigationWg.Add(1)
	go func() {
		defer p.investigationWg.Done()

		// Re-read autonomy level at execution time to avoid using a stale value
		// captured before the goroutine was scheduled.
		currentCfg := aiService.GetConfig()
		if currentCfg == nil {
			log.Warn().Str("finding_id", f.ID).Msg("AI config unavailable at investigation start, aborting")
			return
		}
		currentAutonomy := aiService.GetEffectivePatrolAutonomyLevel()

		// The orchestrator enforces the configured investigation timeout; this
		// outer deadline is a safety net, so it follows that timeout rather than
		// cutting longer configured or subscription-agent runs short.
		ctx, cancel := context.WithTimeout(context.Background(), currentCfg.GetPatrolInvestigationTimeout()+investigationRunGrace)
		defer cancel()
		// The run is finalized when it closes, successfully or not, through
		// the orchestrator's findings store (FinalizeInvestigationRun), not
		// here: a failed run that planned a fix still needs its record, its
		// unified finding and the approval push.
		if err := orchestrator.InvestigateFinding(ctx, invFinding, currentAutonomy); err != nil {
			log.Error().
				Err(err).
				Str("finding_id", f.ID).
				Msg("Investigation ended with an error")
			// The slot check above is advisory. Two findings can pass it
			// together and the orchestrator then admits one. The other never
			// ran, so it waits for the slot like any finding turned away.
			if p.findings != nil && !orchestrator.CanStartInvestigation() {
				if latest := p.findings.Get(f.ID); latest != nil && latest.ShouldInvestigate(currentAutonomy) {
					p.findings.DeferInvestigation(f.ID, time.Now())
				}
			}
		}
		// This run's slot is free again.
		p.startDeferredInvestigations()

		// Typed remediation now flows exclusively through the action
		// proposal channel: the investigation's ActionReference points at
		// the canonical action audit, so no command-shaped remediation
		// plan artifact is generated from investigation prose.
	}()

	log.Info().
		Str("finding_id", f.ID).
		Str("severity", string(f.Severity)).
		Str("resource", f.ResourceName).
		Str("autonomy_level", autonomyLevel).
		Msg("Triggered autonomous investigation for finding")
	return true
}

// SetInvestigationRunCloser sets how a closed run is finalized. Pulse's API
// layer reconciles the run's action from the action audit, then calls
// FinalizeInvestigationRun. Without a closer a run is finalized as it is.
func (p *PatrolService) SetInvestigationRunCloser(closer func(findingID string, session *InvestigationSession)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.investigationRunCloser = closer
}

func (p *PatrolService) closeInvestigationRun(findingID string, session *InvestigationSession) {
	p.mu.RLock()
	closer := p.investigationRunCloser
	p.mu.RUnlock()
	if closer != nil {
		closer(findingID, session)
		return
	}
	p.FinalizeInvestigationRun(findingID, session)
}

// FinalizeInvestigationRun projects a run that has just closed, successfully or
// not, onto the finding: it rebuilds the durable record from the run's final
// session, publishes the unified finding and, when the run left a planned fix
// awaiting approval, asks the operator to approve it, once per action. It runs
// when the run's close lands on the finding or the stuck-run sweep recovers a
// run whose session closed, so a manual re-investigation and a run that failed
// after planning are finalized like any other run. A run the finding no longer
// names, because a newer run or occurrence took it over, is not finalized.
func (p *PatrolService) FinalizeInvestigationRun(findingID string, session *InvestigationSession) {
	if p == nil || p.findings == nil || session == nil {
		return
	}
	latest := p.findings.Get(findingID)
	if latest == nil || latest.InvestigationSessionID != session.SessionID || !latest.IsCurrentInvestigation(session) {
		return
	}
	p.storeFindingInvestigationRecord(latest.ID, session, false)
	// A newer run or occurrence can take the finding while the record is
	// written, and the store then refuses this run's record.
	latest = p.findings.Get(findingID)
	if latest == nil || latest.InvestigationSessionID != session.SessionID || !latest.IsCurrentInvestigation(session) {
		return
	}
	p.mu.RLock()
	pushUnified := p.unifiedFindingCallback
	resolveUnified := p.unifiedFindingResolver
	pushCb := p.pushNotifyCallback
	p.mu.RUnlock()
	// Sync the closed run to the unified store, so fix verification and
	// resolution show as a closed loop in the UI.
	if pushUnified != nil {
		pushUnified(latest)
	}
	if latest.ResolvedAt != nil && resolveUnified != nil {
		resolveUnified(latest.ID)
	}
	// An action's outcome, such as a verified fix, is pushed once when its
	// transition is reconciled (PublishFindingLifecycleUpdate), not here.
	if pushCb != nil && latest.InvestigationOutcome == string(InvestigationOutcomeFixQueued) &&
		session.Action != nil && session.Action.State == "pending_approval" &&
		p.claimApprovalRequest(session.Action.ActionID, time.Now()) {
		pushCb(relay.NewActionDecisionNotification(session.Action.ActionID, latest.Title))
	}
}

// approvalRequestMemory is how long an action's approval request is
// remembered, comfortably past any plan's expiry.
const approvalRequestMemory = 24 * time.Hour

// claimApprovalRequest reports whether an approval request for actionID may be
// sent: once per action, so a run finalized again, as when a late close lands
// after the stuck-run sweep recovered the run, does not ask twice.
func (p *PatrolService) claimApprovalRequest(actionID string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, at := range p.approvalRequests {
		if now.Sub(at) > approvalRequestMemory {
			delete(p.approvalRequests, id)
		}
	}
	if _, requested := p.approvalRequests[actionID]; requested {
		return false
	}
	if p.approvalRequests == nil {
		p.approvalRequests = make(map[string]time.Time)
	}
	p.approvalRequests[actionID] = now
	return true
}

// RefreshFindingInvestigationRecord preserves the latest investigation and
// reconciled action in the durable record shared by product surfaces.
func (p *PatrolService) RefreshFindingInvestigationRecord(findingID string, session *InvestigationSession) bool {
	return p.storeFindingInvestigationRecord(findingID, session, true)
}

func (p *PatrolService) storeFindingInvestigationRecord(findingID string, session *InvestigationSession, preserveEvidence bool) bool {
	if p == nil || p.findings == nil {
		return false
	}
	finding := p.findings.Get(findingID)
	if finding == nil {
		return false
	}
	record := BuildFindingInvestigationRecord(finding, session)
	// Later action transitions update lifecycle facts, not the evidence and
	// diagnosis captured when this investigation completed. The current finding
	// may no longer retain all of that original context after restart.
	if previous := finding.InvestigationRecord; preserveEvidence && previous != nil && previous.ID == record.ID {
		retained := previous.NormalizeCollections()
		// A record its run's close finalized stays closed: a later projection
		// of the action, read from a session the orchestrator has not closed,
		// such as one the stuck-run sweep gave up on, must not reopen it.
		if !investigationRecordStatusIsTerminal(retained.Status) || investigationRecordStatusIsTerminal(record.Status) {
			retained.Status = record.Status
		}
		retained.Outcome = record.Outcome
		retained.Action = record.Action
		retained.Verification = record.Verification
		record = &retained
	} else {
		p.mu.RLock()
		engine := p.remediationEngine
		p.mu.RUnlock()
		if engine != nil {
			if plan := engine.GetPlanForFinding(findingID); plan != nil {
				record.Rollback = AggregatePlanRollbackSteps(plan)
			}
		}
	}
	if reflect.DeepEqual(finding.InvestigationRecord, record) {
		return false
	}
	return p.findings.UpdateInvestigationRecord(findingID, record)
}

// PublishFindingLifecycleUpdate projects reconciled records to the unified
// finding owner. Repairing a stale record alone must not repeat outcome pushes.
func (p *PatrolService) PublishFindingLifecycleUpdate(findingID string, outcomeChanged bool) {
	if p == nil || p.findings == nil {
		return
	}
	finding := p.findings.Get(findingID)
	if finding == nil {
		return
	}
	p.mu.RLock()
	pushUnified := p.unifiedFindingCallback
	resolveUnified := p.unifiedFindingResolver
	pushNotify := p.pushNotifyCallback
	p.mu.RUnlock()
	if pushUnified != nil {
		pushUnified(finding)
	}
	if finding.ResolvedAt != nil && resolveUnified != nil {
		resolveUnified(finding.ID)
	}
	if pushNotify == nil || !outcomeChanged {
		return
	}
	switch InvestigationOutcome(finding.InvestigationOutcome) {
	case InvestigationOutcomeFixVerified:
		pushNotify(relay.NewActionOutcomeNotification(finding.ID, finding.Title, "verified"))
	case InvestigationOutcomeFixVerificationFailed:
		pushNotify(relay.NewActionOutcomeNotification(finding.ID, finding.Title, "failed"))
	case InvestigationOutcomeFixVerificationUnknown:
		pushNotify(relay.NewActionOutcomeNotification(finding.ID, finding.Title, "unverified"))
	case InvestigationOutcomeFixFailed:
		pushNotify(relay.NewActionOutcomeNotification(finding.ID, finding.Title, "execution_failed"))
	}
}

// VerifyFixResolved runs a lightweight scoped patrol to check if the issue
// identified by the given finding has been resolved after a fix was executed.
// It bypasses tryStartRun (the patrol mutex) because verification runs inline
// within the investigation goroutine.
func (p *PatrolService) VerifyFixResolved(ctx context.Context, resourceID, resourceType, findingKey, findingID string) (bool, error) {
	if p == nil || !p.hasPatrolRuntimeInputs() {
		return false, fmt.Errorf("%w: no patrol runtime state available", aicontracts.ErrVerificationUnknown)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	startTime := time.Now()

	// Prefer canonical finding details from store when available.
	var finding *Finding
	if p.findings != nil && findingID != "" {
		finding = p.findings.Get(findingID)
	}
	if finding != nil {
		if resourceID == "" {
			resourceID = finding.ResourceID
		}
		if resourceType == "" {
			resourceType = finding.ResourceType
		}
		if findingKey == "" {
			findingKey = finding.Key
		}
	}

	log.Info().
		Str("finding_id", findingID).
		Str("resource_id", resourceID).
		Str("key", findingKey).
		Msg("Running deterministic verification to confirm fix")

	verified, verifyErr := p.verifyFixDeterministically(ctx, finding, resourceID, resourceType, findingKey, findingID)

	endTime := time.Now()
	duration := endTime.Sub(startTime)

	// Persist a verification run record for debugging and user transparency.
	status := "healthy"
	summary := "Verification: issue resolved"
	if verifyErr != nil {
		status = "error"
		summary = fmt.Sprintf("Verification inconclusive: %v", verifyErr)
	} else if !verified {
		status = "issues_found"
		summary = "Verification: issue still present"
	}

	verifyRecord := PatrolRunRecord{
		ID:                        fmt.Sprintf("%d", startTime.UnixNano()),
		StartedAt:                 startTime,
		CompletedAt:               endTime,
		Duration:                  duration,
		DurationMs:                duration.Milliseconds(),
		Type:                      "verification",
		TriggerReason:             string(TriggerReasonVerification),
		ScopeResourceIDs:          []string{resourceID},
		EffectiveScopeResourceIDs: []string{resourceID},
		ScopeResourceTypes:        []string{resourceType},
		ScopeContext:              fmt.Sprintf("Verifying fix for finding: %s", findingID),
		FindingID:                 findingID,
		ResourcesChecked:          1,
		NewFindings:               0,
		FindingsSummary:           summary,
		Status:                    status,
	}
	if strings.TrimSpace(resourceID) == "" {
		verifyRecord.ScopeResourceIDs = nil
		verifyRecord.EffectiveScopeResourceIDs = nil
		verifyRecord.ResourcesChecked = 0
	}
	if strings.TrimSpace(resourceType) == "" {
		verifyRecord.ScopeResourceTypes = nil
	}
	if verifyErr != nil {
		verifyRecord.ErrorCount = 1
	}
	if p.runHistoryStore != nil {
		p.runHistoryStore.Add(verifyRecord)
	}

	p.mu.Lock()
	p.lastActivity = endTime
	p.lastDuration = duration
	p.lastRunStatus = verifyRecord.Status
	p.resourcesChecked = verifyRecord.ResourcesChecked
	p.errorCount = verifyRecord.ErrorCount
	p.mu.Unlock()

	return verified, verifyErr
}

func (p *PatrolService) verifyFixDeterministically(
	ctx context.Context,
	finding *Finding,
	resourceID, resourceType, findingKey, findingID string,
) (bool, error) {
	key := normalizeFindingKey(findingKey)
	if key == "" {
		return false, fmt.Errorf("%w: missing finding key", aicontracts.ErrVerificationUnknown)
	}

	// State-only verifiers (no tools required).
	fullState := p.currentPatrolRuntimeState()
	if resolved, handled, err := verifyAPTWorkflowFinding(fullState, key, resourceID, time.Now()); handled {
		return resolved, err
	}
	switch key {
	case "backup-stale":
		ok, err := verifyBackupFreshState(fullState, resourceID)
		if err != nil {
			return false, err
		}
		return ok, nil
	case "cpu-high", "memory-high", "disk-high":
		ok, err := verifyMetricRecoveredState(fullState, p.thresholds, key, resourceID, resourceType)
		if err != nil {
			return false, err
		}
		return ok, nil
	case "guest-unreachable":
		ok, err := p.verifyGuestReachabilityState(ctx, fullState, resourceID)
		if err != nil {
			return false, err
		}
		return ok, nil
	}

	switch key {
	case "smart-failure":
		return verifyDiskHealthyState(fullState, finding, resourceID)
	case "backup-failed":
		executor, execErr := p.getExecutorForVerification()
		if execErr != nil {
			return false, execErr
		}
		return verifyBackupTasksRecovered(ctx, executor, fullState, finding, resourceID)
	default:
		return false, fmt.Errorf("%w: no deterministic verifier for key=%q (finding_id=%s)", aicontracts.ErrVerificationUnknown, key, findingID)
	}
}

// hasDeterministicVerifierForKey reports whether a deterministic
// verifier exists for the given finding key. It is the single source of
// truth consulted by both the LLM-resolve gate (ResolveFinding) and the
// verified stale-finding reconcile pass (reconcileStaleFindings), and it
// must stay aligned with the dispatch switch in verifyFixDeterministically.
// It previously listed only smart-failure and backup-failed despite the
// dispatch handling seven keys, which made the resolve gate silently skip
// verification that existed (trust-the-LLM fallback) for backup-stale and
// guest-unreachable findings.
func (p *PatrolService) hasDeterministicVerifierForKey(key string) bool {
	switch normalizeFindingKey(key) {
	case "backup-stale", "cpu-high", "memory-high", "disk-high",
		"guest-unreachable", "smart-failure", "backup-failed":
		return true
	default:
		return false
	}
}

func (p *PatrolService) getExecutorForVerification() (*tools.PulseToolExecutor, error) {
	if p == nil || p.aiService == nil {
		return nil, fmt.Errorf("%w: AI service unavailable", aicontracts.ErrVerificationUnknown)
	}
	cs := p.aiService.GetChatService()
	if cs == nil {
		return nil, fmt.Errorf("%w: chat service unavailable", aicontracts.ErrVerificationUnknown)
	}
	executorAccessor, ok := cs.(chatServiceExecutorAccessor)
	if !ok {
		return nil, fmt.Errorf("%w: chat service does not expose tool executor", aicontracts.ErrVerificationUnknown)
	}
	exec := executorAccessor.GetExecutor()
	if exec == nil {
		return nil, fmt.Errorf("%w: tool executor unavailable", aicontracts.ErrVerificationUnknown)
	}
	return exec, nil
}

// verifyDiskHealthyState reports whether the finding's disk passes its health
// check now. The disk must be found: a finding is filed on the disk itself, or
// on its host with the device as the name, and a disk nobody reports on has
// shown nothing.
func verifyDiskHealthyState(snap patrolRuntimeState, finding *Finding, resourceID string) (bool, error) {
	rid := strings.TrimSpace(resourceID)
	name := ""
	if finding != nil {
		name = strings.TrimSpace(finding.ResourceName)
	}
	var disk *patrolPhysicalDiskRow
	rows := patrolPhysicalDiskRows(snap, nil)
	for i, row := range rows {
		onHost := row.node != "" && strings.EqualFold(row.node, rid)
		if row.id == rid || (onHost && name != "" && (strings.EqualFold(row.devPath, name) || strings.EqualFold(row.name, name))) {
			disk = &rows[i]
			break
		}
	}
	if disk == nil {
		return false, fmt.Errorf("%w: disk not found for health verification (%s)", aicontracts.ErrVerificationUnknown, rid)
	}
	for _, issue := range disk.smartEvidence {
		// Reallocated sectors and cable errors are lifetime counts, which stay
		// after the cause is gone. The others describe the disk as it is.
		if !strings.HasPrefix(issue, "reallocated sectors=") && !strings.HasPrefix(issue, "UDMA CRC errors=") {
			return false, nil
		}
	}
	switch strings.ToUpper(strings.TrimSpace(disk.health)) {
	case "PASSED", "OK":
		return true, nil
	case "", "UNKNOWN":
		return false, fmt.Errorf("%w: no health reading for disk %s", aicontracts.ErrVerificationUnknown, rid)
	default:
		return false, nil
	}
}

// verifyBackupTasksRecovered reports whether backups work again for the guest
// or node a finding is about. That takes a backup that succeeded: finding no
// failed task can also mean that the task aged out or was never collected.
func verifyBackupTasksRecovered(ctx context.Context, executor *tools.PulseToolExecutor, snap patrolRuntimeState, finding *Finding, resourceID string) (bool, error) {
	rid := strings.TrimSpace(resourceID)
	args := map[string]interface{}{"type": "backup_tasks", "limit": 200}
	guest, isGuest := patrolLookupGuestRuntimeDetails(snap, rid)
	node := ""
	if isGuest && guest.vmid <= 0 {
		return false, fmt.Errorf("%w: no backup tasks are collected for %s", aicontracts.ErrVerificationUnknown, rid)
	}
	if isGuest {
		// Tasks carry the VMID, never the resource ID.
		args["guest_id"] = strconv.Itoa(guest.vmid)
	} else {
		for _, row := range patrolNodeInventoryRows(snap, nil) {
			if row.id == rid || row.name == rid {
				node = row.name
				break
			}
		}
		if node == "" {
			return false, fmt.Errorf("%w: no guest or node found for backup verification (%s)", aicontracts.ErrVerificationUnknown, rid)
		}
	}

	tc, err := executeToolCall(ctx, executor, "pulse_storage", args)
	if err != nil {
		return false, err
	}
	var data backupTask
	if err := json.Unmarshal([]byte(tc.Output), &data); err != nil {
		return false, fmt.Errorf("%w: unreadable backup tasks: %v", aicontracts.ErrVerificationUnknown, err)
	}

	type outcome struct {
		at     time.Time
		failed bool
	}
	latest := make(map[string]outcome)
	for _, task := range data.Tasks {
		if isGuest && guest.instance != "" && task.Instance != "" && !strings.EqualFold(task.Instance, guest.instance) {
			continue // The same VMID on another cluster is another guest.
		}
		if !isGuest && !strings.EqualFold(task.Node, node) {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(task.Status))
		failed := false
		switch status {
		case "", "unknown", "running", "active":
			continue
		case "ok", "success", "completed":
		default:
			// A failed task's status is its own error message.
			failed = !strings.HasPrefix(status, "warning")
		}
		// A guest inside a whole-node job can have no end time of its own.
		at, timeErr := tryParseTime(task.EndTime)
		if timeErr != nil || at.IsZero() {
			at, _ = tryParseTime(task.StartTime)
		}
		vmid := string(task.VMID)
		if previous, seen := latest[vmid]; !seen || at.After(previous.at) {
			latest[vmid] = outcome{at: at, failed: failed}
		}
	}
	if isGuest {
		// A backup newer than the failure counts, whichever job wrote it.
		failedAt := time.Time{}
		for _, last := range latest {
			if !last.failed {
				return true, nil
			}
			failedAt = last.at
		}
		if failedAt.IsZero() && finding != nil {
			failedAt = finding.DetectedAt
			if finding.LastRegressionAt != nil {
				failedAt = *finding.LastRegressionAt
			}
		}
		if failedAt.IsZero() || guest.lastBackup.IsZero() {
			if len(latest) > 0 {
				return false, nil
			}
			return false, fmt.Errorf("%w: no finished backup found for %s", aicontracts.ErrVerificationUnknown, rid)
		}
		return guest.lastBackup.After(failedAt), nil
	}
	for _, last := range latest {
		if last.failed {
			return false, nil
		}
	}
	if len(latest) == 0 {
		return false, fmt.Errorf("%w: no finished backup found for %s", aicontracts.ErrVerificationUnknown, rid)
	}
	return true, nil
}

func executeToolCall(ctx context.Context, executor *tools.PulseToolExecutor, toolName string, args map[string]interface{}) (ToolCallRecord, error) {
	if executor == nil {
		return ToolCallRecord{}, fmt.Errorf("%w: tool executor unavailable", aicontracts.ErrVerificationUnknown)
	}
	if toolName == "" {
		return ToolCallRecord{}, fmt.Errorf("%w: missing tool name", aicontracts.ErrVerificationUnknown)
	}
	if args == nil {
		args = map[string]interface{}{}
	}
	inputBytes, _ := json.Marshal(args)
	inputStr := string(inputBytes)
	start := time.Now().UnixMilli()

	result, execErr := executor.ExecuteTool(ctx, toolName, args)
	output := ""
	success := false
	var interpreted agentcapabilities.ToolResultInterpretation
	if execErr != nil {
		output = execErr.Error()
	} else {
		interpreted = agentcapabilities.InterpretToolResult(result)
		output = interpreted.Text
		success = !interpreted.IsError && !interpreted.ApprovalRequired && !interpreted.PolicyBlocked
	}
	end := time.Now().UnixMilli()

	if execErr != nil {
		return ToolCallRecord{}, fmt.Errorf("%w: tool execution failed (%s): %v", aicontracts.ErrVerificationUnknown, toolName, execErr)
	}
	if interpreted.IsError {
		return ToolCallRecord{}, fmt.Errorf("%w: tool returned error (%s): %s", aicontracts.ErrVerificationUnknown, toolName, output)
	}
	if interpreted.ApprovalRequired {
		return ToolCallRecord{}, fmt.Errorf("%w: tool requires approval (%s): %s", aicontracts.ErrVerificationUnknown, toolName, output)
	}
	if interpreted.PolicyBlocked {
		return ToolCallRecord{}, fmt.Errorf("%w: tool blocked by security policy (%s): %s", aicontracts.ErrVerificationUnknown, toolName, output)
	}
	// Most verification probes rely on parsing structured JSON outputs. If we receive
	// non-JSON text, treat verification as inconclusive rather than "resolved".
	if toolName == "pulse_storage" || toolName == "pulse_metrics" || toolName == "pulse_alerts" {
		if !isValidJSON(output) {
			return ToolCallRecord{}, fmt.Errorf("%w: tool returned non-JSON output (%s)", aicontracts.ErrVerificationUnknown, toolName)
		}
	}

	return ToolCallRecord{
		ID:        fmt.Sprintf("verify-%d", time.Now().UnixNano()),
		ToolName:  toolName,
		Input:     truncateString(inputStr, MaxToolInputSize),
		Output:    output,
		Success:   success,
		StartTime: start,
		EndTime:   end,
		Duration:  end - start,
	}, nil
}

func isValidJSON(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	if trimmed[0] != '{' && trimmed[0] != '[' {
		return false
	}
	var v interface{}
	return json.Unmarshal([]byte(trimmed), &v) == nil
}

func verifyBackupFreshState(snap patrolRuntimeState, guestID string) (bool, error) {
	vmID := strings.TrimSpace(guestID)
	if vmID == "" {
		return false, fmt.Errorf("%w: missing guest id", aicontracts.ErrVerificationUnknown)
	}

	now := time.Now()
	details, ok := patrolLookupGuestRuntimeDetails(snap, vmID)
	if !ok || details.lastBackup.IsZero() {
		// If the guest cannot be found, verification can't be concluded deterministically.
		return false, fmt.Errorf("%w: guest not found for backup verification (%s)", aicontracts.ErrVerificationUnknown, vmID)
	}

	if now.Sub(details.lastBackup) <= 48*time.Hour {
		return true, nil
	}
	return false, nil
}

func verifyMetricRecoveredState(snap patrolRuntimeState, thresholds PatrolThresholds, key, resourceID, resourceType string) (bool, error) {
	rid := strings.TrimSpace(resourceID)
	if rid == "" {
		return false, fmt.Errorf("%w: missing resource id", aicontracts.ErrVerificationUnknown)
	}

	// Use a small margin to avoid flapping around exact thresholds.
	const margin = 0.95
	metrics, ok := patrolLookupResourceMetricsForType(snap, rid, resourceType)
	if ok {
		switch key {
		case "cpu-high":
			if value, exists := metrics["cpu"]; exists {
				return value < thresholds.NodeCPUWarning*margin, nil
			}
		case "memory-high":
			value, exists := metrics["memory"]
			if !exists {
				break
			}
			if resourceType == "node" {
				return value < thresholds.NodeMemWarning*margin, nil
			}
			return value < thresholds.GuestMemWarning*margin, nil
		case "disk-high":
			if resourceType == "physical_disk" {
				if disk, exists := patrolLookupPhysicalDiskVerificationState(snap, rid); exists {
					if disk.health != "" && !strings.EqualFold(disk.health, "PASSED") && !strings.EqualFold(disk.health, "UNKNOWN") && !strings.EqualFold(disk.health, "OK") {
						return false, nil
					}
					if disk.wearout >= 0 && disk.wearout < 20 {
						return false, nil
					}
					// A hot disk recovers once it cools to the alert clear
					// value, as its disk temperature alert does.
					if !disk.temperatureLimits.cooled(disk.temperature) {
						return false, nil
					}
					// A disk last seen hot with no current reading has not
					// shown that it cooled, so its recovery is unknown.
					if disk.temperature <= 0 && !disk.temperatureLimits.cooled(disk.lastKnownTemperature) {
						return false, fmt.Errorf("%w: no current temperature reading for %s", aicontracts.ErrVerificationUnknown, rid)
					}
					return true, nil
				}
				break
			}
			if resourceType == "storage" {
				if value, exists := metrics["usage"]; exists {
					return value < thresholds.StorageWarning*margin, nil
				}
				break
			}
			if value, exists := metrics["disk"]; exists {
				return value < thresholds.GuestDiskWarn*margin, nil
			}
		}
	}

	// If we can't locate the resource, verification is inconclusive.
	return false, fmt.Errorf("%w: resource not found for metric verification (%s)", aicontracts.ErrVerificationUnknown, rid)
}

type patrolPhysicalDiskVerification struct {
	health      string
	wearout     int
	temperature int
	// lastKnownTemperature is a retained reading the current observation
	// did not collect (a disk in standby, a silent agent).
	lastKnownTemperature int
	temperatureLimits    diskTemperatureLimits
}

type patrolPhysicalDiskVisitor func(identifiers []string, verification patrolPhysicalDiskVerification) bool

func patrolLookupPhysicalDiskVerificationState(snap patrolRuntimeState, resourceID string) (patrolPhysicalDiskVerification, bool) {
	return patrolLookupPhysicalDiskVerificationWithVisitor(resourceID, func(visit patrolPhysicalDiskVisitor) bool {
		return patrolVisitPhysicalDiskVerification(snap, visit)
	})
}

func (p *PatrolService) verifyGuestReachabilityState(ctx context.Context, snap patrolRuntimeState, guestID string) (bool, error) {
	p.mu.RLock()
	prober := p.guestProber
	p.mu.RUnlock()
	if prober == nil {
		return false, fmt.Errorf("%w: guest prober not configured", aicontracts.ErrVerificationUnknown)
	}

	vmID := strings.TrimSpace(guestID)
	if vmID == "" {
		return false, fmt.Errorf("%w: missing guest id", aicontracts.ErrVerificationUnknown)
	}

	details, ok := patrolLookupGuestRuntimeDetails(snap, vmID)
	if !ok || details.node == "" || details.ip == "" {
		return false, fmt.Errorf("%w: missing node/ip for guest reachability verification (guest=%s)", aicontracts.ErrVerificationUnknown, vmID)
	}

	var agent agentexec.ConnectedAgent
	if snap.readState != nil {
		agent, ok = tools.ConnectedAgentForGuestNode(snap.readState, details.id, details.instance, details.node, prober.GetConnectedAgents())
	} else {
		agent, ok = tools.ConnectedAgentNamed(prober.GetConnectedAgents(), details.node)
	}
	if !ok || strings.TrimSpace(agent.AgentID) == "" {
		return false, fmt.Errorf("%w: no agent available for host %s", aicontracts.ErrVerificationUnknown, details.node)
	}

	results, err := prober.PingGuests(ctx, agent.AgentID, []string{details.ip})
	if err != nil {
		return false, fmt.Errorf("%w: reachability probe failed: %v", aicontracts.ErrVerificationUnknown, err)
	}
	if res, ok := results[details.ip]; ok {
		if res.Reachable {
			return true, nil
		}
		return false, nil
	}
	return false, fmt.Errorf("%w: missing ping result for %s", aicontracts.ErrVerificationUnknown, details.ip)
}

type patrolGuestRuntimeDetails struct {
	lastBackup time.Time
	id         string
	instance   string
	node       string
	ip         string
	vmid       int
}

type patrolGuestRuntimeDetailsVisitor func(identifiers []string, details patrolGuestRuntimeDetails) bool

type patrolMetricVisitor func(identifiers []string, metrics map[string]float64) bool

func patrolActionabilityResourceMetrics(snap patrolRuntimeState) (map[string]map[string]float64, bool) {
	resourceMetrics := make(map[string]map[string]float64)
	hasInventory := patrolVisitMetrics(snap, func(identifiers []string, metrics map[string]float64) bool {
		patrolRegisterResourceMetrics(resourceMetrics, metrics, identifiers...)
		return true
	})
	return patrolAugmentActionabilityMetricsWithPhysicalDisks(resourceMetrics, snap), hasInventory
}

func patrolAugmentActionabilityMetricsWithPhysicalDisks(dest map[string]map[string]float64, snap patrolRuntimeState) map[string]map[string]float64 {
	if dest == nil {
		dest = make(map[string]map[string]float64)
	}
	for _, disk := range patrolPhysicalDiskRows(snap, nil) {
		patrolRegisterResourceMetrics(dest, map[string]float64{}, disk.id, disk.name, disk.devPath, disk.model)
	}
	return dest
}

func patrolLookupGuestRuntimeDetails(snap patrolRuntimeState, guestID string) (patrolGuestRuntimeDetails, bool) {
	return patrolLookupGuestRuntimeDetailsWithVisitor(guestID, func(visit patrolGuestRuntimeDetailsVisitor) bool {
		return patrolVisitGuestRuntimeDetails(snap, visit)
	})
}

func patrolLookupResourceMetrics(snap patrolRuntimeState, resourceID string) (map[string]float64, bool) {
	return patrolLookupMetricsWithVisitor(resourceID, func(visit patrolMetricVisitor) bool {
		return patrolVisitMetrics(snap, visit)
	})
}

func patrolLookupResourceMetricsForType(snap patrolRuntimeState, resourceID, resourceType string) (map[string]float64, bool) {
	switch strings.ToLower(strings.TrimSpace(resourceType)) {
	case "node", "agent":
		return patrolLookupMetricsWithVisitor(resourceID, func(visit patrolMetricVisitor) bool {
			return patrolVisitNodeMetrics(snap, visit)
		})
	case "vm":
		return patrolLookupMetricsWithVisitor(resourceID, func(visit patrolMetricVisitor) bool {
			return patrolVisitGuestMetrics(snap, "VM", visit)
		})
	case "container", "system-container":
		return patrolLookupMetricsWithVisitor(resourceID, func(visit patrolMetricVisitor) bool {
			return patrolVisitGuestMetrics(snap, "Container", visit)
		})
	case "storage":
		return patrolLookupMetricsWithVisitor(resourceID, func(visit patrolMetricVisitor) bool {
			return patrolVisitStorageMetrics(snap, visit)
		})
	case "physical_disk":
		if metrics, ok := patrolLookupPhysicalDiskMetricsState(snap, resourceID); ok {
			return metrics, true
		}
		return nil, false
	default:
		return patrolLookupResourceMetrics(snap, resourceID)
	}
}

func patrolLookupPhysicalDiskMetricsState(snap patrolRuntimeState, resourceID string) (map[string]float64, bool) {
	if _, ok := patrolLookupPhysicalDiskVerificationState(snap, resourceID); ok {
		return map[string]float64{}, true
	}
	return nil, false
}

func patrolLookupPhysicalDiskVerificationWithVisitor(resourceID string, walk func(patrolPhysicalDiskVisitor) bool) (patrolPhysicalDiskVerification, bool) {
	found := false
	var result patrolPhysicalDiskVerification
	walk(func(identifiers []string, verification patrolPhysicalDiskVerification) bool {
		for _, identifier := range identifiers {
			if strings.TrimSpace(identifier) != strings.TrimSpace(resourceID) {
				continue
			}
			result = verification
			found = true
			return false
		}
		return true
	})
	return result, found
}

func patrolVisitPhysicalDiskVerification(snap patrolRuntimeState, visit patrolPhysicalDiskVisitor) bool {
	rows := patrolPhysicalDiskRows(snap, nil)
	for _, disk := range rows {
		if !visit([]string{disk.id, disk.name, disk.devPath, disk.model}, patrolPhysicalDiskVerification{
			health:               strings.TrimSpace(disk.health),
			wearout:              disk.wearout,
			temperature:          disk.temperature.Collected,
			lastKnownTemperature: disk.temperature.LastKnown,
			temperatureLimits:    disk.temperatureLimits,
		}) {
			return true
		}
	}
	return len(rows) > 0
}

func patrolLookupGuestRuntimeDetailsWithVisitor(guestID string, walk func(patrolGuestRuntimeDetailsVisitor) bool) (patrolGuestRuntimeDetails, bool) {
	found := false
	var result patrolGuestRuntimeDetails
	walk(func(identifiers []string, details patrolGuestRuntimeDetails) bool {
		for _, identifier := range identifiers {
			if strings.TrimSpace(identifier) != strings.TrimSpace(guestID) {
				continue
			}
			result = details
			found = true
			return false
		}
		return true
	})
	return result, found
}

func patrolVisitGuestRuntimeDetails(snap patrolRuntimeState, visit patrolGuestRuntimeDetailsVisitor) bool {
	rows := patrolGuestInventoryRows(snap, nil, nil)
	for _, guest := range rows {
		identifiers := []string{guest.id, guest.name}
		if guest.vmid > 0 {
			identifiers = append(identifiers, fmt.Sprintf("%d", guest.vmid))
		}
		if !visit(identifiers, patrolGuestRuntimeDetails{
			lastBackup: guest.lastBackup,
			id:         guest.id,
			instance:   guest.instance,
			node:       guest.node,
			ip:         guest.ip,
			vmid:       guest.vmid,
		}) {
			return true
		}
	}
	return len(rows) > 0
}

func patrolLookupMetricsWithVisitor(resourceID string, walk func(patrolMetricVisitor) bool) (map[string]float64, bool) {
	found := false
	var result map[string]float64
	walk(func(identifiers []string, metrics map[string]float64) bool {
		for _, identifier := range identifiers {
			if strings.TrimSpace(identifier) != strings.TrimSpace(resourceID) {
				continue
			}
			result = metrics
			found = true
			return false
		}
		return true
	})
	return result, found
}

func patrolVisitMetrics(snap patrolRuntimeState, visit patrolMetricVisitor) bool {
	hasInventory := false
	for _, walk := range []func(patrolRuntimeState, patrolMetricVisitor) bool{
		patrolVisitNodeMetrics,
		func(s patrolRuntimeState, v patrolMetricVisitor) bool { return patrolVisitGuestMetrics(s, "VM", v) },
		func(s patrolRuntimeState, v patrolMetricVisitor) bool {
			return patrolVisitGuestMetrics(s, "Container", v)
		},
		patrolVisitStorageMetrics,
	} {
		if walk(snap, visit) {
			hasInventory = true
		}
	}
	return hasInventory
}

func patrolVisitNodeMetrics(snap patrolRuntimeState, visit patrolMetricVisitor) bool {
	rows := patrolNodeInventoryRows(snap, nil)
	for _, node := range rows {
		metrics := map[string]float64{"cpu": node.cpu}
		if node.mem > 0 {
			metrics["memory"] = node.mem
		}
		if !visit([]string{node.id, node.name}, metrics) {
			return true
		}
	}
	return len(rows) > 0
}

func patrolVisitGuestMetrics(snap patrolRuntimeState, guestType string, visit patrolMetricVisitor) bool {
	rows := patrolGuestInventoryRows(snap, nil, nil)
	count := 0
	for _, guest := range rows {
		if guest.gType != guestType {
			continue
		}
		count++
		metrics := map[string]float64{"cpu": guest.cpu, "disk": guest.disk}
		if guest.memory.pressureKnown {
			metrics["memory"] = guest.mem
		}
		if !visit([]string{guest.id, guest.name}, metrics) {
			return true
		}
	}
	return count > 0
}

func patrolVisitStorageMetrics(snap patrolRuntimeState, visit patrolMetricVisitor) bool {
	rows := patrolStoragePoolRows(snap, nil)
	for _, storage := range rows {
		if !visit([]string{storage.id, storage.name}, map[string]float64{"usage": storage.usage}) {
			return true
		}
	}
	return len(rows) > 0
}

func patrolRegisterResourceMetrics(dest map[string]map[string]float64, metrics map[string]float64, identifiers ...string) {
	for _, identifier := range identifiers {
		identifier = strings.TrimSpace(identifier)
		if identifier == "" {
			continue
		}
		dest[identifier] = metrics
	}
}

func patrolFirstIP(ips []string) string {
	if len(ips) == 0 {
		return ""
	}
	return ips[0]
}

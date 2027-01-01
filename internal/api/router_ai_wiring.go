package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/adapters"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/approval"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/baseline"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/circuit"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/forecast"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/knowledge"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/learning"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/proxmox"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/unified"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/metrics"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/notifications"
	"github.com/rcourtman/pulse-go-rewrite/internal/relay"
	unifiedresources "github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rs/zerolog/log"
)

func normalizePatrolOrgID(orgID string) string {
	orgID = strings.TrimSpace(orgID)
	if orgID == "" {
		return "default"
	}
	return orgID
}

func (r *Router) markPatrolStarted(orgID string) bool {
	if r == nil {
		return false
	}
	orgID = normalizePatrolOrgID(orgID)
	r.patrolLifecycleMu.Lock()
	defer r.patrolLifecycleMu.Unlock()
	if r.startedPatrolOrgs == nil {
		r.startedPatrolOrgs = make(map[string]bool)
	}
	if r.startedPatrolOrgs[orgID] {
		return false
	}
	r.startedPatrolOrgs[orgID] = true
	return true
}

func (r *Router) clearPatrolStarted(orgID string) {
	if r == nil {
		return
	}
	orgID = normalizePatrolOrgID(orgID)
	r.patrolLifecycleMu.Lock()
	delete(r.startedPatrolOrgs, orgID)
	r.patrolLifecycleMu.Unlock()
}

func (r *Router) patrolCtx(ctx context.Context, orgID string) context.Context {
	orgID = normalizePatrolOrgID(orgID)
	if ctx == nil {
		return context.WithValue(context.Background(), OrgIDContextKey, orgID)
	}
	// GetOrgID reports "default" for an untagged context, so check for the tag
	// itself: an untagged context must take orgID, not the default organization.
	if existing, ok := ctx.Value(OrgIDContextKey).(string); ok && strings.TrimSpace(existing) != "" {
		return ctx
	}
	return context.WithValue(ctx, OrgIDContextKey, orgID)
}

// StartPatrol starts the AI patrol service for background infrastructure monitoring
func (r *Router) StartPatrol(ctx context.Context) {
	orgID := normalizePatrolOrgID(GetOrgID(ctx))
	r.StartPatrolForOrg(ctx, orgID)
}

// StartPatrolForOrg starts patrol/intelligence lifecycle for a specific org exactly once.
func (r *Router) StartPatrolForOrg(ctx context.Context, orgID string) {
	orgID = normalizePatrolOrgID(orgID)
	if !r.markPatrolStarted(orgID) {
		return
	}
	orgCtx := r.patrolCtx(ctx, orgID)
	if !r.startPatrolForContext(orgCtx, orgID) {
		r.clearPatrolStarted(orgID)
	}
}

// patrolLifecycleContext returns a context that carries orgID and lives as long
// as the Router, for starting Patrol from an HTTP request.
func (r *Router) patrolLifecycleContext(orgID string) context.Context {
	ctx := r.lifecycleCtx
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, OrgIDContextKey, normalizePatrolOrgID(orgID))
}

// ensurePatrolStartedForOrg starts Patrol for orgID if saved settings now allow
// it and it is not running. Startup skips an organization whose AI is not set up
// and leaves the loop off when Patrol is disabled, so without this either one
// stayed stopped until Pulse was restarted.
func (r *Router) ensurePatrolStartedForOrg(orgID string) {
	if r == nil || r.aiSettingsHandler == nil {
		return
	}
	orgID = normalizePatrolOrgID(orgID)
	ctx := r.patrolLifecycleContext(orgID)
	r.StartPatrolForOrg(ctx, orgID)

	r.patrolLifecycleMu.Lock()
	wired := r.startedPatrolOrgs[orgID]
	r.patrolLifecycleMu.Unlock()
	if !wired {
		return
	}
	// Wired at startup with Patrol off: only the loop is missing. Starting a
	// running Patrol does nothing.
	if service := r.aiSettingsHandler.GetAIService(ctx); service != nil {
		if patrol := service.GetPatrolService(); patrol != nil && !patrol.IsStarted() {
			r.aiSettingsHandler.StartPatrol(ctx)
		}
	}
}

// unifiedLifecycleFromAI converts patrol finding lifecycle events into their
// unified-store representation.
func unifiedLifecycleFromAI(events []ai.FindingLifecycleEvent) []unified.UnifiedFindingLifecycleEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]unified.UnifiedFindingLifecycleEvent, 0, len(events))
	for _, e := range events {
		out = append(out, unified.UnifiedFindingLifecycleEvent{
			At:       e.At,
			Type:     e.Type,
			Message:  e.Message,
			From:     e.From,
			To:       e.To,
			Metadata: e.Metadata,
		})
	}
	return out
}

// unifiedFindingFromAI converts a patrol ai.Finding into its unified-store
// representation. Shared by the live patrol callback and the startup sync of
// persisted findings.
func unifiedFindingFromAI(f *ai.Finding) *unified.UnifiedFinding {
	return &unified.UnifiedFinding{
		ID:                         f.ID,
		Source:                     unified.SourceAIPatrol,
		Severity:                   unified.UnifiedSeverity(f.Severity),
		Category:                   unified.UnifiedCategory(f.Category),
		ResourceID:                 f.ResourceID,
		ResourceName:               f.ResourceName,
		ResourceType:               f.ResourceType,
		Node:                       f.Node,
		Title:                      f.Title,
		Description:                f.Description,
		Impact:                     f.Impact,
		PreviousResolvedFixSummary: f.PreviousResolvedFixSummary,
		Recommendation:             f.Recommendation,
		Evidence:                   f.Evidence,
		DetectedAt:                 f.DetectedAt,
		LastSeenAt:                 f.LastSeenAt,
		ResolvedAt:                 f.ResolvedAt,
		AutoResolved:               f.AutoResolved,
		InvestigationSessionID:     f.InvestigationSessionID,
		InvestigationStatus:        f.InvestigationStatus,
		InvestigationOutcome:       f.InvestigationOutcome,
		LastInvestigatedAt:         f.LastInvestigatedAt,
		InvestigationAttempts:      f.InvestigationAttempts,
		InvestigationRecord:        f.InvestigationRecord,
		LoopState:                  f.LoopState,
		Lifecycle:                  unifiedLifecycleFromAI(f.Lifecycle),
		RegressionCount:            f.RegressionCount,
		LastRegressionAt:           f.LastRegressionAt,
		AcknowledgedAt:             f.AcknowledgedAt,
		SnoozedUntil:               f.SnoozedUntil,
		DismissedReason:            f.DismissedReason,
		UserNote:                   f.UserNote,
		Suppressed:                 f.Suppressed,
		TimesRaised:                f.TimesRaised,
		RemindAt:                   f.RemindAt,
	}
}

// canonicalResourceIDResolver is the identity-only reference resolver a
// monitor's unified read state exposes.
type canonicalResourceIDResolver interface {
	ResolveCanonicalResourceID(ref string) (string, bool)
}

// canonicalResourceAncestorResolver is the live canonical parent chain the
// same read state exposes, nearest parent first.
type canonicalResourceAncestorResolver interface {
	ResolveCanonicalResourceAncestors(ref string) []string
}

// patrolResourceOperatorStateProvider projects durable operator state onto the
// resource a Patrol finding names. Findings carry whatever resource ID their
// producer used: unified-derived findings hold the canonical hash, Patrol
// guest inventory rows hold the node-scoped Proxmox source ID, and a finding
// raised before an operator link folded its resource into another keeps the
// folded ID. Operator state is keyed by canonical ID, so the reference
// resolves before any read, as the resources API resolves it; reading the
// exact reference first would let a row left under a folded ID hide the merged
// resource's maintenance window. The resolver is the monitor's current read
// state (its published registry with saved hosts that have not reported since
// a restart overlaid, or the mock estate), the listing the resources API seeds
// from. It answers from a registry it keeps (a continuity overlay is shared
// and reused for up to two seconds while nothing it depends on changes), so
// findings do not each clone the unified listing. Only a reference it cannot
// resolve is read as given.
//
// Maintenance is the active occurrence (one-shot or recurring) covering the
// resource, resolved by the rule alert intent uses: the resource's own window
// or an ancestor's window scoped to its descendants, latest end winning. Every
// other field is the resource's own state; nothing else is inherited.
func (r *Router) patrolResourceOperatorStateProvider(orgID string) ai.ResourceOperatorStateProvider {
	return ai.ResourceOperatorStateProviderFunc(
		func(resourceRef string, now time.Time) (ai.ResourceOperatorStateProjection, bool) {
			orgStore, lookupErr := r.resourceHandlers.getStore(orgID)
			if lookupErr != nil {
				return ai.ResourceOperatorStateProjection{}, false
			}
			canonicalID := resourceRef
			readState := r.resolveMonitorForOrg(orgID).GetUnifiedStructureReadState()
			if resolver, ok := readState.(canonicalResourceIDResolver); ok {
				if resolvedID, resolved := resolver.ResolveCanonicalResourceID(resourceRef); resolved {
					canonicalID = resolvedID
				}
			}
			state, found, fetchErr := orgStore.GetResourceOperatorState(canonicalID)
			if fetchErr != nil {
				return ai.ResourceOperatorStateProjection{}, false
			}
			var own *unifiedresources.ResourceOperatorState
			var projection ai.ResourceOperatorStateProjection
			if found {
				own = &state
				projection = ai.ResourceOperatorStateProjection{
					IntentionallyOffline: state.IntentionallyOffline,
					MonitoringMode:       string(state.MonitoringMode),
					LifecycleState:       string(state.LifecycleState),
					NeverAutoRemediate:   state.NeverAutoRemediate,
					Criticality:          string(state.Criticality),
				}
				if state.LifecycleState == unifiedresources.LifecycleStateRetired {
					projection.NeverAutoRemediate = true
				}
			}
			var ancestorIDs []string
			if ancestors, ok := readState.(canonicalResourceAncestorResolver); ok {
				ancestorIDs = ancestors.ResolveCanonicalResourceAncestors(canonicalID)
			}
			coverage, covered := unifiedresources.ActiveMaintenanceCoverageAt(now, canonicalID, own, ancestorIDs, func(ancestorID string) (unifiedresources.ResourceOperatorState, bool) {
				ancestorState, ancestorFound, ancestorErr := orgStore.GetResourceOperatorState(ancestorID)
				return ancestorState, ancestorErr == nil && ancestorFound
			})
			if !covered && readState != nil {
				coverage, covered = unifiedresources.ProviderMaintenanceCoverageAt(now, readState, canonicalID)
			}
			if covered {
				projection.MaintenanceWindow = &ai.ResourceOperatorStateMaintenanceWindow{
					StartAt:   coverage.Occurrence.StartAt,
					EndAt:     coverage.Occurrence.EndAt,
					Reason:    coverage.Reason,
					SourceID:  coverage.SourceID,
					Inherited: coverage.Inherited,
				}
			}
			return projection, found || covered
		},
	)
}

// startPatrolWatches wires what Patrol needs to record a finding and tell people
// about it, then starts checking saved watches. It runs once per organization
// until Patrol is stopped, so turning AI on later does not reload findings from
// disk underneath the ones in memory.
func (r *Router) startPatrolWatches(ctx context.Context, orgID string, aiService *ai.Service, monitor *monitoring.Monitor, persistence *config.ConfigPersistence) {
	patrol := aiService.GetPatrolService()
	if patrol == nil {
		return
	}
	follow := func(m *monitoring.Monitor) { pointPatrolAtMonitor(patrol, m) }
	r.patrolLifecycleMu.Lock()
	started := r.startedWatchOrgs[orgID] != nil
	if r.startedWatchOrgs == nil {
		r.startedWatchOrgs = make(map[string]func(*monitoring.Monitor))
	}
	if !started {
		r.startedWatchOrgs[orgID] = follow
	}
	r.patrolLifecycleMu.Unlock()
	if started {
		return
	}

	// Enable findings persistence (load from disk, auto-save on changes)
	if persistence != nil {
		if err := patrol.SetFindingsPersistence(ai.NewFindingsPersistenceAdapter(persistence)); err != nil {
			log.Error().Err(err).Msg("Failed to initialize AI findings persistence")
		}
	}
	follow(monitor)

	// Wire per-resource operator-state into the findings runtime so
	// new findings raised against a resource the operator has
	// flagged (maintenance window or intentionally offline) get
	// auto-acknowledged with reason "expected_behavior". One
	// adapter call returns the full projection so adding new
	// signals later does not multiply round-trips per finding.
	// Keeps `internal/ai` clear of an
	// `internal/unifiedresources` import.
	patrol.GetFindings().SetResourceOperatorStateProvider(r.patrolResourceOperatorStateProvider(orgID))

	// Wire push notifications: patrol findings → relay client (best-effort).
	// Relay pairs mobile devices with the instance and, like alert
	// pushes, carries only the default organization's events.
	if orgID == "default" {
		patrol.SetPushNotifyCallback(func(n relay.PushNotificationPayload) {
			r.relayMu.RLock()
			client := r.relayClient
			r.relayMu.RUnlock()
			if client != nil {
				if err := client.SendPushNotification(n); err != nil {
					log.Debug().Err(err).Str("type", n.Type).Msg("Push notification send failed")
				}
			}
		})
	}

	// Wire finding notifications: new warning+ patrol findings go to
	// the operator's alert notification channels (email, webhooks,
	// Apprise), so Patrol can reach operators who do not use the
	// mobile push path. Config gating is read live per finding.
	patrol.SetFindingNotifyCallback(func(f *ai.Finding) {
		if f == nil || ai.IsDemoMode() {
			return
		}
		if ai.IsPatrolRequestedFinding(f) {
			// Somebody asked to be told about this, so the settings for
			// findings Patrol comes up with itself do not apply. One that
			// maintenance already silenced stays silent.
			if !f.IsActive() {
				return
			}
		} else if cfg := aiService.GetAIConfig(); cfg == nil || !cfg.PatrolFindingTriggersNotification(string(f.Severity)) {
			return
		}
		if nm := r.patrolFindingNotificationManager(orgID); nm != nil {
			nm.SendAlert(patrolFindingNotificationAlert(f))
		}
	})
	patrol.SetFindingResolvedCallback(func(f *ai.Finding) {
		if f == nil || f.ResolvedAt == nil || ai.IsDemoMode() {
			return
		}
		if nm := r.patrolFindingNotificationManager(orgID); nm != nil {
			// As for an alert: drop what is still waiting, then tell only the
			// destinations that got the finding.
			alert := patrolFindingNotificationAlert(f)
			nm.CancelResolvedAlert(alert)
			if f.AcknowledgedAt == nil {
				nm.SendResolvedAlert(&alerts.ResolvedAlert{Alert: alert, ResolvedTime: *f.ResolvedAt})
			}
		}
	})

	if r.resourceHandlers != nil {
		patrol.SetChangeLocks(patrolChangeLocks{orgID: orgID, resources: r.resourceHandlers})
		patrol.SetUpdateInstaller(&patrolUpdateInstaller{
			orgID: orgID, resources: r.resourceHandlers, policy: r.patrolActionPolicy,
			licensed: func() bool { return aiService.HasLicenseFeature(ai.FeatureAIAutoFix) },
			open:     func() bool { return r.organizationOpen(orgID) },
			support: func(agentID string) agentexec.HostPackageUpdateSupport {
				return r.agentExecServer.HostPackageUpdateSupportForOrganization(orgID, agentID)
			},
		})
	}

	if r.attentionHandlers != nil {
		patrol.SetBackupPostures(r.attentionHandlers.patrolBackupPostures(orgID))
	}

	patrol.StartWatches(ctx)
}

// pointPatrolAtMonitor connects Patrol's watches and findings to the alerts,
// notifications and history of the monitor in use. A full reload builds a new
// monitor, for example after a node was added, and stops the old one. A watch
// that kept the old one would raise its alerts where nobody sees them.
func pointPatrolAtMonitor(patrol *ai.PatrolService, monitor *monitoring.Monitor) {
	if monitor == nil {
		return
	}
	patrol.SetWatchHistory(patrolWatchHistory(monitor))
	owner := monitor.GetAlertManager()
	if owner != nil {
		patrol.SetAlerts(owner)
	}
	nm := monitor.GetNotificationManager()
	if nm == nil {
		return
	}
	monitor.SetAlertToldCallback(func(alert *alerts.Alert) bool {
		f := patrol.FindingThatToldAbout(alert)
		if f == nil || !nm.ReachedEveryDestination(alert, patrolFindingNotificationAlert(f)) {
			return false
		}
		patrol.LinkFindingToAlert(f.ID, alert.ID)
		return true
	})
	var alertLifecycle func(string, time.Time) alerts.NotificationOccurrenceLifecycle
	if owner != nil {
		alertLifecycle = owner.NotificationOccurrenceLifecycle
	}
	nm.SetOccurrenceLifecycleProvider(patrolFindingNotificationLifecycle(patrol.GetFindings(), alertLifecycle))
	// Patrol can discard a loaded resolved finding in its first run.
	// Persist its positive receipt fact before starting that run.
	nm.ReconcileOccurrenceReceipts()
}

// organizationOpen is false while an organization is suspended or about to be
// deleted. Requests are refused then, and so is what Patrol does by itself.
func (r *Router) organizationOpen(orgID string) bool {
	if r.multiTenant == nil || approval.NormalizeOrgID(orgID) == "default" {
		return true
	}
	org, err := r.multiTenant.LoadOrganization(orgID)
	if err != nil || org == nil {
		return false
	}
	return models.NormalizeOrgStatus(org.Status) == models.OrgStatusActive
}

// patrolActionPolicy is the organization's posture on actions that Pulse
// starts by itself.
func (r *Router) patrolActionPolicy(ctx context.Context, orgID string) (PatrolActionPolicySnapshot, error) {
	orgCtx := context.WithValue(ctx, OrgIDContextKey, approval.NormalizeOrgID(orgID))
	// Settings that can't be read count as stopped, here as everywhere else.
	stopped, _ := r.aiSettingsHandler.patrolChangesStopped(orgID)
	svc := r.aiSettingsHandler.GetAIService(orgCtx)
	if svc == nil || svc.GetConfig() == nil {
		return PatrolActionPolicySnapshot{EmergencyStop: stopped}, nil
	}
	effectiveAutonomyLevel := svc.GetEffectivePatrolAutonomyLevel()
	return PatrolActionPolicySnapshot{
		EffectiveAutonomyLevel: effectiveAutonomyLevel,
		FullModeUnlocked:       effectiveAutonomyLevel == config.PatrolAutonomyFull,
		EmergencyStop:          stopped,
	}, nil
}

// patrolWatchHistory reads the disk use history that the charts show.
func patrolWatchHistory(monitor *monitoring.Monitor) ai.PatrolWatchHistory {
	return func(resourceID string, window time.Duration) []ai.MetricPoint {
		target := monitor.MetricsTargetForResource(resourceID)
		if target == nil {
			return nil
		}
		var points []monitoring.MetricPoint
		guest := func(key, kind string) {
			points = monitor.GetGuestMetricsForChart(key, kind, target.ResourceID, window, "disk")["disk"]
		}
		switch target.ResourceType {
		case "vm":
			guest(target.ResourceID, "vm")
		case "system-container", "oci-container":
			guest(target.ResourceID, "container")
		case "app-container":
			guest("docker:"+target.ResourceID, "dockerContainer")
		case "docker-host":
			guest("dockerHost:"+target.ResourceID, "dockerHost")
		case "agent":
			guest("agent:"+target.ResourceID, "agent")
		case "node":
			points = monitor.GetNodeMetricsForChart(target.ResourceID, "disk", window)
		case "storage":
			points = monitor.GetStorageMetricsForChart(target.ResourceID, window)["usage"]
		}
		history := make([]ai.MetricPoint, 0, len(points))
		for _, point := range points {
			history = append(history, ai.MetricPoint{Timestamp: point.Timestamp, Value: point.Value})
		}
		return history
	}
}

// patrolMetricsHistory puts the stored hourly history in front of the in-memory
// readings. Those alone reach back a few hours at normal polling, and none
// survive a restart, which is too little to tell where usage is heading.
type patrolMetricsHistory struct {
	*ai.MetricsHistoryAdapter
	monitor *monitoring.Monitor
}

func (h patrolMetricsHistory) GetNodeMetrics(nodeID, metricType string, duration time.Duration) []ai.MetricPoint {
	recent := h.MetricsHistoryAdapter.GetNodeMetrics(nodeID, metricType, duration)
	return withStoredHistory(h.monitor.StoredCapacityHistory("node", nodeID, metricType, duration), recent)
}

func (h patrolMetricsHistory) GetGuestMetrics(guestID, metricType string, duration time.Duration) []ai.MetricPoint {
	stored := h.monitor.StoredCapacityHistory("vm", guestID, metricType, duration)
	if len(stored) == 0 {
		stored = h.monitor.StoredCapacityHistory("container", guestID, metricType, duration)
	}
	return withStoredHistory(stored, h.MetricsHistoryAdapter.GetGuestMetrics(guestID, metricType, duration))
}

func (h patrolMetricsHistory) GetAllStorageMetrics(storageID string, duration time.Duration) map[string][]ai.MetricPoint {
	history := h.MetricsHistoryAdapter.GetAllStorageMetrics(storageID, duration)
	if usage := withStoredHistory(h.monitor.StoredCapacityHistory("storage", storageID, "usage", duration), history["usage"]); len(usage) > 0 {
		if history == nil {
			history = make(map[string][]ai.MetricPoint, 1)
		}
		history["usage"] = usage
	}
	return history
}

// withStoredHistory keeps the stored readings from before the recent ones.
func withStoredHistory(stored []monitoring.MetricPoint, recent []ai.MetricPoint) []ai.MetricPoint {
	older := len(stored)
	if len(recent) > 0 {
		older = sort.Search(len(stored), func(i int) bool { return !stored[i].Timestamp.Before(recent[0].Timestamp) })
	}
	if older == 0 {
		return recent
	}
	joined := make([]ai.MetricPoint, 0, older+len(recent))
	joined = append(joined, stored[:older]...)
	return append(joined, recent...)
}

func (r *Router) startPatrolForContext(ctx context.Context, orgID string) bool {
	if r == nil || r.aiSettingsHandler == nil {
		return false
	}
	ctx = r.patrolCtx(ctx, orgID)
	aiService := r.aiSettingsHandler.GetAIService(ctx)
	if aiService == nil {
		return false
	}
	if orgID != "default" && aiService.GetOrgID() != orgID {
		log.Warn().
			Str("org_id", orgID).
			Str("service_org_id", aiService.GetOrgID()).
			Msg("Patrol start aborted: AI service org scope mismatch")
		return false
	}
	monitor := r.getTenantMonitor(ctx)
	if orgID != "default" && monitor == nil {
		log.Warn().
			Str("org_id", orgID).
			Msg("Patrol start aborted: tenant monitor unavailable")
		return false
	}
	persistence := r.persistenceForOrg(ctx)

	// Watches need no AI model, so they run whether or not one is set up.
	r.startPatrolWatches(ctx, orgID, aiService, monitor, persistence)
	if !aiService.IsEnabled() {
		return false
	}

	// Connect patrol to user-configured alert thresholds so it warns before alerts fire
	if monitor != nil {
		if alertManager := monitor.GetAlertManager(); alertManager != nil {
			thresholdAdapter := ai.NewAlertThresholdAdapter(alertManager)
			aiService.SetPatrolThresholdProvider(thresholdAdapter)
		}
		if incidentStore := monitor.GetIncidentStore(); incidentStore != nil {
			aiService.SetIncidentStore(incidentStore)
			r.aiSettingsHandler.SetIncidentStoreForOrg(orgID, incidentStore)
		}
	}

	// Enable patrol run history persistence
	if persistence != nil {
		if patrol := aiService.GetPatrolService(); patrol != nil {
			if err := patrol.SetRunHistoryPersistence(ai.NewPatrolHistoryPersistenceAdapter(persistence)); err != nil {
				log.Error().Err(err).Msg("Failed to initialize AI patrol run history persistence")
			}
		}
	}

	// Connect patrol to metrics history for enriched context (trends, predictions)
	if monitor != nil {
		if metricsHistory := monitor.GetMetricsHistory(); metricsHistory != nil {
			adapter := ai.NewMetricsHistoryAdapter(metricsHistory)
			if adapter != nil {
				aiService.SetMetricsHistoryProvider(patrolMetricsHistory{MetricsHistoryAdapter: adapter, monitor: monitor})
			}

			// Initialize baseline store for anomaly detection.
			baselineCfg := ai.DefaultBaselineConfig()
			if persistence != nil {
				baselineCfg.DataDir = persistence.DataDir()
			}
			baselineStore := ai.NewBaselineStore(baselineCfg)
			if baselineStore != nil {
				baselineStore.SetIDAliases(func(resourceID string) []string {
					return r.baselineIDAliases(orgID, resourceID)
				})
				aiService.SetBaselineStore(baselineStore)

				// Start background baseline learning loop
				go r.startBaselineLearning(ctx, orgID, baselineStore)
			}
		}
	}

	// Initialize operational memory (change detection and remediation logging)
	dataDir := ""
	if persistence != nil {
		dataDir = persistence.DataDir()
	}

	changeDetector := ai.NewChangeDetector(ai.ChangeDetectorConfig{
		MaxChanges: 1000,
		DataDir:    dataDir,
	})
	if changeDetector != nil {
		aiService.SetChangeDetector(changeDetector)
	}

	remediationLog := ai.NewRemediationLog(ai.RemediationLogConfig{
		MaxRecords: 500,
		DataDir:    dataDir,
	})
	if remediationLog != nil {
		aiService.SetRemediationLog(remediationLog)
	}

	// Initialize pattern and correlation detectors for AI-enabled orgs.
	if aiService.IsEnabled() {
		// Initialize pattern detector for failure prediction
		patternDetector := ai.NewPatternDetector(ai.PatternDetectorConfig{
			MaxEvents:       5000,
			MinOccurrences:  3,
			PatternWindow:   90 * 24 * time.Hour,
			PredictionLimit: 30 * 24 * time.Hour,
			DataDir:         dataDir,
		})
		if patternDetector != nil {
			aiService.SetPatternDetector(patternDetector)

			// Wire alert history to pattern detector for event tracking
			if monitor != nil {
				if alertManager := monitor.GetAlertManager(); alertManager != nil {
					alertManager.OnAlertHistory(func(alert alerts.Alert) {
						// Convert alert type to trackable event
						patternDetector.RecordFromAlert(alert.ResourceID, alert.Type+"_"+string(alert.Level), alert.StartTime)
					})
					log.Info().Msg("AI Pattern Detector: Wired to alert history for failure prediction")
				}
			}
		}

		// Initialize correlation detector for multi-resource relationships
		correlationDetector := ai.NewCorrelationDetector(ai.CorrelationConfig{
			MaxEvents:         10000,
			CorrelationWindow: 10 * time.Minute,
			MinOccurrences:    3,
			RetentionWindow:   30 * 24 * time.Hour,
			DataDir:           dataDir,
		})
		if correlationDetector != nil {
			aiService.SetCorrelationDetector(correlationDetector)

			// Wire alert history to correlation detector
			if monitor != nil {
				if alertManager := monitor.GetAlertManager(); alertManager != nil {
					alertManager.OnAlertHistory(func(alert alerts.Alert) {
						// Record as correlation event
						eventType := ai.CorrelationEventType(ai.CorrelationEventAlert)
						switch alert.Type {
						case "cpu":
							eventType = ai.CorrelationEventHighCPU
						case "memory":
							eventType = ai.CorrelationEventHighMem
						case "disk":
							eventType = ai.CorrelationEventDiskFull
						case "offline", "connectivity":
							eventType = ai.CorrelationEventOffline
						}
						correlationDetector.RecordEvent(ai.CorrelationEvent{
							ResourceID:   alert.ResourceID,
							ResourceName: alert.ResourceName,
							ResourceType: alert.Type,
							EventType:    eventType,
							Timestamp:    alert.StartTime,
							Value:        alert.Value,
						})
					})
					log.Info().Msg("AI Correlation Detector: Wired to alert history for multi-resource analysis")
				}
			}
		}
	}

	// Initialize new AI intelligence services (Phase 6)
	r.initializeAIIntelligenceServices(ctx, orgID, dataDir, monitor)

	// Wire unified finding callback AFTER initializeAIIntelligenceServices
	// (unified store is created there) and AFTER findings persistence is loaded
	patrol := aiService.GetPatrolService()
	if patrol != nil {
		if unifiedStore := r.aiSettingsHandler.GetUnifiedStoreForOrg(orgID); unifiedStore != nil {
			patrol.SetUnifiedFindingCallback(func(f *ai.Finding) bool {
				uf := unifiedFindingFromAI(f)
				_, isNew := unifiedStore.AddFromAI(uf)
				// Publish a finding.created event to the agent SSE
				// stream when the finding is new and not auto-dismissed
				// by operator-state suppression. Skip on update
				// (re-detection of an existing finding) so agents
				// aren't notified about every patrol cycle's
				// re-confirmation; skip when DismissedReason is
				// populated because the operator already said to stay
				// quiet about this resource. Fire-and-forget — slow
				// subscribers don't block the patrol loop.
				if isNew && r.agentEventBroadcaster != nil && f.DismissedReason == "" {
					r.agentEventBroadcaster.PublishFindingCreated(orgID, AgentEventFindingCreatedPayload{
						FindingID:    f.ID,
						ResourceID:   f.ResourceID,
						ResourceName: f.ResourceName,
						Severity:     string(f.Severity),
						Title:        f.Title,
						Category:     string(f.Category),
					})
				}
				return isNew
			})
			patrol.SetUnifiedFindingResolver(func(findingID string) {
				unifiedStore.Resolve(findingID)
			})
			log.Info().Msg("AI Intelligence: Patrol findings wired to unified store")

			// Sync existing findings from persistence to the unified store
			// (findings loaded from disk before the callback was set)
			existingFindings := patrol.GetFindingsHistory(nil)
			if len(existingFindings) > 0 {
				for _, f := range existingFindings {
					if f == nil {
						continue
					}
					uf := unifiedFindingFromAI(f)
					// Copy resolution timestamp if resolved
					if f.ResolvedAt != nil || f.AutoResolved {
						now := time.Now()
						if f.ResolvedAt != nil {
							uf.ResolvedAt = f.ResolvedAt
						} else {
							uf.ResolvedAt = &now
						}
					}
					unifiedStore.AddFromAI(uf)
				}
				log.Info().Int("count", len(existingFindings)).Msg("AI Intelligence: Synced existing patrol findings to unified store")
			}

			// Wire unified store for "Discuss with Assistant" finding context lookup
			r.aiHandler.SetUnifiedStoreForOrg(orgID, unifiedStore)
		}
	}

	// Finally start the actual patrol loop
	r.aiSettingsHandler.StartPatrol(ctx)

	return true
}

// initializeAIIntelligenceServices sets up the new AI intelligence subsystems
func (r *Router) initializeAIIntelligenceServices(ctx context.Context, orgID, dataDir string, monitor *monitoring.Monitor) {
	aiService := r.aiSettingsHandler.GetAIService(ctx)
	if aiService == nil || !aiService.IsEnabled() {
		return
	}
	if orgID != "default" && aiService.GetOrgID() != orgID {
		log.Warn().
			Str("org_id", orgID).
			Str("service_org_id", aiService.GetOrgID()).
			Msg("AI intelligence initialization skipped: AI service org scope mismatch")
		return
	}

	// 1. Initialize circuit breaker for resilient patrol
	circuitBreaker := circuit.NewBreaker("patrol", circuit.DefaultConfig())
	r.aiSettingsHandler.SetCircuitBreakerForOrg(orgID, circuitBreaker)
	log.Info().Msg("AI Intelligence: Circuit breaker initialized")

	// 2. Initialize learning store for feedback learning
	learningCfg := learning.LearningStoreConfig{
		DataDir: dataDir,
	}
	learningStore := learning.NewLearningStore(learningCfg)
	r.aiSettingsHandler.SetLearningStoreForOrg(orgID, learningStore)
	log.Info().Msg("AI Intelligence: Learning store initialized")

	// 4. Initialize forecast service for trend forecasting
	forecastCfg := forecast.DefaultForecastConfig()
	forecastService := forecast.NewService(forecastCfg)
	// Wire up data provider adapter
	if monitor != nil {
		if metricsHistory := monitor.GetMetricsHistory(); metricsHistory != nil {
			dataAdapter := adapters.NewForecastDataAdapter(metricsHistory)
			if dataAdapter != nil {
				forecastService.SetDataProvider(dataAdapter)
			}
		}
	}
	// Wire up resource iterator for forecast context (via ReadState)
	if monitor != nil {
		if rs := monitor.GetUnifiedReadState(); rs != nil {
			forecastService.SetResourceIterator(&forecastResourceIterator{readState: rs})
		} else {
			log.Warn().Msg("AI Intelligence: Forecast resource iterator not wired — ReadState unavailable")
		}
	}
	r.aiSettingsHandler.SetForecastServiceForOrg(orgID, forecastService)
	log.Info().Msg("AI Intelligence: Forecast service initialized")

	// 5. Initialize Proxmox event correlator
	proxmoxCfg := proxmox.DefaultEventCorrelatorConfig()
	proxmoxCfg.DataDir = dataDir
	proxmoxCorrelator := proxmox.NewEventCorrelator(proxmoxCfg)
	r.aiSettingsHandler.SetProxmoxCorrelatorForOrg(orgID, proxmoxCorrelator)
	log.Info().Msg("AI Intelligence: Proxmox event correlator initialized")

	// 7. Initialize remediation engine for AI-guided fixes (requires Pulse Pro)
	var remediationEngine aicontracts.RemediationEngine
	if isAIInvestigationEnabled() {
		remediationCfg := aicontracts.DefaultEngineConfig()
		remediationCfg.DataDir = dataDir
		if factory := getCreateRemediationEngine(); factory != nil {
			remediationEngine = factory(remediationCfg)
		}
		if remediationEngine != nil {
			// Wire up command executor (disabled by default for safety)
			cmdExecutor := adapters.NewCommandExecutorAdapter()
			remediationEngine.SetCommandExecutor(cmdExecutor)
			r.aiSettingsHandler.SetRemediationEngineForOrg(orgID, remediationEngine)
			log.Info().Msg("AI Intelligence: Remediation engine initialized (command execution disabled)")
		} else {
			// Clear any stale engine from a prior init cycle.
			r.aiSettingsHandler.SetRemediationEngineForOrg(orgID, nil)
			log.Info().Msg("AI Intelligence: Remediation engine factory not registered")
		}
	} else {
		log.Info().Msg("AI Intelligence: Remediation engine skipped (requires Pulse Pro)")
	}

	// 8. Initialize unified alert/finding system and bridge
	if monitor != nil {
		r.startUnifiedAlertBridge(orgID, aiService, monitor.GetAlertManager())
	}

	// 9. Wire up AI intelligence providers to patrol service for context injection
	patrol := aiService.GetPatrolService()
	if patrol != nil {
		// Wire learning store for user preference context
		if learningStore != nil {
			patrol.SetLearningProvider(learningStore)
		}

		// Wire proxmox correlator for operations context
		if proxmoxCorrelator != nil {
			patrol.SetProxmoxEventProvider(proxmoxCorrelator)
		}

		// Wire the read of a node's task log, so a guest somebody stopped
		// through Proxmox is told apart from one that went down by itself.
		// The monitor is resolved on every read: a reload replaces it.
		patrol.SetProxmoxGuestTaskReader(newProxmoxGuestTaskReader(func() *monitoring.Monitor { return r.resolveMonitorForOrg(orgID) }))

		// Wire forecast service for trend predictions
		if forecastService != nil {
			patrol.SetForecastProvider(forecastService)
		}

		// Wire remediation engine for auto-generating fix plans from findings
		if remediationEngine != nil {
			patrol.SetRemediationEngine(remediationEngine)
		}

		// Wire guest prober for pre-patrol reachability checks via Unified Agents
		if r.agentExecServer != nil {
			patrol.SetGuestProber(ai.NewAgentExecProber(r.agentExecServer, orgID))
		}

		// NOTE: Unified finding callback is wired in StartPatrol after findings persistence is loaded

		log.Info().Msg("AI Intelligence: Patrol context providers wired up")
	}

	// 10. Initialize event-driven patrol trigger manager (Phase 7)
	if patrol != nil {
		triggerManager := ai.NewTriggerManager(ai.DefaultTriggerManagerConfig())

		// Set the patrol executor callback
		triggerManager.SetOnTrigger(func(ctx context.Context, scope ai.PatrolScope) {
			patrol.TriggerScopedPatrol(ctx, scope)
		})

		// Start the trigger manager
		triggerManager.Start(ctx)

		// Wire to patrol service
		patrol.SetTriggerManager(triggerManager)

		// Store reference for shutdown and alert callbacks
		r.aiSettingsHandler.SetTriggerManagerForOrg(orgID, triggerManager)

		// 11. Wire baseline anomaly callback to TriggerManager
		if baselineStore := patrol.GetBaselineStore(); baselineStore != nil {
			baselineStore.SetAnomalyCallback(func(resourceID, resourceType, metric string, severity baseline.AnomalySeverity, value, baselineValue float64) {
				// Only trigger for significant anomalies (high or critical)
				if severity == baseline.AnomalyHigh || severity == baseline.AnomalyCritical {
					if resourceType == "container" {
						resourceType = "system-container"
					}
					scope := ai.AnomalyTriggeredPatrolScope(
						resourceID,
						resourceType,
						metric,
						string(severity),
					)
					if triggerManager.TriggerPatrol(scope) {
						log.Debug().
							Str("resourceID", resourceID).
							Str("metric", metric).
							Str("severity", string(severity)).
							Msg("Anomaly triggered mini-patrol via TriggerManager")
					}
				}
			})
			go r.startBaselineAnomalyMonitor(ctx, orgID, baselineStore, triggerManager)
			log.Info().Msg("AI Intelligence: Baseline anomaly callback wired to trigger manager")
		}

		// 11b. Wire alert-flapping callback to the trigger manager and surface
		// a postmortem finding so the operator sees the diagnosis instead of
		// silence. The alerts manager fires this callback exactly once per
		// flapping transition (one-shot for the cooldown window); we both
		// emit a reliability finding via Path B (direct FindingsStore.Add
		// with a stable dedup ID derived from trackingKey) AND enqueue a
		// scoped patrol so the postmortem context can be enriched later.
		if monitor != nil {
			if alertManager := monitor.GetAlertManager(); alertManager != nil {
				wireAlertFlappingPostmortem(alertManager, patrol, triggerManager)
				log.Info().Msg("AI Intelligence: Alert-flapping callback wired to trigger manager")
			}
		}

		log.Info().Msg("AI Intelligence: Event-driven trigger manager initialized and started")
	}

	// Legacy recordings are available only through explicit archive lookup.
	r.aiSettingsHandler.SetIncidentArchiveForOrg(orgID, metrics.NewIncidentArchive(dataDir))

	log.Info().Msg("AI Intelligence: All Phase 6 & 7 services initialized successfully")
}

// StopPatrol stops the AI patrol service
func (r *Router) StopPatrol() {
	if r.aiSettingsHandler != nil {
		r.aiSettingsHandler.StopPatrol()
	}
	r.patrolLifecycleMu.Lock()
	r.startedPatrolOrgs = make(map[string]bool)
	r.startedWatchOrgs = nil
	r.patrolLifecycleMu.Unlock()
}

// StopPatrolForOrg stops patrol for a single org and clears its lifecycle marker.
func (r *Router) StopPatrolForOrg(orgID string) {
	orgID = normalizePatrolOrgID(orgID)
	if r.aiSettingsHandler != nil {
		r.aiSettingsHandler.StopPatrolForOrg(orgID)
	}
	r.clearPatrolStarted(orgID)
	r.patrolLifecycleMu.Lock()
	delete(r.startedWatchOrgs, orgID)
	r.patrolLifecycleMu.Unlock()
}

// ShutdownAIIntelligence gracefully shuts down all AI intelligence services (Phase 6)
// This should be called during application shutdown to ensure proper cleanup
func (r *Router) ShutdownAIIntelligence() {
	r.shutdownBackgroundWorkers()

	if r.aiSettingsHandler == nil {
		return
	}

	log.Info().Msg("AI Intelligence: Starting graceful shutdown")

	// 1. Stop alert bridges (stop listening for alert events)
	for orgID, alertBridge := range r.aiSettingsHandler.ListAlertBridges() {
		if alertBridge == nil {
			continue
		}
		alertBridge.Stop()
		log.Debug().Str("org_id", orgID).Msg("AI Intelligence: Alert bridge stopped")
	}

	// 2. Stop patrol service for all tenants (waits for in-flight investigations, force-saves state)
	// Use StopPatrol() which stops patrol for both legacy and all tenant services
	r.aiSettingsHandler.StopPatrol()
	log.Debug().Msg("AI Intelligence: All patrol services stopped")

	// 3. Stop trigger managers (stop event-driven patrol scheduling)
	for orgID, triggerManager := range r.aiSettingsHandler.ListTriggerManagers() {
		if triggerManager == nil {
			continue
		}
		triggerManager.Stop()
		log.Debug().Str("org_id", orgID).Msg("AI Intelligence: Trigger manager stopped")
	}

	// 5. Cleanup learning stores (removes old records, persists if data dir configured)
	for orgID, learningStore := range r.aiSettingsHandler.ListLearningStores() {
		if learningStore == nil {
			continue
		}
		learningStore.Cleanup()
		log.Debug().Str("org_id", orgID).Msg("AI Intelligence: Learning store cleaned up")
	}

	log.Info().Msg("AI Intelligence: Graceful shutdown complete")
}

// StartAIChat starts the AI chat service
// This is the new AI backend that supports tool calling and multi-model support
func (r *Router) StartAIChat(ctx context.Context) {
	if r.aiHandler == nil {
		return
	}
	if r.monitor == nil {
		log.Warn().Msg("Cannot start AI chat: monitor not available")
		return
	}

	if err := r.aiHandler.Start(ctx, r.monitor); err != nil {
		log.Error().Err(err).Msg("Failed to start AI chat service")
		return
	}

	r.wireAIChatRuntimeAfterStart()
}

// wireAIChatRuntimeAfterStart applies the dependencies that require a live
// chat service. Settings-driven hot enablement and provider restarts must use
// the same wiring path as cold startup; otherwise Patrol detection can run
// while investigation remains unavailable until the whole server restarts.
func (r *Router) wireAIChatRuntimeAfterStart() {
	if r == nil || r.aiHandler == nil {
		return
	}

	defaultOrgCtx := context.WithValue(context.Background(), OrgIDContextKey, "default")
	if !r.aiHandler.IsRunning(defaultOrgCtx) {
		return
	}
	if service := r.aiHandler.GetService(defaultOrgCtx); service != nil {
		r.wireAIChatDependenciesForService(defaultOrgCtx, service)
	}

	// Investigation orchestration depends on the live chat service and must be
	// rebuilt after both first enablement and an in-process provider restart.
	if r.aiSettingsHandler != nil {
		r.aiSettingsHandler.WireOrchestratorAfterChatStart()
		aiService := r.aiSettingsHandler.GetAIService(defaultOrgCtx)
		if aiService == nil {
			return
		}
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			if breaker := r.aiSettingsHandler.GetCircuitBreakerForOrg("default"); breaker != nil {
				patrolSvc.SetCircuitBreaker(breaker)
				log.Info().Msg("AI patrol circuit breaker wired")
			}
		}
	}
}

// wireAIChatDependenciesForService wires org-scoped Assistant tool providers and chat-service
// integration for a specific chat service instance.
func (r *Router) wireAIChatDependenciesForService(ctx context.Context, service AIService) {
	if r == nil || service == nil {
		return
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if r.resourceHandlers != nil {
		if plannerConsumer, ok := service.(interface {
			SetTypedActionPlanner(chat.AssistantTypedActionPlanner)
		}); ok {
			plannerConsumer.SetTypedActionPlanner(assistantTypedActionPlanner{resources: r.resourceHandlers})
		}
	}
	orgID := strings.TrimSpace(GetOrgID(ctx))
	if orgID == "" {
		orgID = "default"
		ctx = context.WithValue(context.Background(), OrgIDContextKey, orgID)
	}

	monitor := r.getTenantMonitor(ctx)
	aiService := (*ai.Service)(nil)
	if r.aiSettingsHandler != nil {
		aiService = r.aiSettingsHandler.GetAIService(ctx)
		if aiService != nil && orgID != "default" && aiService.GetOrgID() != orgID {
			log.Warn().
				Str("org_id", orgID).
				Str("service_org_id", aiService.GetOrgID()).
				Msg("AI chat dependency wiring skipped: AI service org scope mismatch")
			aiService = nil
		}
	}

	chatService, ok := service.(*chat.Service)
	if !ok {
		log.Warn().Msg("Chat service is not *chat.Service, cannot create patrol adapter")
	} else if aiService != nil {
		aiService.SetChatService(&chatServiceAdapter{svc: chatService})

		// Wire mid-run budget enforcement from AI service to chat service.
		chatService.SetBudgetChecker(func() error {
			return aiService.CheckBudget("patrol")
		})

		log.Info().Str("org_id", orgID).Msg("Chat service wired to AI service for patrol and investigation")
	}

	// Bridge action-audit completion into the agent SSE stream so an
	// agent holding /api/agent/events open hears about every dispatch
	// outcome — Completed, Failed, or refused-before-dispatch with the
	// stable `plan_drift:` / `resource_remediation_locked:` token —
	// without polling the audit endpoint. Independent of aiService
	// availability: the executor exists per-org regardless of whether
	// the patrol/investigation surface is wired up. The callback is
	// fire-and-forget on the dispatch hot path; PublishActionCompleted
	// drops events for slow subscribers rather than blocking.
	if chatService != nil && r.agentEventBroadcaster != nil {
		if executor := chatService.GetExecutor(); executor != nil {
			broadcaster := r.agentEventBroadcaster
			executor.SetOnActionCompleted(func(record unifiedresources.ActionAuditRecord) {
				r.publishActionCompletedAgentEvent(broadcaster, orgID, record)
			})
		}
	}

	// Wire alert provider
	if monitor != nil {
		if alertManager := monitor.GetAlertManager(); alertManager != nil {
			alertAdapter := tools.NewAlertManagerToolAdapter(alertManager)
			if alertAdapter != nil {
				service.SetAlertProvider(alertAdapter)
				log.Debug().Msg("AI chat: Alert provider wired")
			}
		}
	}

	// Wire findings provider from patrol service.
	if aiService != nil {
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			if r.aiSettingsHandler != nil {
				if breaker := r.aiSettingsHandler.GetCircuitBreakerForOrg(orgID); breaker != nil {
					patrolSvc.SetCircuitBreaker(breaker)
				}
			}
			if findingsStore := patrolSvc.GetFindings(); findingsStore != nil {
				findingsAdapter := ai.NewFindingsToolAdapter(findingsStore)
				if findingsAdapter != nil {
					service.SetFindingsProvider(findingsAdapter)
					log.Debug().Msg("AI chat: Findings provider wired")
				}
			}
		}
	}

	if persistence := r.persistenceForOrg(ctx); persistence != nil {
		var licenseSvc licenseFeatureChecker
		if r.licenseHandlers != nil {
			licenseSvc = r.licenseHandlers.Service(ctx)
		}
		manager := NewAssistantAgentProfileManager(persistence, licenseSvc)
		service.SetAgentProfileManager(manager)
		log.Debug().Msg("AI chat: Agent profile manager wired")
	}

	// Wire guest config provider (storage provider wiring removed)
	if monitor != nil {
		guestConfigAdapter := tools.NewGuestConfigToolAdapter(monitor)
		if guestConfigAdapter != nil {
			service.SetGuestConfigProvider(guestConfigAdapter)
			log.Debug().Msg("AI chat: Guest config provider wired")
		}
	}

	// Wire backup provider
	if monitor != nil {
		m := monitor
		backupAdapter := tools.NewBackupToolAdapter(
			func() models.Backups { return m.BackupsSnapshot() },
			func() []models.PBSInstance { return m.PBSInstancesSnapshot() },
		)
		if backupAdapter != nil {
			service.SetBackupProvider(backupAdapter)
			log.Debug().Msg("AI chat: Backup provider wired")
		}
	}

	// Wire disk health provider
	if monitor != nil {
		diskHealthAdapter := tools.NewDiskHealthToolAdapter(monitor.GetUnifiedReadState())
		if diskHealthAdapter != nil {
			service.SetDiskHealthProvider(diskHealthAdapter)
			log.Debug().Msg("AI chat: Disk health provider wired")
		}
	}

	// Wire updates provider for Docker container updates
	if monitor != nil {
		cfg := r.config
		if monitorCfg := monitor.GetConfig(); monitorCfg != nil {
			cfg = monitorCfg
		}
		updatesAdapter := tools.NewUpdatesToolAdapter(
			monitor.GetUnifiedReadState(),
			monitor,
			&updatesConfigWrapper{cfg: cfg},
		)
		if updatesAdapter != nil {
			service.SetUpdatesProvider(updatesAdapter)
			log.Debug().Msg("AI chat: Updates provider wired")
		}
	}

	// Wire metrics history provider
	if monitor != nil {
		if metricsHistory := monitor.GetMetricsHistory(); metricsHistory != nil {
			metricsAdapter := tools.NewMetricsHistoryToolAdapter(
				&metricsSourceWrapper{history: metricsHistory, monitor: monitor},
				monitor.GetUnifiedReadState(),
				monitor.GetMetricsStore(),
			)
			if metricsAdapter != nil {
				service.SetMetricsHistory(metricsAdapter)
				log.Debug().Msg("AI chat: Metrics history provider wired")
			}
		}
	}

	// Wire baseline provider.
	if aiService != nil {
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			if baselineStore := patrolSvc.GetBaselineStore(); baselineStore != nil {
				baselineAdapter := tools.NewBaselineToolAdapter(&baselineSourceWrapper{store: baselineStore})
				if baselineAdapter != nil {
					service.SetBaselineProvider(baselineAdapter)
					log.Debug().Msg("AI chat: Baseline provider wired")
				}
			}
		}
	}

	// Wire pattern provider.
	if aiService != nil {
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			if patternDetector := patrolSvc.GetPatternDetector(); patternDetector != nil {
				patternAdapter := tools.NewPatternToolAdapter(
					&patternSourceWrapper{detector: patternDetector},
					monitor.GetUnifiedReadState(),
				)
				if patternAdapter != nil {
					service.SetPatternProvider(patternAdapter)
					log.Debug().Msg("AI chat: Pattern provider wired")
				}
			}
		}
	}

	// Wire findings manager.
	if aiService != nil {
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			findingsManagerAdapter := tools.NewFindingsManagerToolAdapter(patrolSvc)
			if findingsManagerAdapter != nil {
				service.SetFindingsManager(findingsManagerAdapter)
				log.Debug().Msg("AI chat: Findings manager wired")
			}
		}
	}

	// Wire metadata updater.
	if aiService != nil {
		metadataAdapter := tools.NewMetadataUpdaterToolAdapter(aiService)
		if metadataAdapter != nil {
			service.SetMetadataUpdater(metadataAdapter)
			log.Debug().Msg("AI chat: Metadata updater wired")
		}
	}

	// Wire intelligence providers for Assistant tools.
	// - IncidentArchiveProvider: explicit reads of saved legacy recordings
	// - EventCorrelatorProvider: Proxmox events (pulse_correlate_events)
	// - KnowledgeStoreProvider: notes (pulse_remember, pulse_recall)

	// Wire the org-pinned archive reader without creating or sampling data.
	if r.aiSettingsHandler != nil {
		if archive := r.aiSettingsHandler.GetIncidentArchiveForOrg(orgID); archive != nil {
			service.SetIncidentArchiveProvider(archive)
			log.Debug().Msg("AI chat: Incident archive provider wired")
		}
	}

	// Wire event correlator provider (Proxmox events)
	if r.aiSettingsHandler != nil {
		if correlator := r.aiSettingsHandler.GetProxmoxCorrelatorForOrg(orgID); correlator != nil {
			service.SetEventCorrelatorProvider(&eventCorrelatorProviderWrapper{correlator: correlator})
			log.Debug().Msg("AI chat: Event correlator provider wired")
		}
	}

	// Wire knowledge store provider for notes (pulse_remember, pulse_recall).
	if aiService != nil {
		if patrolSvc := aiService.GetPatrolService(); patrolSvc != nil {
			if knowledgeStore := patrolSvc.GetKnowledgeStore(); knowledgeStore != nil {
				service.SetKnowledgeStoreProvider(&knowledgeStoreProviderWrapper{store: knowledgeStore})
				log.Debug().Msg("AI chat: Knowledge store provider wired")
			}
		}
	}

	// Wire unified resource provider for physical disks, Ceph, etc.
	if monitor != nil {
		if provider := r.unifiedResourceProviderForMonitor(monitor); provider != nil {
			service.SetUnifiedResourceProvider(provider)
			log.Debug().Msg("AI chat: Unified resource provider wired")
		}
	} else if orgID == "default" {
		if provider := r.defaultUnifiedResourceProvider(); provider != nil {
			service.SetUnifiedResourceProvider(provider)
			log.Debug().Msg("AI chat: Unified resource provider wired")
		}
	}
	if provider := newTrueNASAppActionProvider(r.trueNASPoller); provider != nil {
		service.SetAppContainerActionProvider(provider)
		log.Debug().Msg("AI chat: App-container action provider wired")
	}
	if provider := newTrueNASAppReadProvider(r.trueNASPoller); provider != nil {
		service.SetAppContainerReadProvider(provider)
		log.Debug().Msg("AI chat: App-container read provider wired")
	}
	if provider := newTrueNASAppConfigProvider(r.trueNASPoller); provider != nil {
		service.SetAppContainerConfigProvider(provider)
		log.Debug().Msg("AI chat: App-container config provider wired")
	}

	log.Info().Str("org_id", orgID).Msg("AI chat Assistant tool providers wired")
}

// forecastResourceIterator wraps ReadState to implement forecast.ResourceIterator.
// Converts typed view accessors (ReadState) to forecast.ResourceInfo slices.
type forecastResourceIterator struct {
	readState unifiedresources.ReadState
}

func (w *forecastResourceIterator) ForecastVMs() []forecast.ResourceInfo {
	if w.readState == nil {
		return nil
	}
	vms := w.readState.VMs()
	result := make([]forecast.ResourceInfo, 0, len(vms))
	for _, vm := range vms {
		result = append(result, forecast.ResourceInfo{ID: vm.SourceID(), Name: vm.Name()})
	}
	return result
}

func (w *forecastResourceIterator) ForecastContainers() []forecast.ResourceInfo {
	if w.readState == nil {
		return nil
	}
	cts := w.readState.Containers()
	result := make([]forecast.ResourceInfo, 0, len(cts))
	for _, ct := range cts {
		result = append(result, forecast.ResourceInfo{ID: ct.SourceID(), Name: ct.Name()})
	}
	return result
}

func (w *forecastResourceIterator) ForecastNodes() []forecast.ResourceInfo {
	if w.readState == nil {
		return nil
	}
	nodes := w.readState.Nodes()
	result := make([]forecast.ResourceInfo, 0, len(nodes))
	for _, node := range nodes {
		result = append(result, forecast.ResourceInfo{ID: node.SourceID(), Name: node.Name()})
	}
	return result
}

func (w *forecastResourceIterator) ForecastStoragePools() []forecast.ResourceInfo {
	if w.readState == nil {
		return nil
	}
	pools := w.readState.StoragePools()
	result := make([]forecast.ResourceInfo, 0, len(pools))
	for _, sp := range pools {
		result = append(result, forecast.ResourceInfo{ID: sp.SourceID(), Name: sp.Name()})
	}
	return result
}

func (r *Router) publishActionCompletedAgentEvent(broadcaster *AgentEventBroadcaster, orgID string, record unifiedresources.ActionAuditRecord) {
	if broadcaster == nil {
		return
	}
	payload, ok := projectAgentActionCompletedPayload(record)
	if !ok {
		broadcaster.PublishActionCompletedRecord(orgID, record)
		return
	}
	broadcaster.PublishActionCompleted(orgID, payload)
}

func projectAgentActionCompletedPayload(record unifiedresources.ActionAuditRecord) (AgentEventActionCompletedPayload, bool) {
	if record.State != unifiedresources.ActionStateCompleted && record.State != unifiedresources.ActionStateFailed {
		return AgentEventActionCompletedPayload{}, false
	}

	payload := AgentEventActionCompletedPayload{
		ActionID:       record.ID,
		ResourceID:     record.Request.ResourceID,
		CapabilityName: record.Request.CapabilityName,
		State:          string(record.State),
		RequestedBy:    record.Request.RequestedBy,
		CompletedAt:    record.UpdatedAt,
	}
	if cmd, ok := record.Request.Params["command"].(string); ok {
		payload.Command = cmd
	}
	canonical := unifiedresources.CanonicalActionResultV2(record)
	payload.ActionResultV2 = &canonical
	legacy := unifiedresources.LegacyActionResultProjection(record)
	payload.Success = legacy.Success
	payload.ErrorMessage = legacy.ErrorMessage
	if v := projectAgentResourceVerification(unifiedresources.CanonicalActionVerification(record)); v != nil {
		payload.Verification = v
	}
	return payload, true
}

// eventCorrelatorProviderWrapper adapts proxmox.EventCorrelator to tools.EventCorrelatorProvider.
type eventCorrelatorProviderWrapper struct {
	correlator *proxmox.EventCorrelator
}

func (w *eventCorrelatorProviderWrapper) GetCorrelationsForResource(resourceID string, window time.Duration) []tools.EventCorrelation {
	if w.correlator == nil {
		return nil
	}

	correlations := w.correlator.GetCorrelationsForResource(resourceID)
	if len(correlations) == 0 {
		return nil
	}

	result := make([]tools.EventCorrelation, 0, len(correlations))
	for _, corr := range correlations {
		result = append(result, tools.EventCorrelation{
			EventType:    string(corr.Event.Type),
			Timestamp:    corr.Event.Timestamp,
			ResourceID:   corr.Event.ResourceID,
			ResourceName: corr.Event.ResourceName,
			Description:  corr.Explanation,
			Metadata: map[string]interface{}{
				"confidence": corr.Confidence,
				"anomalies":  len(corr.Anomalies),
				"event_id":   corr.Event.ID,
			},
		})
	}
	return result
}

// metricsSourceWrapper wraps monitoring.MetricsHistory to implement tools.MetricsSource
type metricsSourceWrapper struct {
	history *monitoring.MetricsHistory
	monitor *monitoring.Monitor
}

func (w *metricsSourceWrapper) GetStorageMetricHistory(storageID string, duration time.Duration) (map[string][]tools.RawMetricPoint, string, error) {
	if w.monitor == nil {
		return nil, "unavailable", fmt.Errorf("storage metrics monitor is not available")
	}
	series, source, err := w.monitor.ReadStorageMetricHistory(storageID, duration)
	if err != nil {
		return nil, "", err
	}
	result := make(map[string][]tools.RawMetricPoint, len(series))
	for metric, points := range series {
		result[metric] = convertMetricPoints(points)
	}
	return result, source, nil
}

func (w *metricsSourceWrapper) GetGuestMetrics(guestID string, metricType string, duration time.Duration) []tools.RawMetricPoint {
	points := w.history.GetGuestMetrics(guestID, metricType, duration)
	return convertMetricPoints(points)
}

func (w *metricsSourceWrapper) GetNodeMetrics(nodeID string, metricType string, duration time.Duration) []tools.RawMetricPoint {
	points := w.history.GetNodeMetrics(nodeID, metricType, duration)
	return convertMetricPoints(points)
}

func (w *metricsSourceWrapper) GetAllGuestMetrics(guestID string, duration time.Duration) map[string][]tools.RawMetricPoint {
	metricsMap := w.history.GetAllGuestMetrics(guestID, duration)
	result := make(map[string][]tools.RawMetricPoint, len(metricsMap))
	for key, points := range metricsMap {
		result[key] = convertMetricPoints(points)
	}
	return result
}

func convertMetricPoints(points []monitoring.MetricPoint) []tools.RawMetricPoint {
	result := make([]tools.RawMetricPoint, len(points))
	for i, p := range points {
		result[i] = tools.RawMetricPoint{
			Value:     p.Value,
			Timestamp: p.Timestamp,
		}
	}
	return result
}

// baselineSourceWrapper wraps baseline.Store to implement tools.BaselineSource
type baselineSourceWrapper struct {
	store *ai.BaselineStore
}

func (w *baselineSourceWrapper) GetBaseline(resourceID, metric string) (mean, stddev float64, sampleCount int, ok bool) {
	if w.store == nil {
		return 0, 0, 0, false
	}
	baseline, found := w.store.GetBaseline(resourceID, metric)
	if !found || baseline == nil {
		return 0, 0, 0, false
	}
	return baseline.Mean, baseline.StdDev, baseline.SampleCount, true
}

func (w *baselineSourceWrapper) GetAllBaselines() map[string]map[string]tools.BaselineData {
	if w.store == nil {
		return nil
	}
	allFlat := w.store.GetAllBaselines()
	if allFlat == nil {
		return nil
	}

	result := make(map[string]map[string]tools.BaselineData)
	for _, flat := range allFlat {
		// The map key is not split: a Proxmox resource ID has colons of its own.
		resourceID, metric := flat.ResourceID, flat.Metric

		if result[resourceID] == nil {
			result[resourceID] = make(map[string]tools.BaselineData)
		}
		result[resourceID][metric] = tools.BaselineData{
			Mean:        flat.Mean,
			StdDev:      flat.StdDev,
			SampleCount: flat.Samples,
		}
	}
	return result
}

// patternSourceWrapper wraps patterns.Detector to implement tools.PatternSource
type patternSourceWrapper struct {
	detector *ai.PatternDetector
}

func (w *patternSourceWrapper) GetPatterns() []tools.PatternData {
	if w.detector == nil {
		return nil
	}

	patterns := w.detector.GetPatterns()
	if patterns == nil {
		return nil
	}

	result := make([]tools.PatternData, 0, len(patterns))
	for _, p := range patterns {
		if p == nil {
			continue
		}
		result = append(result, tools.PatternData{
			ResourceID:  p.ResourceID,
			PatternType: string(p.EventType),
			Description: fmt.Sprintf("%s pattern with %d occurrences", p.EventType, p.Occurrences),
			Confidence:  p.Confidence,
			LastSeen:    p.LastOccurrence,
		})
	}
	return result
}

func (w *patternSourceWrapper) GetPredictions() []tools.PredictionData {
	if w.detector == nil {
		return nil
	}

	predictions := w.detector.GetPredictions()
	if predictions == nil {
		return nil
	}

	result := make([]tools.PredictionData, 0, len(predictions))
	for _, p := range predictions {
		result = append(result, tools.PredictionData{
			ResourceID:     p.ResourceID,
			IssueType:      string(p.EventType),
			PredictedTime:  p.PredictedAt,
			Confidence:     p.Confidence,
			Recommendation: p.Basis,
		})
	}
	return result
}

// updatesConfigWrapper wraps config.Config to implement tools.UpdatesConfig
type updatesConfigWrapper struct {
	cfg *config.Config
}

func (w *updatesConfigWrapper) IsDockerUpdateActionsEnabled() bool {
	if w.cfg == nil {
		return true // Default to enabled
	}
	return !w.cfg.DisableDockerUpdateActions
}

// StopAIChat stops the AI chat service
func (r *Router) StopAIChat(ctx context.Context) {
	if r.aiHandler != nil {
		if err := r.aiHandler.Stop(ctx); err != nil {
			log.Error().Err(err).Msg("Failed to stop AI chat service")
		}
	}
}

// RestartAIChat restarts the AI chat service with updated configuration
// Call this when AI settings change that affect the service (e.g., model selection)
func (r *Router) RestartAIChat(ctx context.Context) {
	if r.aiHandler != nil {
		if err := r.aiHandler.Restart(ctx); err != nil {
			log.Error().Err(err).Msg("Failed to restart AI chat service")
		} else {
			r.wireAIChatRuntimeAfterStart()
			log.Info().Msg("AI chat service restarted with new configuration")
		}
	}
}

// patrolFindingNotificationManager returns the notification manager that
// delivers orgID's Patrol findings: that organization's own, never the default
// organization's when orgID's monitor cannot be resolved.
func (r *Router) patrolFindingNotificationManager(orgID string) *notifications.NotificationManager {
	monitor := r.resolveMonitorForOrg(orgID)
	if monitor == nil {
		return nil
	}
	return monitor.GetNotificationManager()
}

// patrolFindingsForOrg returns orgID's Patrol findings store, or nil when that
// organization has no AI service yet. It never constructs a service and never
// falls back to the default organization's.
func (r *Router) patrolFindingsForOrg(orgID string) *ai.FindingsStore {
	if r == nil || r.aiSettingsHandler == nil {
		return nil
	}
	service := r.aiSettingsHandler.ExistingAIService(r.patrolCtx(context.Background(), orgID))
	if service == nil {
		return nil
	}
	patrol := service.GetPatrolService()
	if patrol == nil {
		return nil
	}
	return patrol.GetFindings()
}

// agentActiveFindingsForResource projects orgID's active findings for one
// resource into the agent-stable snapshot shape, so the bundled context
// endpoint can return them without the api package exposing internal/ai types.
func (r *Router) agentActiveFindingsForResource(resourceID, orgID string) []AgentResourceFindingSnapshot {
	findings := r.patrolFindingsForOrg(orgID)
	if findings == nil {
		return nil
	}
	active := findings.GetByResource(resourceID)
	if len(active) == 0 {
		return []AgentResourceFindingSnapshot{}
	}
	out := make([]AgentResourceFindingSnapshot, 0, len(active))
	for _, f := range active {
		snapshot := AgentResourceFindingSnapshot{
			ID:                         f.ID,
			Title:                      f.Title,
			Severity:                   string(f.Severity),
			Category:                   string(f.Category),
			Description:                f.Description,
			Impact:                     f.Impact,
			Recommendation:             f.Recommendation,
			RegressionCount:            f.RegressionCount,
			PreviousResolvedFixSummary: f.PreviousResolvedFixSummary,
		}
		if !f.DetectedAt.IsZero() {
			snapshot.DetectedAt = f.DetectedAt.Format(time.RFC3339)
		}
		if !f.LastSeenAt.IsZero() {
			snapshot.LastSeenAt = f.LastSeenAt.Format(time.RFC3339)
		}
		if f.InvestigationRecord != nil && f.InvestigationRecord.Confidence != "" {
			snapshot.Confidence = string(f.InvestigationRecord.Confidence)
		}
		out = append(out, snapshot)
	}
	return out
}

// agentActiveFindingCount counts orgID's active warning-or-worse findings.
func (r *Router) agentActiveFindingCount(orgID string) int {
	findings := r.patrolFindingsForOrg(orgID)
	if findings == nil {
		return 0
	}
	return len(findings.GetActive(ai.FindingSeverityWarning))
}

// startBaselineLearning runs a background loop that learns baselines from metrics history
// This enables anomaly detection by understanding what "normal" looks like for each resource.
// Each pass resolves orgID's monitor, so an organization learns only from its
// own inventory and metrics history, never the default organization's.
func (r *Router) startBaselineLearning(ctx context.Context, orgID string, store *ai.BaselineStore) {
	if store == nil {
		return
	}

	// Learn every hour
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	// Run initial learning after a short delay (allow metrics to accumulate)
	initialDelay := time.NewTimer(5 * time.Minute)
	defer initialDelay.Stop()

	select {
	case <-ctx.Done():
		return
	case <-initialDelay.C:
		r.learnBaselines(store, r.resolveMonitorForOrg(orgID))
	}

	log.Info().Msg("Baseline learning loop started")

	for {
		select {
		case <-ctx.Done():
			// Save baselines before exit
			if err := store.Save(); err != nil {
				log.Warn().Err(err).Msg("Failed to save baselines on shutdown")
			}
			log.Info().Msg("Baseline learning loop stopped")
			return
		case <-ticker.C:
			r.learnBaselines(store, r.resolveMonitorForOrg(orgID))
		}
	}
}

// learnBaselines updates baselines for all of monitor's resources from its
// metrics history. Uses ReadState typed views — the legacy GetState fallback
// was removed after ReadState became the sole state access mechanism (SRC-03e+).
func (r *Router) learnBaselines(store *ai.BaselineStore, monitor *monitoring.Monitor) {
	if store == nil || monitor == nil {
		return
	}

	readState := monitor.GetUnifiedReadState()
	metricsHistory := monitor.GetMetricsHistory()
	if readState == nil || metricsHistory == nil {
		return
	}

	learningWindow := 7 * 24 * time.Hour // Learn from 7 days of data
	var learned int

	// Use SourceID() for all ID lookups — metrics history is keyed by legacy
	// source IDs (e.g. "node/pve", "qemu/100"), not unified registry IDs.

	for _, node := range readState.Nodes() {
		id := node.SourceID()
		if id == "" {
			continue
		}
		for _, metric := range []string{"cpu", "memory"} {
			points := metricsHistory.GetNodeMetrics(id, metric, learningWindow)
			if len(points) > 0 {
				baselinePoints := make([]ai.BaselineMetricPoint, len(points))
				for i, p := range points {
					baselinePoints[i] = ai.BaselineMetricPoint{Value: p.Value, Timestamp: p.Timestamp}
				}
				if err := store.Learn(id, "node", metric, baselinePoints); err == nil {
					learned++
				}
			}
		}
	}

	for _, vm := range readState.VMs() {
		if vm.Template() {
			continue
		}
		id := vm.SourceID()
		if id == "" {
			continue
		}
		for _, metric := range []string{"cpu", "memory", "disk"} {
			points := metricsHistory.GetGuestMetrics(id, metric, learningWindow)
			if len(points) > 0 {
				baselinePoints := make([]ai.BaselineMetricPoint, len(points))
				for i, p := range points {
					baselinePoints[i] = ai.BaselineMetricPoint{Value: p.Value, Timestamp: p.Timestamp}
				}
				if err := store.Learn(id, "vm", metric, baselinePoints); err == nil {
					learned++
				}
			}
		}
	}

	for _, ct := range readState.Containers() {
		if ct.Template() {
			continue
		}
		id := ct.SourceID()
		if id == "" {
			continue
		}
		for _, metric := range []string{"cpu", "memory", "disk"} {
			points := metricsHistory.GetGuestMetrics(id, metric, learningWindow)
			if len(points) > 0 {
				baselinePoints := make([]ai.BaselineMetricPoint, len(points))
				for i, p := range points {
					baselinePoints[i] = ai.BaselineMetricPoint{Value: p.Value, Timestamp: p.Timestamp}
				}
				if err := store.Learn(id, "container", metric, baselinePoints); err == nil {
					learned++
				}
			}
		}
	}

	// Save after learning
	if err := store.Save(); err != nil {
		log.Warn().Err(err).Msg("Failed to save baselines")
	}

	log.Debug().
		Int("baselines_updated", learned).
		Int("resources", store.ResourceCount()).
		Msg("Baseline learning complete")
}

// baselineIDAliases returns the other ID of a node, VM or container: the source
// ID its metrics history and baselines are keyed by for a unified ID, and the
// unified ID for a source ID.
func (r *Router) baselineIDAliases(orgID, resourceID string) []string {
	monitor := r.resolveMonitorForOrg(orgID)
	if monitor == nil {
		return nil
	}
	return readStateIDAliases(monitor.GetUnifiedReadState(), resourceID)
}

func readStateIDAliases(readState unifiedresources.ReadState, resourceID string) []string {
	if readState == nil || resourceID == "" {
		return nil
	}
	var aliases []string
	add := func(canonicalID, sourceID string) {
		switch resourceID {
		case canonicalID:
			if sourceID != "" {
				aliases = append(aliases, sourceID)
			}
		case sourceID:
			if canonicalID != "" {
				aliases = append(aliases, canonicalID)
			}
		}
	}
	for _, vm := range readState.VMs() {
		add(vm.ID(), vm.SourceID())
	}
	for _, ct := range readState.Containers() {
		add(ct.ID(), ct.SourceID())
	}
	for _, node := range readState.Nodes() {
		add(node.ID(), node.SourceID())
	}
	return aliases
}

const (
	baselineAnomalyCheckInterval = 30 * time.Second

	// A reading has to stay unusual this long before it wakes Patrol. Each run
	// can cost the operator money, and a backup, an update or a container start
	// pushes CPU far above normal for a minute or two without being a problem.
	baselineAnomalySustainCPU   = 5 * time.Minute
	baselineAnomalySustainOther = time.Minute

	// An episode ends once readings have been normal this long. One that hovers
	// around the limit therefore does not wake Patrol over and over, though
	// getting worse still does.
	baselineAnomalyEpisodeEnds = time.Hour
)

func baselineAnomalySustain(metric string) time.Duration {
	if metric == "cpu" {
		return baselineAnomalySustainCPU
	}
	return baselineAnomalySustainOther
}

// baselineAnomalyEpisode is what the monitor remembers about one metric of one
// resource.
type baselineAnomalyEpisode struct {
	lastSeen time.Time                // latest unusual reading
	since    time.Time                // start of the unbroken readings worse than notified, zero when there are none
	notified baseline.AnomalySeverity // worst severity Patrol was woken for
}

// observe records one high or critical reading and reports whether it should
// wake Patrol now.
func (e *baselineAnomalyEpisode) observe(metric string, severity baseline.AnomalySeverity, now time.Time) bool {
	e.lastSeen = now
	if anomalySeverityRank(severity) <= anomalySeverityRank(e.notified) {
		e.since = time.Time{}
		return false
	}
	if e.since.IsZero() {
		e.since = now
	}
	if now.Sub(e.since) < baselineAnomalySustain(metric) {
		return false
	}
	e.notified, e.since = severity, time.Time{}
	return true
}

// settle records a normal or missing reading and reports whether the episode
// is over.
func (e *baselineAnomalyEpisode) settle(now time.Time) bool {
	e.since = time.Time{}
	return e.notified == baseline.AnomalyNone || now.Sub(e.lastSeen) >= baselineAnomalyEpisodeEnds
}

func anomalySeverityRank(severity baseline.AnomalySeverity) int {
	switch severity {
	case baseline.AnomalyLow:
		return 1
	case baseline.AnomalyMedium:
		return 2
	case baseline.AnomalyHigh:
		return 3
	case baseline.AnomalyCritical:
		return 4
	default:
		return 0
	}
}

// startBaselineAnomalyMonitor periodically compares live resource metrics for
// orgID against learned baselines so high/critical deviations fire the
// baseline store's anomaly callback and queue scoped Patrol runs.
func (r *Router) startBaselineAnomalyMonitor(ctx context.Context, orgID string, store *ai.BaselineStore, triggerManager *ai.TriggerManager) {
	if store == nil || triggerManager == nil {
		return
	}

	ticker := time.NewTicker(baselineAnomalyCheckInterval)
	defer ticker.Stop()

	episodes := make(map[string]*baselineAnomalyEpisode)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.checkBaselineAnomalies(store, r.resolveMonitorForOrg(orgID), triggerManager, episodes, time.Now())
		}
	}
}

// checkBaselineAnomalies evaluates live metrics against learned baselines and
// fires the baseline store's anomaly callback once a high or critical anomaly
// has lasted, or has got worse. An unchanged or returning one stays quiet.
func (r *Router) checkBaselineAnomalies(store *ai.BaselineStore, monitor *monitoring.Monitor, triggerManager *ai.TriggerManager, episodes map[string]*baselineAnomalyEpisode, now time.Time) {
	if store == nil || monitor == nil || triggerManager == nil || store.ResourceCount() == 0 {
		return
	}

	status := triggerManager.GetStatus()
	if !status.AnomalyTriggersEnabled || status.EventTriggersBlocked {
		clear(episodes)
		return
	}

	rs := monitor.GetUnifiedReadState()
	if rs == nil {
		return
	}

	seen := make(map[string]bool)
	evaluate := func(sourceID, canonicalID string, metrics map[string]float64) {
		baselineID := store.ResolveResourceID(sourceID, canonicalID)
		if baselineID == "" {
			return
		}
		anomalies := store.CheckResourceAnomaliesReadOnly(baselineID, metrics)
		var toNotify map[string]float64
		for _, anomaly := range anomalies {
			if anomaly.Severity != baseline.AnomalyHigh && anomaly.Severity != baseline.AnomalyCritical {
				continue
			}
			key := baselineID + "\x00" + anomaly.Metric
			seen[key] = true
			episode := episodes[key]
			if episode == nil {
				episode = &baselineAnomalyEpisode{}
				episodes[key] = episode
			}
			if episode.observe(anomaly.Metric, anomaly.Severity, now) {
				if toNotify == nil {
					toNotify = make(map[string]float64)
				}
				toNotify[anomaly.Metric] = anomaly.CurrentValue
			}
		}
		if len(toNotify) > 0 {
			store.CheckResourceAnomalies(baselineID, toNotify)
		}
	}

	for _, vm := range rs.VMs() {
		if vm == nil || vm.Template() || vm.Status() != unifiedresources.StatusOnline {
			continue
		}
		evaluate(vm.SourceID(), vm.ID(), proxmoxWorkloadAnomalyMetrics(vm))
	}

	for _, ct := range rs.Containers() {
		if ct == nil || ct.Template() || ct.Status() != unifiedresources.StatusOnline {
			continue
		}
		evaluate(ct.SourceID(), ct.ID(), proxmoxWorkloadAnomalyMetrics(ct))
	}

	for _, node := range rs.Nodes() {
		if node == nil || node.Status() == unifiedresources.StatusOffline {
			continue
		}
		evaluate(node.SourceID(), node.ID(), map[string]float64{
			"cpu":    node.CPUPercent(),
			"memory": node.MemoryPercent(),
		})
	}

	for key, episode := range episodes {
		if !seen[key] && episode.settle(now) {
			delete(episodes, key)
		}
	}
}

func (r *Router) GetAlertTriggeredAnalyzer() aicontracts.AlertAnalyzer {
	if r.aiSettingsHandler != nil {
		return r.aiSettingsHandler.GetAlertTriggeredAnalyzer(context.Background())
	}
	return nil
}

// WireAlertTriggeredAI connects the alert-triggered AI analyzer to the monitor's alert callback
// This should be called after StartPatrol() to ensure the analyzer is initialized
// WireAlertTriggeredAI connects the alert-triggered AI analyzer to the monitor's alert callback
// This should be called after StartPatrol() to ensure the analyzer is initialized
func (r *Router) WireAlertTriggeredAI() {
	// 1. Get the AI service (default tenant for now)
	if r.aiSettingsHandler == nil {
		log.Debug().Msg("AI settings handler not available for wiring")
		return
	}
	aiService := r.aiSettingsHandler.GetAIService(context.Background())
	if aiService == nil {
		log.Debug().Msg("AI service not available for wiring")
		return
	}

	// 2. Get the Monitor (The Trigger)
	if r.monitor == nil {
		log.Debug().Msg("Monitor not available for AI alert callback")
		return
	}

	if ai.BackgroundAutomationDisabledForDev() {
		log.Info().
			Str("env", ai.DevDisableBackgroundAIEnv).
			Msg("Pulse dev background AI disabled; alert-triggered AI analyzer not wired")
		return
	}

	// 3. Connect alert-fired events to the dedicated alert-triggered analyzer.
	// Patrol's event-triggered runs are owned by the canonical alert bridge /
	// trigger-manager path, so this callback should not enqueue Patrol directly.
	r.monitor.SetAlertTriggeredAICallback(func(alert *alerts.Alert) {
		if analyzer := r.GetAlertTriggeredAnalyzer(); analyzer != nil {
			log.Info().Str("alert_identifier", alert.ID).Msg("Alert fired leading to alert-triggered analysis")
			analyzer.OnAlertFired(alert)
		}
	})

	log.Info().Msg("Alert-triggered AI analyzer wired to monitor")
}

// knowledgeStoreProviderWrapper adapts knowledge.Store to tools.KnowledgeStoreProvider.
type knowledgeStoreProviderWrapper struct {
	store *knowledge.Store
}

func (w *knowledgeStoreProviderWrapper) SaveNote(resourceID, note, category string) error {
	if w.store == nil {
		return fmt.Errorf("knowledge store not available")
	}
	// Use resourceID as both guestID and guestName, with a generic type and category
	return w.store.SaveNote(resourceID, resourceID, "resource", category, "Note", note)
}

func (w *knowledgeStoreProviderWrapper) GetKnowledge(resourceID string, category string) []tools.KnowledgeEntry {
	if w.store == nil {
		return nil
	}

	guestKnowledge, err := w.store.GetKnowledge(resourceID)
	if err != nil || guestKnowledge == nil {
		return nil
	}

	var result []tools.KnowledgeEntry

	// If category is specified, only get notes from that category
	if category != "" {
		notes, err := w.store.GetNotesByCategory(resourceID, category)
		if err != nil {
			return nil
		}
		for _, note := range notes {
			result = append(result, tools.KnowledgeEntry{
				ID:         note.ID,
				ResourceID: resourceID,
				Note:       note.Content,
				Category:   note.Category,
				CreatedAt:  note.CreatedAt,
				UpdatedAt:  note.UpdatedAt,
			})
		}
		return result
	}

	// Otherwise return all notes
	for _, note := range guestKnowledge.Notes {
		result = append(result, tools.KnowledgeEntry{
			ID:         note.ID,
			ResourceID: resourceID,
			Note:       note.Content,
			Category:   note.Category,
			CreatedAt:  note.CreatedAt,
			UpdatedAt:  note.UpdatedAt,
		})
	}
	return result
}

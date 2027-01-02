package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/adapters"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/approval"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/unified"
	"github.com/rcourtman/pulse-go-rewrite/internal/alerts"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/rs/zerolog/log"
)

// alertBridgePatrolWiring turns alert bridge events into scoped Patrol run
// requests for one organisation.
type alertBridgePatrolWiring struct {
	// aiConfig returns the current AI settings. They hold the operator's
	// alert-trigger policy and can change while Pulse runs.
	aiConfig func() *config.AIConfig
	// triggerManager returns the organisation's trigger queue, or nil before
	// it has started.
	triggerManager func() *ai.TriggerManager
	// runScoped runs a scoped Patrol directly when no trigger queue exists.
	runScoped func(scope ai.PatrolScope)
	// alertCleared closes the findings tied to an alert that has resolved.
	alertCleared func(alertIdentifier, alertResourceID, alertType string) int
	// investigates reports whether Patrol is on and in a mode that
	// investigates findings (Ask first or Autopilot), as opposed to Watch
	// only. The sustained trigger is limited to those modes.
	investigates func() bool
	// lookedAtSince reports whether a Patrol run has already examined this
	// alert since the given time.
	lookedAtSince func(alertIdentifier string, since time.Time) bool
}

// attach connects the wiring to the bridge.
func (w alertBridgePatrolWiring) attach(bridge *unified.AlertBridge) {
	bridge.SetPatrolTriggerPolicy(w.acceptsFiringAlert)
	bridge.SetSustainedTriggerPolicy(w.acceptsSustainedAlert)
	bridge.SetPatrolTrigger(w.trigger)
}

// acceptsFiringAlert applies the operator's alert-trigger policy: the master
// switch, the minimum severity and the optional alert-type allowlist.
func (w alertBridgePatrolWiring) acceptsFiringAlert(alertType, alertLevel string) bool {
	if w.aiConfig == nil {
		return true
	}
	aiCfg := w.aiConfig()
	if aiCfg == nil {
		return !ai.IsRoutineImageUpdateAlert(alertType)
	}
	return aiCfg.AlertTriggersInvestigation(alertType, alertLevel) && !isUnrequestedImageUpdateAlert(aiCfg, alertType)
}

// isUnrequestedImageUpdateAlert reports whether an alert only says that a
// container image update is waiting and the operator has not listed that type
// as one Patrol should investigate. Such an alert stays active until somebody
// updates the container, so each one would otherwise start a Patrol run.
func isUnrequestedImageUpdateAlert(aiCfg *config.AIConfig, alertType string) bool {
	if !ai.IsRoutineImageUpdateAlert(alertType) {
		return false
	}
	if aiCfg != nil {
		for _, listed := range aiCfg.PatrolAlertTriggerTypes {
			if strings.EqualFold(strings.TrimSpace(listed), strings.TrimSpace(alertType)) {
				return false
			}
		}
	}
	return true
}

// acceptsSustainedAlert decides whether an alert that has stayed active
// without waking Patrol may wake it now. The minimum severity setting governs
// alerts the moment they fire and is not consulted here: this rule exists for
// the warnings below it and for alerts that were already active when Pulse
// started. It applies only where Patrol investigates findings, so Watch only
// and free installs get no extra runs from it, and it respects the alert
// trigger switch and the alert-type allowlist.
func (w alertBridgePatrolWiring) acceptsSustainedAlert(event unified.PatrolTriggerEvent, activeSince time.Time) unified.SustainedTriggerDecision {
	if w.aiConfig == nil || w.investigates == nil {
		return unified.SustainedTriggerWait
	}
	aiCfg := w.aiConfig()
	// Asking at the critical level leaves the master switch and the
	// allowlist as the only things the trigger policy can refuse.
	if aiCfg == nil || !aiCfg.AlertTriggersInvestigation(event.AlertType, config.AlertTriggerSeverityCritical) {
		return unified.SustainedTriggerWait
	}
	if isUnrequestedImageUpdateAlert(aiCfg, event.AlertType) {
		return unified.SustainedTriggerWait
	}
	if !w.investigates() {
		return unified.SustainedTriggerWait
	}
	if w.lookedAtSince != nil && w.lookedAtSince(event.AlertIdentifier, activeSince) {
		return unified.SustainedTriggerSkip
	}
	return unified.SustainedTriggerRun
}

// trigger queues a scoped Patrol run for one alert bridge event.
func (w alertBridgePatrolWiring) trigger(event unified.PatrolTriggerEvent) {
	// The alert constructors mark the type as a hint. The unified store's
	// type for an alert ("agent-disk" for a host filesystem) is often not a
	// Patrol resource type, and the scope resolver replaces a hint with the
	// type of the resource the alert resolves to.
	var scope ai.PatrolScope
	switch event.Reason {
	case "alert_fired":
		// The bridge asked acceptsFiringAlert, or acceptsSustainedAlert for a
		// sustained event, before it sent this.
		if event.Sustained {
			scope = ai.SustainedAlertPatrolScope(event.AlertIdentifier, event.ResourceID, event.ResourceType, event.AlertType)
			if event.AlertType != "" {
				scope.Context = fmt.Sprintf("Alert still active: %s = %.1f (threshold %.1f)", event.AlertType, event.Value, event.Threshold)
			}
			break
		}
		scope = ai.AlertTriggeredPatrolScope(event.AlertIdentifier, event.ResourceID, event.ResourceType, event.AlertType)
		if event.AlertType != "" {
			scope.Context = fmt.Sprintf("Alert: %s = %.1f (threshold %.1f)", event.AlertType, event.Value, event.Threshold)
		}
	case "alert_cleared":
		// Findings that restate the alert are closed here, whatever their
		// investigation concluded and whether or not the resource still
		// exists. The run below then checks the rest with current evidence.
		if w.alertCleared != nil {
			if closed := w.alertCleared(event.AlertIdentifier, event.ResourceID, event.AlertType); closed > 0 {
				log.Info().
					Str("alert_identifier", event.AlertIdentifier).
					Int("findings_closed", closed).
					Msg("Alert bridge: closed findings tied to the cleared alert")
			}
		}
		var aiCfg *config.AIConfig
		if w.aiConfig != nil {
			aiCfg = w.aiConfig()
		}
		if isUnrequestedImageUpdateAlert(aiCfg, event.AlertType) {
			return
		}
		scope = ai.AlertClearedPatrolScope(event.AlertIdentifier, event.ResourceID, event.ResourceType)
		if event.AlertType != "" {
			scope.Context = "Alert cleared: " + event.AlertType
		}
	default:
		scope = ai.PatrolScope{
			ResourceIDs:     []string{event.ResourceID},
			ResourceTypes:   []string{event.ResourceType},
			Depth:           ai.PatrolDepthQuick,
			Reason:          ai.TriggerReasonManual,
			Context:         "Alert bridge: " + event.Reason,
			Priority:        50,
			AlertIdentifier: event.AlertIdentifier,
		}
	}
	if event.AlertType != "" {
		// Shown until the run resolves the scope, which replaces it with the
		// collected alert's own evidence.
		scope.AlertContext = &ai.PatrolAlertContext{
			AlertType: event.AlertType,
			Level:     event.AlertLevel,
			Value:     event.Value,
			Threshold: event.Threshold,
			Message:   event.Message,
		}
	}

	log.Debug().
		Str("resource_id", event.ResourceID).
		Str("reason", event.Reason).
		Msg("Alert bridge: Triggering mini-patrol")
	if w.triggerManager != nil {
		if triggerManager := w.triggerManager(); triggerManager != nil {
			if triggerManager.TriggerPatrol(scope) {
				log.Debug().
					Str("resource_id", event.ResourceID).
					Str("reason", event.Reason).
					Msg("Alert bridge: Queued patrol via trigger manager")
			} else {
				log.Warn().
					Str("resource_id", event.ResourceID).
					Str("reason", event.Reason).
					Msg("Alert bridge: Patrol trigger rejected by trigger manager")
			}
			return
		}
	}
	if w.runScoped != nil {
		w.runScoped(scope)
	}
}

// newAlertBridgePatrolWiring builds the production wiring for an organisation.
func (r *Router) newAlertBridgePatrolWiring(orgID string, aiService *ai.Service, patrol *ai.PatrolService) alertBridgePatrolWiring {
	return alertBridgePatrolWiring{
		aiConfig: aiService.GetAIConfig,
		triggerManager: func() *ai.TriggerManager {
			return r.aiSettingsHandler.GetTriggerManagerForOrg(orgID)
		},
		runScoped: func(scope ai.PatrolScope) {
			orgCtx := context.WithValue(context.Background(), OrgIDContextKey, orgID)
			patrol.TriggerScopedPatrol(orgCtx, scope)
		},
		alertCleared: patrol.ResolveFindingsForClearedAlert,
		investigates: func() bool {
			return patrol.GetConfig().Enabled &&
				aiService.GetEffectivePatrolAutonomyLevel() != config.PatrolAutonomyMonitor
		},
		lookedAtSince: patrol.AlertExaminedSince,
	}
}

// patrolAlertSources remembers, per organisation, which alert manager Patrol's
// alert-driven wiring listens to and how to point it at another one.
//
// Patrol is started once per organisation and binds the alert bridge, the
// flapping callback and the threshold reader to the alert manager of the
// monitor that is live at that moment. A full monitor reload (a node added, an
// auto-registration, a polling interval change) stops that monitor and builds
// a new one with a new alert manager. Nothing told Patrol, so after any reload
// alerts stopped waking it until the process restarted.
type patrolAlertSources struct {
	mu    sync.Mutex
	byOrg map[string]*patrolAlertSource
}

type patrolAlertSource struct {
	bound  *alerts.Manager
	rebind func(*alerts.Manager)
}

// register records the alert manager an organisation's wiring was just built
// on, and the function that moves it to another.
func (s *patrolAlertSources) register(orgID string, bound *alerts.Manager, rebind func(*alerts.Manager)) {
	if s == nil || rebind == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byOrg == nil {
		s.byOrg = make(map[string]*patrolAlertSource)
	}
	s.byOrg[normalizePatrolOrgID(orgID)] = &patrolAlertSource{bound: bound, rebind: rebind}
}

// follow moves an organisation's wiring to the alert manager of the monitor
// that is live now. It does nothing for an organisation whose Patrol has not
// started, and nothing when the wiring already listens to this manager.
func (s *patrolAlertSources) follow(orgID string, current *alerts.Manager) bool {
	if s == nil || current == nil {
		return false
	}
	s.mu.Lock()
	source := s.byOrg[normalizePatrolOrgID(orgID)]
	if source == nil || source.bound == current {
		s.mu.Unlock()
		return false
	}
	source.bound = current
	rebind := source.rebind
	s.mu.Unlock()
	rebind(current)
	return true
}

// boundFor returns the alert manager an organisation's wiring listens to, or nil.
func (s *patrolAlertSources) boundFor(orgID string) *alerts.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	if source := s.byOrg[normalizePatrolOrgID(orgID)]; source != nil {
		return source.bound
	}
	return nil
}

// patrolMonitors remembers, per organisation, the monitor that is in use and
// how to point the intelligence services at another one. They are started once
// and read the metrics, incidents and alert history of one monitor.
type patrolMonitors struct {
	mu     sync.Mutex
	latest map[string]*monitoring.Monitor
	byOrg  map[string]*patrolMonitorFollower
}

type patrolMonitorFollower struct {
	bound  *monitoring.Monitor
	follow func(*monitoring.Monitor)
}

func (s *patrolMonitors) register(orgID string, bound *monitoring.Monitor, follow func(*monitoring.Monitor)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byOrg == nil {
		s.byOrg = make(map[string]*patrolMonitorFollower)
	}
	s.byOrg[normalizePatrolOrgID(orgID)] = &patrolMonitorFollower{bound: bound, follow: follow}
}

func (s *patrolMonitors) latestFor(orgID string) *monitoring.Monitor {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest[normalizePatrolOrgID(orgID)]
}

// follow records the monitor in use, and moves the organisation's services to
// it unless they already read from it.
func (s *patrolMonitors) follow(orgID string, current *monitoring.Monitor) {
	orgID = normalizePatrolOrgID(orgID)
	s.mu.Lock()
	if s.latest == nil {
		s.latest = make(map[string]*monitoring.Monitor)
	}
	s.latest[orgID] = current
	follower := s.byOrg[orgID]
	if follower == nil || follower.bound == current {
		s.mu.Unlock()
		return
	}
	follower.bound = current
	s.mu.Unlock()
	follower.follow(current)
}

// forget releases a deleted organisation's monitor.
func (s *patrolMonitors) forget(orgID string) {
	orgID = normalizePatrolOrgID(orgID)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.latest, orgID)
	delete(s.byOrg, orgID)
}

// pointIntelligenceAtMonitor moves what an organisation's intelligence services
// read to the monitor that a reload built.
func (r *Router) pointIntelligenceAtMonitor(orgID string, aiService *ai.Service, monitor *monitoring.Monitor, learnFromAlerts []func(*alerts.Manager)) {
	if incidentStore := monitor.GetIncidentStore(); incidentStore != nil {
		aiService.SetIncidentStore(incidentStore)
		r.aiSettingsHandler.SetIncidentStoreForOrg(orgID, incidentStore)
	}
	forecasts := r.aiSettingsHandler.GetForecastServiceForOrg(orgID)
	if history := monitor.GetMetricsHistory(); history != nil {
		aiService.SetMetricsHistoryProvider(ai.NewMetricsHistoryAdapter(history))
		if forecasts != nil {
			forecasts.SetDataProvider(adapters.NewForecastDataAdapter(history))
		}
	}
	if readState := monitor.GetUnifiedReadState(); readState != nil && forecasts != nil {
		forecasts.SetResourceIterator(&forecastResourceIterator{readState: readState})
	}
	if alertManager := monitor.GetAlertManager(); alertManager != nil {
		for _, learn := range learnFromAlerts {
			learn(alertManager)
		}
	}
}

// followMonitorAlertManager runs for every monitor the router is handed,
// including the ones a full reload builds, and keeps Patrol reading from and
// listening to the one that is in use.
func (r *Router) followMonitorAlertManager(m *monitoring.Monitor) {
	if r == nil || m == nil {
		return
	}
	r.patrolMonitors.follow(m.GetOrgID(), m)
	r.patrolLifecycleMu.Lock()
	pointWatches := r.startedWatchOrgs[normalizePatrolOrgID(m.GetOrgID())]
	r.patrolLifecycleMu.Unlock()
	if pointWatches != nil {
		pointWatches(m)
	}
	alertManager := m.GetAlertManager()
	if alertManager == nil {
		return
	}
	if r.patrolAlertSources.follow(m.GetOrgID(), alertManager) {
		log.Info().
			Str("org_id", normalizePatrolOrgID(m.GetOrgID())).
			Msg("AI Intelligence: Patrol alert wiring moved to the reloaded monitor's alert manager")
	}
}

// wireAlertFlappingPostmortem has the alert manager tell Patrol when an alert
// starts flapping: a postmortem finding the operator can see, and a scoped run.
func wireAlertFlappingPostmortem(alertManager *alerts.Manager, patrol *ai.PatrolService, triggerManager *ai.TriggerManager) {
	if alertManager == nil || patrol == nil || triggerManager == nil {
		return
	}
	alertManager.SetFlappingDetectedCallback(func(alert *alerts.Alert, trackingKey string) {
		if alert == nil || trackingKey == "" {
			return
		}
		emitFlappingPostmortemFinding(patrol, alertManager, alert, trackingKey)
		scope := ai.FlappingPostmortemPatrolScope(
			alert.ID,
			alert.ResourceID,
			alert.CanonicalKind,
			alert.Type,
		)
		if triggerManager.TriggerPatrol(scope) {
			log.Debug().
				Str("alertID", alert.ID).
				Str("trackingKey", trackingKey).
				Str("alertType", alert.Type).
				Msg("Flapping-detected triggered postmortem patrol via TriggerManager")
		}
	})
}

// patrolActionCapabilityLookup answers Patrol's scan from the organisation's
// action broker. The broker is looked up on every call: it is installed after
// the router is built, and Patrol can start before that.
func (r *Router) patrolActionCapabilityLookup(orgID string) ai.ActionCapabilityLookup {
	return func(ctx context.Context, resourceID string) (aicontracts.ActionCapabilityCatalog, error) {
		if r == nil || r.aiSettingsHandler == nil {
			return aicontracts.ActionCapabilityCatalog{}, errors.New("no action broker")
		}
		broker := r.aiSettingsHandler.actionBrokerFor(approval.NormalizeOrgID(orgID))
		if broker == nil {
			return aicontracts.ActionCapabilityCatalog{}, errors.New("no action broker")
		}
		return broker.Capabilities(ctx, resourceID)
	}
}

// startUnifiedAlertBridge builds an organisation's unified alert store and
// alert bridge on the given alert manager, wires the bridge to Patrol, starts
// it, and records how to move it when a monitor reload replaces the manager.
func (r *Router) startUnifiedAlertBridge(orgID string, aiService *ai.Service, alertManager *alerts.Manager) *unified.AlertBridge {
	if r == nil || r.aiSettingsHandler == nil || aiService == nil || alertManager == nil {
		return nil
	}
	unifiedStore := unified.NewUnifiedStore(unified.DefaultAlertToFindingConfig())
	r.aiSettingsHandler.SetUnifiedStoreForOrg(orgID, unifiedStore)

	alertBridge := unified.NewAlertBridge(unifiedStore, unified.DefaultBridgeConfig())
	alertBridge.SetAlertProvider(unified.NewAlertManagerAdapter(alertManager))

	// Set patrol trigger function (triggers mini-patrol on alert events)
	patrol := aiService.GetPatrolService()
	if patrol != nil {
		// A run that looks at an alert is told which actions can run for the
		// alert's resource. It gets the action broker's answer, the one an
		// investigation of the same resource gets.
		patrol.SetActionCapabilityLookup(r.patrolActionCapabilityLookup(orgID))
	}
	if patrol != nil && ai.BackgroundAutomationDisabledForDev() {
		log.Info().
			Str("env", ai.DevDisableBackgroundAIEnv).
			Str("org_id", orgID).
			Msg("Pulse dev background AI disabled; alert bridge patrol trigger not wired")
	} else if patrol != nil {
		r.newAlertBridgePatrolWiring(orgID, aiService, patrol).attach(alertBridge)
	}

	alertBridge.Start()
	r.aiSettingsHandler.SetAlertBridgeForOrg(orgID, alertBridge)
	log.Info().Msg("AI Intelligence: Unified alert/finding bridge initialized and started")

	// A monitor reload builds a new alert manager. Everything here that
	// listens to this one has to move with it.
	r.patrolAlertSources.register(orgID, alertManager, func(current *alerts.Manager) {
		alertBridge.ReplaceAlertProvider(unified.NewAlertManagerAdapter(current))
		aiService.SetPatrolThresholdProvider(ai.NewAlertThresholdAdapter(current))
		wireAlertFlappingPostmortem(current, aiService.GetPatrolService(), r.aiSettingsHandler.GetTriggerManagerForOrg(orgID))
	})
	return alertBridge
}

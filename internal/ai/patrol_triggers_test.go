package ai

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
)

// --- TriggerManager construction ---

func TestNewTriggerManager_Defaults(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	tm := NewTriggerManager(cfg)

	if tm == nil {
		t.Fatal("expected non-nil TriggerManager")
	}
	if tm.minResourceInterval != 2*time.Minute {
		t.Errorf("expected minResourceInterval 2m, got %v", tm.minResourceInterval)
	}
	if tm.minGlobalInterval != 30*time.Second {
		t.Errorf("expected minGlobalInterval 30s, got %v", tm.minGlobalInterval)
	}
	if tm.maxPendingTriggers != 10 {
		t.Errorf("expected maxPendingTriggers 10, got %d", tm.maxPendingTriggers)
	}
	if tm.baseInterval != 15*time.Minute {
		t.Errorf("expected baseInterval 15m, got %v", tm.baseInterval)
	}
	if tm.currentInterval != 15*time.Minute {
		t.Errorf("expected currentInterval to equal baseInterval, got %v", tm.currentInterval)
	}
	if tm.busyThreshold != 5 {
		t.Errorf("expected busyThreshold 5, got %d", tm.busyThreshold)
	}
}

func TestTriggerManagerDoesNotMergeDistinctObjectivesOnSameResource(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(TriggerManagerConfig{MaxPendingTriggers: 10})
	base := PatrolScope{
		Reason:      TriggerReasonObjectiveEvidence,
		ResourceIDs: []string{"camera-1"},
		Priority:    triggerPriorityObjective,
	}
	first := base
	first.ObjectiveContext = &aicontracts.PatrolObjectiveContext{ObjectiveID: "keep-camera-online", Revision: 1, ObserverID: "observer-1", ObserverVersion: 1}
	second := base
	second.ObjectiveContext = &aicontracts.PatrolObjectiveContext{ObjectiveID: "keep-recording-current", Revision: 1, ObserverID: "observer-2", ObserverVersion: 1}

	if !tm.TriggerPatrol(first) || !tm.TriggerPatrol(second) {
		t.Fatal("distinct objective trigger was rejected")
	}
	if got := tm.GetPendingCount(); got != 2 {
		t.Fatalf("distinct objective triggers on one resource were conflated; pending=%d", got)
	}
	if !tm.TriggerPatrol(first) || tm.GetPendingCount() != 2 {
		t.Fatal("an exact repeated objective trigger should merge")
	}
}

func TestQueueObjectiveCoverageCarriesExactIntentAndExpandsEstateScope(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(TriggerManagerConfig{MaxPendingTriggers: 10})
	patrol := NewPatrolService(nil, nil)
	patrol.SetTriggerManager(tm)
	patrol.SetUnifiedResourceProvider(&mockUnifiedResourceProvider{getAllFunc: func() []unifiedresources.Resource {
		return []unifiedresources.Resource{{ID: "node-2"}, {ID: "node-1"}, {ID: "node-1"}}
	}})
	objective := PatrolObjective{
		ID: "objective-1", Revision: 7, Brief: "Keep playback smooth",
		OptionalContext: "Prefer event evidence", Status: PatrolObjectiveActive,
	}

	if !patrol.QueueObjectiveCoverage(objective) {
		t.Fatal("objective coverage planning was not queued")
	}
	if tm.GetPendingCount() != 1 {
		t.Fatalf("pending objective plans = %d, want 1", tm.GetPendingCount())
	}
	queued := tm.pendingTriggers[0]
	if queued.Reason != TriggerReasonObjectiveChanged || queued.ObjectiveContext == nil {
		t.Fatalf("queued scope = %+v", queued)
	}
	if !slicesEqual(queued.ResourceIDs, []string{"node-1", "node-2"}) {
		t.Fatalf("expanded resource IDs = %v", queued.ResourceIDs)
	}
	if queued.ObjectiveContext.ObjectiveID != objective.ID || queued.ObjectiveContext.Revision != objective.Revision || queued.ObjectiveContext.Brief != objective.Brief || queued.ObjectiveContext.Context != objective.OptionalContext {
		t.Fatalf("queued objective context = %+v", queued.ObjectiveContext)
	}

	revised := objective
	revised.Revision++
	if !patrol.QueueObjectiveCoverage(revised) || tm.GetPendingCount() != 2 {
		t.Fatal("materially revised objective was incorrectly merged with stale planning work")
	}
	paused := objective
	paused.Status = PatrolObjectivePaused
	if patrol.QueueObjectiveCoverage(paused) {
		t.Fatal("paused objective queued coverage work")
	}
}

func TestNewTriggerManager_ZeroDefaults(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(TriggerManagerConfig{})
	if tm.minResourceInterval != 2*time.Minute {
		t.Errorf("expected default minResourceInterval, got %v", tm.minResourceInterval)
	}
	if tm.minGlobalInterval != 30*time.Second {
		t.Errorf("expected default minGlobalInterval, got %v", tm.minGlobalInterval)
	}
	if tm.maxPendingTriggers != 10 {
		t.Errorf("expected default maxPendingTriggers, got %d", tm.maxPendingTriggers)
	}
	if tm.baseInterval != 15*time.Minute {
		t.Errorf("expected default baseInterval, got %v", tm.baseInterval)
	}
	if tm.busyThreshold != 5 {
		t.Errorf("expected default busyThreshold, got %d", tm.busyThreshold)
	}
	if tm.eventWindow != 5*time.Minute {
		t.Errorf("expected default eventWindow, got %v", tm.eventWindow)
	}
}

// --- TriggerPatrol queueing ---

func TestTriggerPatrol_AcceptsAndQueues(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	scope := AlertTriggeredPatrolScope("a1", "res-1", "node", "cpu")

	accepted := tm.TriggerPatrol(scope)
	if !accepted {
		t.Fatal("expected trigger to be accepted")
	}
	if tm.GetPendingCount() != 1 {
		t.Errorf("expected 1 pending trigger, got %d", tm.GetPendingCount())
	}
}

func TestTriggerPatrol_QueueFull_RejectsLowerPriority(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MaxPendingTriggers = 2
	tm := NewTriggerManager(cfg)

	// Fill queue with high priority
	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r1"}})
	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r2"}})

	// Try to add a lower-priority trigger — should be rejected
	accepted := tm.TriggerPatrol(PatrolScope{Priority: 20, Reason: TriggerReasonScheduled})
	if accepted {
		t.Error("expected lower-priority trigger to be rejected when queue is full of higher priority")
	}
	if tm.GetPendingCount() != 2 {
		t.Errorf("expected 2 pending triggers, got %d", tm.GetPendingCount())
	}
}

func TestTriggerPatrol_QueueFull_ReplacesLowestPriority(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MaxPendingTriggers = 2
	tm := NewTriggerManager(cfg)

	// Fill queue with mixed priority
	tm.TriggerPatrol(PatrolScope{Priority: 20, Reason: TriggerReasonScheduled, ResourceIDs: []string{"r1"}})
	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r2"}})

	// Add a high-priority trigger — should replace the priority-20 one
	accepted := tm.TriggerPatrol(PatrolScope{Priority: 90, Reason: TriggerReasonManual, ResourceIDs: []string{"r3"}})
	if !accepted {
		t.Error("expected higher-priority trigger to be accepted when it can replace a lower one")
	}
	if tm.GetPendingCount() != 2 {
		t.Errorf("expected 2 pending triggers (replaced lowest), got %d", tm.GetPendingCount())
	}
}

func TestTriggerPatrol_DeduplicatesMergesPriority(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())

	// Queue a trigger
	tm.TriggerPatrol(PatrolScope{
		Priority:    40,
		Reason:      TriggerReasonAlertCleared,
		ResourceIDs: []string{"res-1"},
	})
	// Queue the same trigger with higher priority
	accepted := tm.TriggerPatrol(PatrolScope{
		Priority:    80,
		Reason:      TriggerReasonAlertCleared,
		ResourceIDs: []string{"res-1"},
	})
	if !accepted {
		t.Error("expected duplicate trigger to be accepted (merged)")
	}
	if tm.GetPendingCount() != 1 {
		t.Errorf("expected 1 pending (deduplicated), got %d", tm.GetPendingCount())
	}

	// Priority should have been upgraded
	tm.mu.Lock()
	if tm.pendingTriggers[0].Priority != 80 {
		t.Errorf("expected priority to be upgraded to 80, got %d", tm.pendingTriggers[0].Priority)
	}
	tm.mu.Unlock()
}

// --- processPendingTriggers ---

func TestProcessPendingTriggers_PriorityOrder(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MinGlobalInterval = 0 // disable global rate limit for this test
	tm := NewTriggerManager(cfg)

	var executed []string
	var mu sync.Mutex
	tm.SetOnTrigger(func(_ context.Context, scope PatrolScope) {
		mu.Lock()
		executed = append(executed, string(scope.Reason))
		mu.Unlock()
	})

	// Queue triggers with different priorities
	tm.TriggerPatrol(PatrolScope{Priority: 20, Reason: TriggerReasonScheduled, ResourceIDs: []string{"r1"}})
	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r2"}})
	tm.TriggerPatrol(PatrolScope{Priority: 100, Reason: TriggerReasonManual, ResourceIDs: []string{"r3"}})

	// Process — should pick highest priority first
	ctx := context.Background()
	tm.processPendingTriggers(ctx)

	mu.Lock()
	defer mu.Unlock()
	if len(executed) != 1 {
		t.Fatalf("expected 1 execution, got %d", len(executed))
	}
	if executed[0] != string(TriggerReasonManual) {
		t.Errorf("expected manual (priority 100) to be executed first, got %s", executed[0])
	}
	if tm.GetPendingCount() != 2 {
		t.Errorf("expected 2 remaining triggers, got %d", tm.GetPendingCount())
	}
}

func TestProcessPendingTriggers_EmptyQueue(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	var called int32
	tm.SetOnTrigger(func(_ context.Context, scope PatrolScope) {
		atomic.AddInt32(&called, 1)
	})

	ctx := context.Background()
	tm.processPendingTriggers(ctx)

	if atomic.LoadInt32(&called) != 0 {
		t.Error("expected no callback when queue is empty")
	}
}

func TestProcessPendingTriggers_NilCallback(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	tm.TriggerPatrol(PatrolScope{Priority: 50, Reason: TriggerReasonScheduled})

	// No callback set — should not panic
	ctx := context.Background()
	tm.processPendingTriggers(ctx)

	if tm.GetPendingCount() != 1 {
		t.Errorf("expected trigger to remain in queue when callback is nil, got %d", tm.GetPendingCount())
	}
}

func TestProcessPendingTriggers_GlobalRateLimit(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MinGlobalInterval = 1 * time.Hour // very long rate limit
	tm := NewTriggerManager(cfg)

	var callCount int32
	tm.SetOnTrigger(func(_ context.Context, scope PatrolScope) {
		atomic.AddInt32(&callCount, 1)
	})

	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r1"}})

	ctx := context.Background()

	// First call should execute (lastGlobalPatrol is zero)
	tm.processPendingTriggers(ctx)
	if atomic.LoadInt32(&callCount) != 1 {
		t.Fatal("expected first call to execute")
	}

	// Add another trigger
	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"r2"}})

	// Second call should be rate-limited
	tm.processPendingTriggers(ctx)
	if atomic.LoadInt32(&callCount) != 1 {
		t.Error("expected second call to be rate-limited")
	}
	if tm.GetPendingCount() != 1 {
		t.Errorf("expected trigger to remain in queue, got %d", tm.GetPendingCount())
	}
}

func TestProcessPendingTriggers_ResourceRateLimit(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MinGlobalInterval = 0               // disable global rate limit
	cfg.MinResourceInterval = 1 * time.Hour // very long resource rate limit
	tm := NewTriggerManager(cfg)

	var executed []string
	var mu sync.Mutex
	tm.SetOnTrigger(func(_ context.Context, scope PatrolScope) {
		mu.Lock()
		executed = append(executed, scope.ResourceIDs[0])
		mu.Unlock()
	})

	tm.TriggerPatrol(PatrolScope{Priority: 80, Reason: TriggerReasonAlertFired, ResourceIDs: []string{"res-1"}})

	ctx := context.Background()
	tm.processPendingTriggers(ctx)

	// First execution should succeed
	mu.Lock()
	if len(executed) != 1 || executed[0] != "res-1" {
		t.Fatalf("expected first execution on res-1")
	}
	mu.Unlock()

	// Queue another trigger for the same resource
	tm.TriggerPatrol(PatrolScope{Priority: 90, Reason: TriggerReasonManual, ResourceIDs: []string{"res-1"}})

	// Should be skipped due to resource rate limit
	tm.processPendingTriggers(ctx)
	mu.Lock()
	if len(executed) != 1 {
		t.Error("expected second call on same resource to be rate-limited")
	}
	mu.Unlock()
}

func TestProcessPendingTriggers_RetryAfterBackoff(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.MinGlobalInterval = 0
	tm := NewTriggerManager(cfg)

	var callCount int32
	tm.SetOnTrigger(func(_ context.Context, scope PatrolScope) {
		atomic.AddInt32(&callCount, 1)
	})

	// Queue a trigger with RetryAfter in the future
	tm.TriggerPatrol(PatrolScope{
		Priority:    80,
		Reason:      TriggerReasonAlertFired,
		ResourceIDs: []string{"r1"},
	})
	// Manually set RetryAfter on the queued trigger
	tm.mu.Lock()
	tm.pendingTriggers[0].RetryAfter = time.Now().Add(1 * time.Hour)
	tm.mu.Unlock()

	ctx := context.Background()
	tm.processPendingTriggers(ctx)

	if atomic.LoadInt32(&callCount) != 0 {
		t.Error("expected trigger with future RetryAfter to be skipped")
	}
	if tm.GetPendingCount() != 1 {
		t.Errorf("expected trigger to remain in queue, got %d", tm.GetPendingCount())
	}
}

// --- updateAdaptiveInterval ---

func TestUpdateAdaptiveInterval_BusyMode(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.BusyThreshold = 3
	tm := NewTriggerManager(cfg)

	// Add enough events to trigger busy mode
	tm.mu.Lock()
	for i := 0; i < 3; i++ {
		tm.recentEvents = append(tm.recentEvents, time.Now())
	}
	tm.updateAdaptiveInterval()
	interval := tm.currentInterval
	tm.mu.Unlock()

	if interval != 5*time.Minute {
		t.Errorf("expected busy interval 5m, got %v", interval)
	}
}

func TestUpdateAdaptiveInterval_QuietMode(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())

	tm.mu.Lock()
	tm.recentEvents = nil // no events
	tm.updateAdaptiveInterval()
	interval := tm.currentInterval
	tm.mu.Unlock()

	if interval != 30*time.Minute {
		t.Errorf("expected quiet interval 30m, got %v", interval)
	}
}

func TestUpdateAdaptiveInterval_NormalMode(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.BusyThreshold = 5
	tm := NewTriggerManager(cfg)

	// Add a few events (less than busy threshold, more than zero)
	tm.mu.Lock()
	tm.recentEvents = []time.Time{time.Now(), time.Now()}
	tm.updateAdaptiveInterval()
	interval := tm.currentInterval
	tm.mu.Unlock()

	if interval != cfg.BaseInterval {
		t.Errorf("expected normal interval %v, got %v", cfg.BaseInterval, interval)
	}
}

// --- GetCurrentInterval / GetStatus ---

func TestGetCurrentInterval(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())

	interval := tm.GetCurrentInterval()
	if interval != 15*time.Minute {
		t.Errorf("expected default interval 15m, got %v", interval)
	}
}

func TestGetStatus(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	tm.TriggerPatrol(PatrolScope{Priority: 50, Reason: TriggerReasonScheduled})

	status := tm.GetStatus()
	if status.Running {
		t.Error("expected not running before Start()")
	}
	if status.PendingTriggers != 1 {
		t.Errorf("expected 1 pending trigger, got %d", status.PendingTriggers)
	}
	// CurrentInterval is now in milliseconds (15 minutes = 900000ms)
	expectedMs := int64(15 * time.Minute / time.Millisecond)
	if status.CurrentInterval != expectedMs {
		t.Errorf("expected current interval %dms, got %dms", expectedMs, status.CurrentInterval)
	}
	if !status.AlertTriggersEnabled || !status.AnomalyTriggersEnabled {
		t.Fatalf("expected both scoped trigger sources to default on, got %+v", status)
	}
}

// --- Start / Stop ---

func TestStartStop(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tm.Start(ctx)

	status := tm.GetStatus()
	if !status.Running {
		t.Error("expected running after Start()")
	}

	// Double start should be a no-op
	tm.Start(ctx)

	tm.Stop()

	status = tm.GetStatus()
	if status.Running {
		t.Error("expected not running after Stop()")
	}

	// Double stop should be a no-op
	tm.Stop()
}

func TestTriggerPatrol_RejectsDisabledAlertTriggerSource(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	tm.SetEventTriggerConfig(PatrolEventTriggerConfig{
		AlertTriggersEnabled:   false,
		AnomalyTriggersEnabled: true,
	})

	if accepted := tm.TriggerPatrol(PatrolScope{
		Priority:    triggerPriorityAlertFired,
		Reason:      TriggerReasonAlertFired,
		ResourceIDs: []string{"res-1"},
	}); accepted {
		t.Fatal("expected alert-driven patrol trigger to be rejected when alert source is disabled")
	}
}

func TestTriggerPatrol_RejectsDisabledAnomalyTriggerSource(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	tm.SetEventTriggerConfig(PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: false,
	})

	if accepted := tm.TriggerPatrol(PatrolScope{
		Priority:    triggerPriorityAnomaly,
		Reason:      TriggerReasonAnomalyDetected,
		ResourceIDs: []string{"res-1"},
	}); accepted {
		t.Fatal("expected anomaly-driven patrol trigger to be rejected when anomaly source is disabled")
	}
}

func TestTriggerPatrol_RejectsBlockedEventTriggerRuntime(t *testing.T) {
	t.Parallel()
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	tm.SetEventTriggerConfig(PatrolEventTriggerConfig{
		AlertTriggersEnabled:   true,
		AnomalyTriggersEnabled: true,
	})
	tm.SetEventTriggerBlock(BackgroundAutomationEventTriggerBlock())

	if accepted := tm.TriggerPatrol(PatrolScope{
		Priority:    triggerPriorityAlertFired,
		Reason:      TriggerReasonAlertFired,
		ResourceIDs: []string{"res-1"},
	}); accepted {
		t.Fatal("expected alert-driven patrol trigger to be rejected when runtime policy blocks event triggers")
	}
	if accepted := tm.TriggerPatrol(PatrolScope{
		Priority:    triggerPriorityManual,
		Reason:      TriggerReasonManual,
		ResourceIDs: []string{"res-1"},
	}); !accepted {
		t.Fatal("expected manual patrol trigger to bypass event trigger runtime block")
	}

	status := tm.GetStatus()
	if !status.EventTriggersBlocked {
		t.Fatal("expected trigger status to expose runtime block")
	}
	if status.EventTriggersBlockedReason != EventTriggerBlockReasonBackgroundAutomationDisabled {
		t.Fatalf("event trigger block reason = %q", status.EventTriggersBlockedReason)
	}
	if status.EventTriggersBlockedMessage == "" {
		t.Fatal("expected user-facing event trigger block message")
	}
	if !status.AlertTriggersEnabled || !status.AnomalyTriggersEnabled {
		t.Fatal("expected runtime block not to rewrite configured trigger preferences")
	}
}

// --- Scope factory functions ---

func TestAlertTriggeredPatrolScope(t *testing.T) {
	t.Parallel()
	scope := AlertTriggeredPatrolScope("alert-1", "res-1", "node", "cpu")

	if scope.Reason != TriggerReasonAlertFired {
		t.Errorf("expected reason alert_fired, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityAlertFired {
		t.Errorf("expected priority %d, got %d", triggerPriorityAlertFired, scope.Priority)
	}
	if len(scope.ResourceIDs) != 1 || scope.ResourceIDs[0] != "res-1" {
		t.Errorf("expected resource res-1, got %v", scope.ResourceIDs)
	}
	if scope.AlertIdentifier != "alert-1" {
		t.Errorf("expected alertIdentifier alert-1, got %s", scope.AlertIdentifier)
	}
	if scope.Depth != PatrolDepthQuick {
		t.Errorf("expected quick depth, got %v", scope.Depth)
	}
}

func TestPatrolScopeFactories_IgnoreLegacyResourceTypes(t *testing.T) {
	t.Parallel()
	scope := AlertTriggeredPatrolScope("alert-legacy", "res-legacy", "docker_container", "docker_cpu")
	if len(scope.ResourceTypes) != 0 {
		t.Fatalf("expected empty resource type filter for legacy alias, got %v", scope.ResourceTypes)
	}

	cleared := AlertClearedPatrolScope("alert-k8s", "res-k8s", "kubernetes_cluster")
	if len(cleared.ResourceTypes) != 0 {
		t.Fatalf("expected empty resource type filter for legacy alias, got %v", cleared.ResourceTypes)
	}

	anomaly := AnomalyDetectedPatrolScope("res-host", "host", "cpu", 95, 50)
	if len(anomaly.ResourceTypes) != 0 {
		t.Fatalf("expected empty resource type filter for legacy alias, got %v", anomaly.ResourceTypes)
	}
}

func TestPatrolScopeFactories_CanonicalizeTrueNASToAgent(t *testing.T) {
	t.Parallel()
	scope := AlertTriggeredPatrolScope("alert-truenas", "res-truenas", "truenas", "offline")
	if len(scope.ResourceTypes) != 1 || scope.ResourceTypes[0] != "agent" {
		t.Fatalf("expected canonical agent scope for truenas host, got %v", scope.ResourceTypes)
	}
}

func TestAlertClearedPatrolScope(t *testing.T) {
	t.Parallel()
	scope := AlertClearedPatrolScope("alert-2", "res-2", "vm")

	if scope.Reason != TriggerReasonAlertCleared {
		t.Errorf("expected reason alert_cleared, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityAlertCleared {
		t.Errorf("expected priority %d, got %d", triggerPriorityAlertCleared, scope.Priority)
	}
	if scope.AlertIdentifier != "alert-2" {
		t.Errorf("expected alertIdentifier alert-2, got %s", scope.AlertIdentifier)
	}
}

func TestAnomalyDetectedPatrolScope(t *testing.T) {
	t.Parallel()
	scope := AnomalyDetectedPatrolScope("res-3", "node", "cpu", 95.0, 50.0)

	if scope.Reason != TriggerReasonAnomalyDetected {
		t.Errorf("expected reason anomaly, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityAnomaly {
		t.Errorf("expected priority %d, got %d", triggerPriorityAnomaly, scope.Priority)
	}
	if scope.Depth != PatrolDepthNormal {
		t.Errorf("expected normal depth, got %v", scope.Depth)
	}
}

func TestAnomalyTriggeredPatrolScope_SeverityPriority(t *testing.T) {
	t.Parallel()
	tests := []struct {
		severity string
		expected int
	}{
		{"critical", 85},
		{"high", 70},
		{"medium", 60},
		{"low", 60},
	}

	for _, tt := range tests {
		t.Run(tt.severity, func(t *testing.T) {
			scope := AnomalyTriggeredPatrolScope("r1", "node", "cpu", tt.severity)
			if scope.Priority != tt.expected {
				t.Errorf("severity %s: expected priority %d, got %d", tt.severity, tt.expected, scope.Priority)
			}
		})
	}
}

func TestUserActionPatrolScope(t *testing.T) {
	t.Parallel()
	scope := UserActionPatrolScope("f1", "res-4", "dismiss")

	if scope.Reason != TriggerReasonUserAction {
		t.Errorf("expected reason user_action, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityUserAction {
		t.Errorf("expected priority %d, got %d", triggerPriorityUserAction, scope.Priority)
	}
	if scope.FindingID != "f1" {
		t.Errorf("expected findingID f1, got %s", scope.FindingID)
	}
}

func TestManualPatrolScope(t *testing.T) {
	t.Parallel()
	scope := ManualPatrolScope([]string{"r1", "r2"}, PatrolDepthNormal)

	if scope.Reason != TriggerReasonManual {
		t.Errorf("expected reason manual, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityManual {
		t.Errorf("expected priority %d, got %d", triggerPriorityManual, scope.Priority)
	}
	if len(scope.ResourceIDs) != 2 {
		t.Errorf("expected 2 resource IDs, got %d", len(scope.ResourceIDs))
	}
	if scope.Depth != PatrolDepthNormal {
		t.Errorf("expected normal depth, got %v", scope.Depth)
	}
}

func TestScheduledPatrolScope(t *testing.T) {
	t.Parallel()
	scope := ScheduledPatrolScope()

	if scope.Reason != TriggerReasonScheduled {
		t.Errorf("expected reason scheduled, got %s", scope.Reason)
	}
	if scope.Priority != triggerPriorityScheduled {
		t.Errorf("expected priority %d, got %d", triggerPriorityScheduled, scope.Priority)
	}
	if scope.Depth != PatrolDepthNormal {
		t.Errorf("expected normal depth, got %v", scope.Depth)
	}
}

// --- slicesEqual ---

func TestSlicesEqual(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		a, b     []string
		expected bool
	}{
		{"both empty", nil, nil, true},
		{"both empty slices", []string{}, []string{}, true},
		{"different lengths", []string{"a"}, []string{"a", "b"}, false},
		{"same single element", []string{"a"}, []string{"a"}, true},
		{"different single element", []string{"a"}, []string{"b"}, false},
		{"same elements same order", []string{"a", "b"}, []string{"a", "b"}, true},
		{"same elements different order", []string{"b", "a"}, []string{"a", "b"}, true},
		{"different elements", []string{"a", "b"}, []string{"a", "c"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := slicesEqual(tt.a, tt.b)
			if result != tt.expected {
				t.Errorf("slicesEqual(%v, %v) = %v, want %v", tt.a, tt.b, result, tt.expected)
			}
		})
	}
}

// --- PatrolDepth.String ---

func TestPatrolDepth_String(t *testing.T) {
	t.Parallel()
	tests := []struct {
		depth    PatrolDepth
		expected string
	}{
		{PatrolDepthQuick, "quick"},
		{PatrolDepthNormal, "normal"},
		{PatrolDepth(99), "unknown"},
	}

	for _, tt := range tests {
		result := tt.depth.String()
		if result != tt.expected {
			t.Errorf("PatrolDepth(%d).String() = %q, want %q", tt.depth, result, tt.expected)
		}
	}
}

// --- cleanupOldEvents ---

func TestCleanupOldEvents(t *testing.T) {
	t.Parallel()
	cfg := DefaultTriggerManagerConfig()
	cfg.EventWindow = 1 * time.Minute
	tm := NewTriggerManager(cfg)

	tm.mu.Lock()
	tm.recentEvents = []time.Time{
		time.Now().Add(-2 * time.Minute),  // old, should be removed
		time.Now().Add(-30 * time.Second), // recent, should be kept
		time.Now(),                        // current, should be kept
	}
	tm.cleanupOldEvents()
	count := len(tm.recentEvents)
	tm.mu.Unlock()

	if count != 2 {
		t.Errorf("expected 2 events after cleanup, got %d", count)
	}
}

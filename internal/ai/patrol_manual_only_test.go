package ai

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPatrolManualOnlyConfigAndStatus(t *testing.T) {
	cfg := config.NewDefaultAIConfig()
	cfg.Enabled = true
	cfg.SetPatrolInterval(0)
	svc := &Service{}
	patrolCfg := svc.patrolConfigFromAIConfig(cfg)
	if !patrolCfg.Enabled || !patrolCfg.ManualOnly {
		t.Fatalf("manual only: enabled=%v manual_only=%v", patrolCfg.Enabled, patrolCfg.ManualOnly)
	}
	if triggers := patrolEventTriggerConfigFromAIConfig(cfg); triggers.AlertTriggersEnabled || triggers.AnomalyTriggersEnabled {
		t.Fatalf("manual only left triggers on: %+v", triggers)
	}

	p := NewPatrolService(nil, nil)
	p.nextScheduledAt = time.Now().Add(time.Hour)
	p.SetConfig(PatrolConfig{Enabled: true, ManualOnly: true, Interval: 6 * time.Hour})
	if status := p.GetStatus(); !status.Enabled || status.NextPatrolAt != nil || status.IntervalMs != 0 {
		t.Fatalf("manual-only status promises a schedule: %+v", status)
	}
}

// The timer runs on its own for a day without starting a check; choosing a
// schedule starts it again.
func TestPatrolManualOnlyLoopStartsNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := NewPatrolService(nil, nil)
		// A blocked runtime records each attempted run without calling a model.
		blocked := PatrolConfig{Enabled: true, ManualOnly: true, Interval: 6 * time.Hour, RuntimeBlockedReason: "test"}
		p.SetConfig(blocked)
		p.configChanged = make(chan struct{}, 1)
		p.stopCh = make(chan struct{})
		attempts := func() time.Time {
			p.mu.RLock()
			defer p.mu.RUnlock()
			return p.lastBlockedAt
		}
		start := attempts()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go p.patrolLoop(ctx)
		time.Sleep(25 * time.Hour)
		synctest.Wait()
		if got := attempts(); !got.Equal(start) {
			t.Fatalf("manual only started a check at %v", got)
		}

		blocked.ManualOnly = false
		p.SetConfig(blocked)
		changed := attempts()
		time.Sleep(6*time.Hour + time.Minute)
		synctest.Wait()
		if got := attempts(); got.Sub(changed) != 6*time.Hour {
			t.Fatalf("first scheduled check came %v after choosing a schedule, want 6h", got.Sub(changed))
		}
		cancel()
		synctest.Wait()
	})
}

func TestPatrolManualOnlyRefusesAutomaticScopedRuns(t *testing.T) {
	for _, tc := range []struct {
		reason TriggerReason
		runs   bool
	}{
		{TriggerReasonAlertFired, false},
		{TriggerReasonAlertCleared, false},
		{TriggerReasonAnomalyDetected, false},
		{TriggerReasonObjectiveEvidence, false},
		// The alert bridge labels events it doesn't recognise as manual.
		{TriggerReasonManual, false},
		{TriggerReasonObjectiveChanged, true},
	} {
		p := NewPatrolService(nil, nil)
		p.SetConfig(PatrolConfig{Enabled: true, ManualOnly: true, Interval: time.Hour, RuntimeBlockedReason: "test"})
		p.lastBlockedAt = time.Time{}
		p.TriggerScopedPatrol(context.Background(), PatrolScope{ResourceIDs: []string{"vm-1"}, Reason: tc.reason})
		if got := !p.lastBlockedAt.IsZero(); got != tc.runs {
			t.Errorf("%s: attempted=%v, want %v", tc.reason, got, tc.runs)
		}
	}
}

func TestPatrolManualOnlyPlansEachOutcomeOnce(t *testing.T) {
	p := NewPatrolService(nil, nil)
	p.SetConfig(PatrolConfig{Enabled: true, ManualOnly: true, Interval: time.Hour})
	now := time.Now()
	longAgo := now.Add(-48 * time.Hour)
	if !p.objectiveCoverageAttemptDue(PatrolObjective{}, now) {
		t.Error("a new outcome is never planned")
	}
	if p.objectiveCoverageAttemptDue(PatrolObjective{LastPlanningAttemptAt: &longAgo}, now) {
		t.Error("manual only retries planning on a schedule")
	}
}

// Off must hold from the first moment after a restart, before any settings save.
func TestStartPatrolKeepsPatrolOff(t *testing.T) {
	cfg := config.NewDefaultAIConfig()
	cfg.Enabled = true
	cfg.PatrolEnabled = false
	p := NewPatrolService(nil, nil)
	svc := &Service{cfg: cfg, patrolService: p}
	svc.StartPatrol(context.Background())
	if status := p.GetStatus(); status.Enabled || status.RuntimeState != PatrolRuntimeStateDisabled {
		t.Fatalf("Patrol was turned off but starts as enabled=%v state=%s", status.Enabled, status.RuntimeState)
	}
	if p.IsStarted() {
		t.Fatal("the schedule started with Patrol off")
	}
}

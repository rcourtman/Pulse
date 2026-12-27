package ai

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

// A check on a slow local model can take more than the 20 minutes after which
// a newer one may start. The old check still ends at some point, and must not
// report the newer one as finished.
func TestLateRunDoesNotEndTheRunThatReplacedIt(t *testing.T) {
	service := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	service.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	service.provider = &mockProvider{}

	entered := make(chan chan struct{}, 2)
	service.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(context.Context, PatrolExecuteRequest, ChatStreamCallback) (*PatrolStreamResponse, error) {
			release := make(chan struct{})
			entered <- release
			<-release
			return &PatrolStreamResponse{Content: "Nothing to report."}, nil
		},
	})
	patrol := NewPatrolService(service, &mockStateProvider{state: models.StateSnapshot{
		Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online"}},
	}})
	patrol.SetConfig(PatrolConfig{Enabled: true, AnalyzeNodes: true})

	if _, accepted := patrol.ForcePatrol(context.Background()); !accepted {
		t.Fatal("the first run was not accepted")
	}
	releaseSlow := <-entered
	patrol.mu.Lock()
	patrol.runStartedAt = time.Now().Add(-21 * time.Minute)
	patrol.mu.Unlock()

	newer, accepted := patrol.ForcePatrol(context.Background())
	if !accepted {
		t.Fatal("the newer run was not accepted")
	}
	releaseNewer := <-entered

	waitForRuns := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for len(patrol.GetRunHistory(10)) < want {
			if time.Now().After(deadline) {
				t.Fatalf("%d runs recorded, want %d", len(patrol.GetRunHistory(10)), want)
			}
			time.Sleep(time.Millisecond)
		}
		// The slot is given back just after the record is written.
		time.Sleep(50 * time.Millisecond)
	}
	close(releaseSlow)
	waitForRuns(1)
	if status := patrol.GetStatus(); !status.Running || status.CurrentRunID != newer.RunID {
		t.Errorf("the newer run is still going, but the status is running=%v run=%q", status.Running, status.CurrentRunID)
	}
	if third, accepted := patrol.ForcePatrol(context.Background()); accepted {
		t.Errorf("a third run %s started next to the newer one", third.RunID)
		close(<-entered)
	}
	close(releaseNewer)
	waitForRuns(2)
	if patrol.GetStatus().Running {
		t.Error("the newer run did not end")
	}
}

// Turning AI off while a check or an investigation is going on must not start
// the next investigation: it would use the provider and could plan a fix.
func TestTurningAIOffStartsNoMoreInvestigations(t *testing.T) {
	orch := newOneSlotOrchestrator()
	ps := newInvestigationQueuePatrol(t, orch)
	ps.recordFinding(queueTestFinding("first", FindingSeverityWarning))
	orch.expectStart(t, "first")
	ps.recordFinding(queueTestFinding("second", FindingSeverityCritical))

	off := *ps.aiService.GetConfig()
	off.Enabled = false
	ps.aiService.mu.Lock()
	ps.aiService.cfg = &off
	ps.aiService.mu.Unlock()

	orch.finish(t, "first")
	orch.expectNoStart(t)
	ps.dispatchPatrolInvestigations(&AIAnalysisResult{Findings: []*Finding{queueTestFinding("second", FindingSeverityCritical)}})
	orch.expectNoStart(t)
	ps.investigationWg.Wait()
}

// The status is turned into JSON after GetStatus returns, while runs go on.
func TestPatrolStatusIsNotChangedByLaterRuns(t *testing.T) {
	ps := NewPatrolService(nil, nil)
	first := time.Now().Add(-time.Hour)
	ps.lastFullPatrol, ps.lastActivity = first, first
	ps.lastBlockedReason, ps.lastBlockedAt = "no provider", first
	status := ps.GetStatus()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ps.recordAcceptedRunFailure(&patrolRunStart{id: "1", startedAt: time.Now()}, TriggerReasonManual, "failed", "")
		ps.setBlockedReasonWithCause("circuit breaker is open", "")
	}()
	if _, err := json.Marshal(status); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if !status.LastPatrolAt.Equal(first) || !status.LastActivityAt.Equal(first) || !status.BlockedAt.Equal(first) {
		t.Fatalf("a later run changed the status: %v %v %v", status.LastPatrolAt, status.LastActivityAt, status.BlockedAt)
	}
}

// Ten checks can wait. A repeat of one that waits already needs no room, so it
// must not push out another one, nor be refused.
func TestRepeatedTriggerDoesNotPushAnotherOutOfAFullQueue(t *testing.T) {
	tm := NewTriggerManager(DefaultTriggerManagerConfig())
	if !tm.TriggerPatrol(AlertClearedPatrolScope("cleared", "vm-0", "vm")) {
		t.Fatal("not queued")
	}
	for _, id := range []string{"vm-1", "vm-2", "vm-3", "vm-4", "vm-5", "vm-6", "vm-7", "vm-8", "vm-9"} {
		if !tm.TriggerPatrol(AlertTriggeredPatrolScope("alert-"+id, id, "vm", "cpu")) {
			t.Fatalf("%s not queued", id)
		}
	}
	if !tm.TriggerPatrol(AlertTriggeredPatrolScope("alert-vm-1", "vm-1", "vm", "cpu")) {
		t.Error("the repeat was refused although its check is waiting")
	}
	if got := tm.GetPendingCount(); got != 10 {
		t.Errorf("%d checks are waiting, want 10", got)
	}
	if !tm.TriggerPatrol(AlertClearedPatrolScope("cleared", "vm-0", "vm")) {
		t.Error("the repeat of the least urgent check was refused")
	}
}

package ai

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/circuit"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestRunScopedPatrol_Disabled(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	ps.config = PatrolConfig{Enabled: false}
	ps.runScopedPatrol(context.Background(), PatrolScope{ResourceIDs: []string{"node-1"}})
	// No panic and no state changes expected.
}

func TestRunScopedPatrol_RequeueWhenRunInProgress(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	ps.config = PatrolConfig{Enabled: true}
	ps.runInProgress = true

	scope := PatrolScope{ResourceIDs: []string{"node-1"}, Reason: TriggerReasonManual}
	ps.runScopedPatrol(context.Background(), scope)

	if !ps.runInProgress {
		t.Fatalf("expected runInProgress to remain true when run is already in progress")
	}
}

func TestRunScopedPatrol_StuckRunClearsAndNoStateProvider(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, nil)
	ps.config = PatrolConfig{Enabled: true}
	ps.runInProgress = true
	ps.runStartedAt = time.Now().Add(-21 * time.Minute)

	ps.runScopedPatrol(context.Background(), PatrolScope{ResourceIDs: []string{"node-1"}, Reason: TriggerReasonManual})

	if ps.runInProgress {
		t.Fatalf("expected stuck run to be cleared")
	}
}

func TestRunScopedPatrol_StoresEffectiveScopeResourceIDs(t *testing.T) {
	t.Parallel()
	persistence := config.NewConfigPersistence(t.TempDir())
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	svc.provider = &mockProvider{}

	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
	svc.SetChatService(&mockChatService{
		executor: executor,
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return &PatrolStreamResponse{Content: "no issues"}, nil
		},
	})

	stateProvider := &mockStateProvider{
		state: models.StateSnapshot{
			DockerHosts: []models.DockerHost{
				{
					ID:       "docker-host-1",
					Hostname: "docker-1",
					Containers: []models.DockerContainer{
						{ID: "container-1", Name: "web"},
						{ID: "container-2", Name: "db"},
					},
				},
			},
		},
	}

	ps := NewPatrolService(svc, stateProvider)
	ps.SetConfig(PatrolConfig{
		Enabled:       true,
		Interval:      10 * time.Minute,
		AnalyzeDocker: true,
	})

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs:   []string{"web"},
		ResourceTypes: []string{"app-container"},
		Reason:        TriggerReasonManual,
		NoStream:      true,
	})

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected 1 scoped patrol run, got %d", len(runs))
	}

	run := runs[0]
	if len(run.ScopeResourceIDs) != 1 || run.ScopeResourceIDs[0] != "web" {
		t.Fatalf("expected requested scope IDs [web], got %v", run.ScopeResourceIDs)
	}
	if len(run.EffectiveScopeResourceIDs) == 0 {
		t.Fatalf("expected non-empty effective scope resource IDs")
	}
	if !containsScopeID(run.EffectiveScopeResourceIDs, "container-1") {
		t.Fatalf("expected effective scope IDs to include matched container, got %v", run.EffectiveScopeResourceIDs)
	}
	if !containsScopeID(run.EffectiveScopeResourceIDs, "docker-host-1") {
		t.Fatalf("expected effective scope IDs to include docker host, got %v", run.EffectiveScopeResourceIDs)
	}
	if containsScopeID(run.EffectiveScopeResourceIDs, "container-2") {
		t.Fatalf("expected effective scope IDs to exclude unrelated container, got %v", run.EffectiveScopeResourceIDs)
	}
}

func TestRunScopedPatrol_RecordsSuccessfulHalfOpenProbe(t *testing.T) {
	t.Parallel()
	persistence := config.NewConfigPersistence(t.TempDir())
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	svc.provider = &mockProvider{}
	svc.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return &PatrolStreamResponse{Content: "no issues"}, nil
		},
	})
	ps := NewPatrolService(svc, &mockStateProvider{state: models.StateSnapshot{
		Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online"}},
	}})
	ps.SetConfig(PatrolConfig{Enabled: true, AnalyzeNodes: true})
	breaker := circuit.NewBreaker("patrol", circuit.Config{
		FailureThreshold: 1,
		SuccessThreshold: 1,
		InitialBackoff:   time.Nanosecond,
	})
	breaker.RecordFailure(errors.New("transient provider failure"))
	ps.SetCircuitBreaker(breaker)

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"node-1"},
		Reason:      TriggerReasonManual,
		NoStream:    true,
	})

	if breaker.State() != circuit.StateClosed {
		t.Fatalf("successful scoped provider call must close half-open circuit, got %s", breaker.State())
	}
	if got := breaker.GetStatus().TotalSuccesses; got != 1 {
		t.Fatalf("successful scoped provider call recorded %d successes, want 1", got)
	}
}

func TestRunScopedPatrol_RecordsProviderFailure(t *testing.T) {
	t.Parallel()
	persistence := config.NewConfigPersistence(t.TempDir())
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	svc.provider = &mockProvider{}
	providerErr := errors.New("provider connection reset")
	svc.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return nil, providerErr
		},
	})
	ps := NewPatrolService(svc, &mockStateProvider{state: models.StateSnapshot{
		Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online"}},
	}})
	ps.SetConfig(PatrolConfig{Enabled: true, AnalyzeNodes: true})
	breaker := circuit.NewBreaker("patrol", circuit.Config{FailureThreshold: 3})
	ps.SetCircuitBreaker(breaker)

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"node-1"},
		Reason:      TriggerReasonManual,
		NoStream:    true,
	})

	status := breaker.GetStatus()
	if status.TotalFailures != 1 || status.ConsecutiveFailures != 1 {
		t.Fatalf("scoped provider failure was not recorded exactly once: %+v", status)
	}
	if !strings.Contains(status.LastError, providerErr.Error()) {
		t.Fatalf("scoped circuit error = %q, want underlying cause %q", status.LastError, providerErr)
	}
}

func TestRunScopedPatrol_EarlyCollectionFailureDoesNotAcquireHalfOpenProbe(t *testing.T) {
	t.Parallel()
	ps := NewPatrolService(nil, mockPatrolStateProvider{state: models.StateSnapshot{}})
	ps.SetConfig(PatrolConfig{Enabled: true, AnalyzeNodes: true})
	breaker := circuit.NewBreaker("patrol", circuit.Config{
		FailureThreshold: 1,
		SuccessThreshold: 1,
		InitialBackoff:   time.Nanosecond,
	})
	breaker.RecordFailure(errors.New("transient provider failure"))
	ps.SetCircuitBreaker(breaker)

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"missing-node"},
		Reason:      TriggerReasonManual,
	})

	if breaker.State() != circuit.StateOpen {
		t.Fatalf("collection-only failure must not acquire a half-open provider probe, got %s", breaker.State())
	}
}

func TestRunScopedPatrol_PhysicalDiskScopeRuns(t *testing.T) {
	t.Parallel()
	persistence := config.NewConfigPersistence(t.TempDir())
	svc := NewService(persistence, nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	svc.provider = &mockProvider{}

	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
	svc.SetChatService(&mockChatService{
		executor: executor,
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return &PatrolStreamResponse{Content: "disk scope ok"}, nil
		},
	})

	stateProvider := &mockStateProvider{
		state: models.StateSnapshot{
			PhysicalDisks: []models.PhysicalDisk{
				{ID: "disk-1", DevPath: "/dev/sda", Model: "sda", Health: "PASSED"},
			},
		},
	}

	ps := NewPatrolService(svc, stateProvider)
	ps.SetConfig(PatrolConfig{
		Enabled:        true,
		Interval:       10 * time.Minute,
		AnalyzeStorage: true,
	})

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs:   []string{"/dev/sda"},
		ResourceTypes: []string{"physical_disk"},
		Reason:        TriggerReasonManual,
		NoStream:      true,
	})

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected 1 scoped patrol run, got %d", len(runs))
	}

	run := runs[0]
	if run.StorageChecked != 1 {
		t.Fatalf("expected scoped physical disk patrol to count 1 storage resource, got %d", run.StorageChecked)
	}
	if !containsScopeID(run.EffectiveScopeResourceIDs, "disk-1") {
		t.Fatalf("expected effective scope IDs to include disk-1, got %v", run.EffectiveScopeResourceIDs)
	}
}

func containsScopeID(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestPatrolLogResourceIDs_TruncatesLongLists(t *testing.T) {
	t.Parallel()
	ids := make([]string, scopedPatrolLogIDLimit+2)
	for i := range ids {
		ids[i] = "id-" + string(rune('a'+i))
	}

	logIDs := patrolLogResourceIDs(ids)
	if len(logIDs) != scopedPatrolLogIDLimit+1 {
		t.Fatalf("expected %d logged IDs including truncation marker, got %d", scopedPatrolLogIDLimit+1, len(logIDs))
	}
	if logIDs[scopedPatrolLogIDLimit] != "... +2 more" {
		t.Fatalf("expected truncation marker, got %q", logIDs[scopedPatrolLogIDLimit])
	}
	if logIDs[0] != "id-a" || logIDs[scopedPatrolLogIDLimit-1] != "id-j" {
		t.Fatalf("expected first %d IDs to be preserved, got %v", scopedPatrolLogIDLimit, logIDs)
	}
}

package ai

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// Turning the Assistant on wires the unified store while watches already
// record findings.
func TestPatrolService_UnifiedCallbacksCanBeSetWhileFindingsAreRecorded(t *testing.T) {
	for i := 0; i < 30; i++ {
		p := NewPatrolService(nil, nil)
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			p.recordFindingWithInvestigation(concurrencyTestFinding("f1"), false)
		}()
		go func() {
			defer wg.Done()
			f := concurrencyTestFinding(generateFindingID(patrolRuntimeResourceID, "reliability", patrolRuntimeFindingKey))
			p.findings.Add(f)
			p.resolvePatrolRuntimeFailureFinding("test")
		}()
		go func() {
			defer wg.Done()
			p.SetUnifiedFindingCallback(func(*Finding) bool { return true })
		}()
		go func() {
			defer wg.Done()
			p.SetUnifiedFindingResolver(func(string) {})
		}()
		wg.Wait()
	}
}

// Two settings saves at once start Patrol and change its configuration.
func TestPatrolService_ConfigCanChangeWhileStarting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	for i := 0; i < 30; i++ {
		p := NewPatrolService(nil, nil)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			p.Start(ctx)
		}()
		go func() {
			defer wg.Done()
			p.SetConfig(DefaultPatrolConfig())
		}()
		wg.Wait()
		p.Stop()
	}
}

// Changing Patrol's mode, or pressing Emergency Stop, must not edit settings
// that a status request is still reading.
func TestService_PatrolModeCanChangeWhileReadinessIsRead(t *testing.T) {
	cfg := readinessTestConfig()
	service := NewService(nil, nil)
	service.cfg = cfg
	result := emptyPatrolModelReadinessResult()
	result.Provider = config.AIProviderOllama
	result.Model = "test-model"
	result.Success = true
	result.Status = PatrolModelReadinessPass
	result.CacheKey = service.patrolModelReadinessCacheKey(cfg, result.Provider, result.Model)
	service.recordPatrolModelReadiness(result, time.Now())

	next := *cfg
	next.PatrolActionEmergencyStop = true
	next.PatrolAutonomyLevel = config.PatrolAutonomyMonitor

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			service.PatrolRuntimeReadiness()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 1000; i++ {
			if err := service.ApplyPatrolAutonomyConfig(&next); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Wait()

	if got := service.GetConfig(); !got.PatrolActionEmergencyStop {
		t.Fatal("Emergency Stop was not applied")
	}
}

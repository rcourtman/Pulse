package ai

import (
	"context"
	"sync"
	"testing"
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

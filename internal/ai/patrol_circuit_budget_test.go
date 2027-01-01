package ai

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/circuit"
)

// After provider failures one trial run decides whether Patrol may use the
// model again. Running out of budget on that run says nothing about the
// provider, and must not use up the only trial there will ever be.
func TestRecordPatrolCircuitResult_BudgetRefusalKeepsTheTrialRun(t *testing.T) {
	breaker := circuit.NewBreaker("patrol", circuit.Config{FailureThreshold: 1, SuccessThreshold: 1, InitialBackoff: time.Nanosecond, MaxBackoff: time.Nanosecond, BackoffMultiplier: 1})
	breaker.RecordFailure(errors.New("provider down"))
	if !breaker.Allow() {
		t.Fatal("no trial run after the backoff")
	}
	recordPatrolCircuitResult(breaker, true, 1, fmt.Errorf("patrol: %w", ErrCostBudgetExceeded))
	if !breaker.Allow() {
		t.Fatal("a budget refusal left Patrol blocked with no further trial run")
	}
}

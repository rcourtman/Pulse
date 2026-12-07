package ai

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/circuit"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/cost"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

type retryUsageMockChatService struct {
	executor *tools.PulseToolExecutor
	attempts []struct {
		resp *PatrolStreamResponse
		err  error
	}
	callIdx int
}

func (m *retryUsageMockChatService) CreateSession(ctx context.Context) (*ChatSession, error) {
	return &ChatSession{ID: "patrol-main"}, nil
}
func (m *retryUsageMockChatService) ExecuteStream(ctx context.Context, req ChatExecuteRequest, callback ChatStreamCallback) error {
	return nil
}
func (m *retryUsageMockChatService) ExecutePatrolStream(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
	idx := m.callIdx
	m.callIdx++
	if idx >= len(m.attempts) {
		return &PatrolStreamResponse{Content: "done"}, nil
	}
	return m.attempts[idx].resp, m.attempts[idx].err
}
func (m *retryUsageMockChatService) GetMessages(ctx context.Context, sessionID string) ([]ChatMessage, error) {
	return nil, nil
}
func (m *retryUsageMockChatService) DeleteSession(ctx context.Context, sessionID string) error {
	return nil
}
func (m *retryUsageMockChatService) ReloadConfig(ctx context.Context, cfg *config.AIConfig) error {
	return nil
}
func (m *retryUsageMockChatService) IsRunning() bool { return true }
func (m *retryUsageMockChatService) GetExecutor() *tools.PulseToolExecutor {
	return m.executor
}

func TestRunAIAnalysisState_RetainsRetryAttemptUsageAndAvoidsDoubleCounting(t *testing.T) {
	t.Parallel()
	for _, usageRecorded := range []bool{false, true} {
		name := "unrecorded_fallback"
		if usageRecorded {
			name = "already_recorded_per_turn"
		}
		t.Run(name, func(t *testing.T) {
			costStore := cost.NewStore(30)
			aiSvc := &Service{
				cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-opus-5-5"},
				costStore: costStore,
			}
			mockCS := &retryUsageMockChatService{
				executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
				attempts: []struct {
					resp *PatrolStreamResponse
					err  error
				}{
					{
						resp: &PatrolStreamResponse{
							InputTokens:              8000,
							OutputTokens:             200,
							CacheCreationInputTokens: 1000,
							CacheReadInputTokens:     4000,
							UsageRecorded:            usageRecorded,
						},
						err: errors.New("maximum context length is 2048 tokens"),
					},
					{
						resp: &PatrolStreamResponse{
							Content:              "All systems checked.",
							InputTokens:          3000,
							OutputTokens:         500,
							CacheReadInputTokens: 500,
							UsageRecorded:        usageRecorded,
						},
						err: nil,
					},
				},
			}
			aiSvc.chatService = mockCS
			ps := NewPatrolService(aiSvc, nil)

			// Build a state with >1024 seed tokens so the 1000-token retry budget
			// genuinely compacts the seed context and triggers a second attempt.
			state := models.StateSnapshot{}
			for i := 0; i < 60; i++ {
				state.Nodes = append(state.Nodes, models.Node{
					ID:       fmt.Sprintf("pve-node-%02d", i),
					Name:     fmt.Sprintf("pve-node-%02d", i),
					Instance: "pve1",
					Status:   "online",
					CPU:      0.95,
					Memory:   models.Memory{Usage: 95},
				})
			}
			res, err := ps.runAIAnalysisState(context.Background(), patrolRuntimeStateForTest(ps, state), nil, "exec-retry-usage")
			if err != nil {
				t.Fatalf("runAIAnalysisState: %v", err)
			}
			if mockCS.callIdx != 2 {
				t.Fatalf("expected 2 attempts (initial + retry), got %d", mockCS.callIdx)
			}
			if res.InputTokens != 11000 || res.OutputTokens != 700 || res.CacheCreationInputTokens != 1000 || res.CacheReadInputTokens != 4500 {
				t.Fatalf("unexpected summed result tokens: %+v", res)
			}
			events := costStore.ListEvents(30)
			if usageRecorded {
				if len(events) != 0 {
					t.Fatalf("expected 0 extra cost events when UsageRecorded=true, got %d", len(events))
				}
			} else {
				if len(events) != 2 {
					t.Fatalf("expected 2 cost events (attempt 1 + retry), got %d", len(events))
				}
				sumIn := events[0].InputTokens + events[1].InputTokens
				sumOut := events[0].OutputTokens + events[1].OutputTokens
				if sumIn != 11000 || sumOut != 700 {
					t.Fatalf("recorded tokens = (%d, %d), want (11000, 700)", sumIn, sumOut)
				}
			}
		})
	}
}

func TestRecordPatrolCircuitResult_IgnoresWrappedMidRunBudgetError(t *testing.T) {
	t.Parallel()
	cfg := circuit.DefaultConfig()
	cfg.FailureThreshold = 1
	cfg.InitialBackoff = time.Minute
	breaker := circuit.NewBreaker("patrol-test", cfg)
	midRunErr := fmt.Errorf("agentic patrol failed: %w", fmt.Errorf("budget exceeded: %w", &CostBudgetExceededError{
		SpentUSD:  21.0,
		BudgetUSD: 20.0,
		Days:      30,
	}))
	recordPatrolCircuitResult(breaker, true, 1, midRunErr)
	if !breaker.Allow() {
		t.Fatal("mid-run budget exhaustion must not trip the circuit breaker")
	}
}

func TestRunAIAnalysisState_FallbackPreservesPerTurnTierPricingForHaiku55(t *testing.T) {
	t.Parallel()
	costStore := cost.NewStore(30)
	aiSvc := &Service{
		cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-haiku-5-5"},
		costStore: costStore,
	}
	mockCS := &retryUsageMockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		attempts: []struct {
			resp *PatrolStreamResponse
			err  error
		}{
			{
				resp: &PatrolStreamResponse{
					Content:       "Checked.",
					InputTokens:   120_000,
					UsageRecorded: false,
					TurnUsages: []PatrolTurnUsage{
						{InputTokens: 60_000},
						{InputTokens: 60_000},
					},
				},
			},
		},
	}
	aiSvc.chatService = mockCS
	ps := NewPatrolService(aiSvc, nil)

	state := models.StateSnapshot{
		Nodes: []models.Node{{ID: "pve1", Name: "pve1", Instance: "pve1", Status: "online"}},
	}
	_, err := ps.runAIAnalysisState(context.Background(), patrolRuntimeStateForTest(ps, state), nil, "exec-haiku-tier")
	if err != nil {
		t.Fatalf("runAIAnalysisState: %v", err)
	}
	events := costStore.ListEvents(30)
	if len(events) != 2 {
		t.Fatalf("expected 2 per-turn cost events, got %d", len(events))
	}
	summary := costStore.GetSummary(30)
	// Two 60k turns stay in Haiku 5.5 <=100k tier ($0.10/MTok) => $0.012, NOT $0.060.
	wantUSD := 0.012
	if !summary.Totals.PricingKnown || math.Abs(summary.Totals.EstimatedUSD-wantUSD) > 1e-9 {
		t.Fatalf("EstimatedUSD = %f (known=%v), want %f", summary.Totals.EstimatedUSD, summary.Totals.PricingKnown, wantUSD)
	}
}

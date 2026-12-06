package chat

import (
	"context"
	"errors"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/cost"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

func TestExecutePatrolStream_EnforcesMidRunBudgetFromInFlightTurns(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
	errBudget := errors.New("30-day budget exceeded")

	service := &Service{
		started:   true,
		sessions:  store,
		executor:  executor,
		costStore: costStore,
		cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-opus-5-5"},
	}
	service.SetBudgetChecker(func() error {
		if summary := costStore.GetSummary(30); summary.Totals.PricingKnown && summary.Totals.EstimatedUSD >= 1.00 {
			return errBudget
		}
		return nil
	})

	calls := 0
	service.providerFactory = func(modelStr string) (providers.StreamingProvider, error) {
		return &mockStreamingProvider{
			chatStreamFunc: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				calls++
				// Turn 1 emits a tool call and spends $1.20 on Opus 5.5 ($4/MTok input -> 300k input = $1.20).
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{
						StopReason:  "tool_use",
						InputTokens: 300_000,
						ToolCalls: []providers.ToolCall{{
							ID:    "call-1",
							Name:  "patrol_get_findings",
							Input: map[string]any{},
						}},
					},
				})
				return nil
			},
		}, nil
	}

	resp, err := service.ExecutePatrolStream(context.Background(), PatrolRequest{
		Prompt:   "check fleet",
		MaxTurns: 5,
	}, func(StreamEvent) {})
	if !errors.Is(err, errBudget) {
		t.Fatalf("expected budget error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected mid-run budget to stop after turn 1, got %d provider calls", calls)
	}
	if resp == nil || !resp.UsageRecorded {
		t.Fatalf("expected partial response with UsageRecorded=true, got %+v", resp)
	}
	if resp.InputTokens != 300_000 {
		t.Fatalf("InputTokens = %d, want 300000", resp.InputTokens)
	}
	events := costStore.ListEvents(30)
	if len(events) != 1 {
		t.Fatalf("expected 1 recorded cost event, got %d", len(events))
	}
	if events[0].UseCase != "patrol" || events[0].Provider != "anthropic" || events[0].InputTokens != 300_000 {
		t.Fatalf("unexpected recorded event: %+v", events[0])
	}
}

func TestExecutePatrolStream_RecordsCacheOnlyUsage(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	service := &Service{
		started:   true,
		sessions:  store,
		executor:  tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		costStore: costStore,
		cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-opus-5-5"},
	}
	service.providerFactory = func(modelStr string) (providers.StreamingProvider, error) {
		return &mockStreamingProvider{
			chatStreamFunc: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				callback(providers.StreamEvent{Type: "content", Data: providers.ContentEvent{Text: "ok"}})
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{
						CacheReadInputTokens: 250_000,
					},
				})
				return nil
			},
		}, nil
	}

	resp, err := service.ExecutePatrolStream(context.Background(), PatrolRequest{
		Prompt:   "check",
		MaxTurns: 1,
	}, func(StreamEvent) {})
	if err != nil {
		t.Fatalf("ExecutePatrolStream: %v", err)
	}
	if !resp.UsageRecorded || resp.CacheReadInputTokens != 250_000 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	events := costStore.ListEvents(30)
	if len(events) != 1 || events[0].CacheReadInputTokens != 250_000 {
		t.Fatalf("expected cache-only event recorded, got %+v", events)
	}
}

func TestExecuteInvestigationStream_RecordsTurnUsageAndEnforcesMidRunBudget(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	errBudget := errors.New("investigation budget exceeded")
	registry := unifiedresources.NewRegistry(nil)
	service := &Service{
		started:  true,
		sessions: store,
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{
			ReadState:               registry,
			UnifiedResourceProvider: unifiedresources.NewUnifiedAIAdapter(registry),
		}),
		costStore: costStore,
		cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-opus-5-5"},
	}
	service.SetBudgetChecker(func() error {
		if summary := costStore.GetSummary(30); summary.Totals.PricingKnown && summary.Totals.EstimatedUSD >= 1.00 {
			return errBudget
		}
		return nil
	})
	calls := 0
	service.providerFactory = func(modelStr string) (providers.StreamingProvider, error) {
		return &mockStreamingProvider{
			chatStreamFunc: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				calls++
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{
						StopReason:  "tool_use",
						InputTokens: 300_000,
						ToolCalls: []providers.ToolCall{{
							ID:    "call-1",
							Name:  "patrol_conclude_investigation",
							Input: map[string]any{"outcome": "needs_attention", "summary": "still investigating"},
						}},
					},
				})
				return nil
			},
		}, nil
	}

	_, err = service.ExecuteInvestigationStream(context.Background(), InvestigationRunRequest{
		Prompt:       "investigate finding",
		MaxTurns:     5,
		ResourceType: "docker",
		ResourceID:   "docker:host1:web",
		Identity: tools.ProposalIdentity{
			ProposalID:      "prop-1",
			FindingID:       "finding-1",
			InvestigationID: "inv-1",
		},
	}, func(StreamEvent) {})
	if !errors.Is(err, errBudget) {
		t.Fatalf("expected budget error, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected stop after 1 turn, got %d", calls)
	}
	events := costStore.ListEvents(30)
	if len(events) != 1 {
		t.Fatalf("expected 1 investigation cost event, got %d", len(events))
	}
	if events[0].UseCase != "patrol" || events[0].FindingID != "finding-1" || events[0].TargetID != "docker:host1:web" {
		t.Fatalf("unexpected investigation cost event: %+v", events[0])
	}
}

func TestExecutePatrolStream_RecordsUsageFromInterruptedStreamWithoutDone(t *testing.T) {
	t.Parallel()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	service := &Service{
		started:   true,
		sessions:  store,
		executor:  tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		costStore: costStore,
		cfg:       &config.AIConfig{PatrolModel: "anthropic:claude-opus-5-5"},
	}
	service.providerFactory = func(modelStr string) (providers.StreamingProvider, error) {
		return &mockStreamingProvider{
			chatStreamFunc: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				callback(providers.StreamEvent{
					Type: "usage",
					Data: providers.UsageEvent{
						InputTokens:          45_000,
						OutputTokens:         1_200,
						CacheReadInputTokens: 10_000,
					},
				})
				return errors.New("stream error from Anthropic")
			},
		}, nil
	}

	resp, err := service.ExecutePatrolStream(context.Background(), PatrolRequest{
		Prompt:   "check",
		MaxTurns: 1,
	}, func(StreamEvent) {})
	if err == nil {
		t.Fatal("expected error from interrupted stream")
	}
	// AgenticLoop retries a pre-visible-event stream error once, so both billed
	// interrupted attempts (2 x 45k input, 1.2k output, 10k cache read) must be recorded.
	if resp == nil || !resp.UsageRecorded || resp.InputTokens != 90_000 || resp.OutputTokens != 2_400 || resp.CacheReadInputTokens != 20_000 {
		t.Fatalf("unexpected partial response: %+v", resp)
	}
	if len(resp.TurnUsages) != 2 {
		t.Fatalf("expected 2 per-attempt TurnUsages, got %+v", resp.TurnUsages)
	}
	events := costStore.ListEvents(30)
	if len(events) != 2 || events[0].InputTokens != 45_000 || events[1].InputTokens != 45_000 {
		t.Fatalf("expected both interrupted attempts recorded in costStore, got %+v", events)
	}
}

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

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

// A Patrol run on an OpenAI-compatible service that served most of the prompt
// from its cache must reach the ledger, and the mid-run budget, at the cached
// price while still reporting every token it sent.
func TestExecutePatrolStream_SeparatesOpenAICachedInput(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"All clear\"},\"finish_reason\":\"stop\"}]}\n\n" +
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":40000,\"completion_tokens\":500,\"prompt_tokens_details\":{\"cached_tokens\":32000}}}\n\n" +
			"data: [DONE]\n\n"))
	}))
	defer server.Close()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	service := &Service{
		started: true, sessions: store, costStore: costStore,
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		cfg:      &config.AIConfig{PatrolModel: "openai:gpt-4o-mini"},
		providerFactory: func(string) (providers.StreamingProvider, error) {
			return providers.NewOpenAICompatibleClient("openai", "key", "gpt-4o-mini", server.URL, 5*time.Second), nil
		},
	}
	var done DoneData
	resp, err := service.ExecutePatrolStream(context.Background(), PatrolRequest{Prompt: "check fleet", MaxTurns: 1}, func(event StreamEvent) {
		if event.Type == "done" {
			if err := json.Unmarshal(event.Data, &done); err != nil {
				t.Errorf("done event: %v", err)
			}
		}
	})
	if err != nil {
		t.Fatalf("ExecutePatrolStream: %v", err)
	}
	if resp.InputTokens != 8000 || resp.CacheReadInputTokens != 32000 {
		t.Fatalf("input/cached = %d/%d, want 8000/32000", resp.InputTokens, resp.CacheReadInputTokens)
	}
	if done.InputTokens+done.CacheReadInputTokens != 40000 {
		t.Fatalf("done event = %+v, want 40000 prompt tokens", done)
	}
	totals := costStore.GetSummary(30).Totals
	want := 0.008*0.15 + 0.032*0.075 + 0.0005*0.60
	if totals.TotalTokens != 40500 || math.Abs(totals.EstimatedUSD-want) > 1e-9 {
		t.Fatalf("ledger = %d tokens $%f, want 40500 tokens $%f", totals.TotalTokens, totals.EstimatedUSD, want)
	}
}

// A native Gemini Patrol run that requests a deprecated alias (or future alias)
// records the serving modelVersion from the SSE response, prices it at the
// serving model's rates without fabricating cache-write tokens, and enforces
// the mid-run budget boundary against that spend.
func TestExecutePatrolStream_GeminiModelVersionAndBudget(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"All clear\"}]},\"finishReason\":\"STOP\"}],\"modelVersion\":\"models/gemini-4-carbon\",\"usageMetadata\":{\"promptTokenCount\":500000,\"cachedContentTokenCount\":250000,\"candidatesTokenCount\":10000,\"thoughtsTokenCount\":15000}}\n\n"))
	}))
	defer server.Close()
	store, err := NewSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewSessionStore: %v", err)
	}
	costStore := cost.NewStore(30)
	service := &Service{
		started: true, sessions: store, costStore: costStore,
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		cfg:      &config.AIConfig{PatrolModel: "gemini:gemini-4-unlisted-alias"},
		providerFactory: func(string) (providers.StreamingProvider, error) {
			return providers.NewGeminiClient("key", "gemini-4-unlisted-alias", server.URL, 5*time.Second), nil
		},
	}
	resp, err := service.ExecutePatrolStream(context.Background(), PatrolRequest{Prompt: "check fleet", MaxTurns: 1}, func(StreamEvent) {})
	if err != nil {
		t.Fatalf("ExecutePatrolStream: %v", err)
	}
	if resp.InputTokens != 250000 || resp.CacheReadInputTokens != 250000 || resp.CacheCreationInputTokens != 0 || resp.OutputTokens != 25000 {
		t.Fatalf("unexpected usage buckets: %+v", resp)
	}
	events := costStore.ListEvents(30)
	if len(events) != 1 || events[0].RequestModel != "gemini:gemini-4-unlisted-alias" || events[0].ResponseModel != "gemini-4-carbon" {
		t.Fatalf("expected saved usage event to retain request and serving modelVersion, got %+v", events)
	}
	summary := costStore.GetSummary(30)
	// Carbon: 0.25M * $4.00 + 0.25M * $0.20 + 0.025M * $20.00 = $1.00 + $0.05 + $0.50 = $1.55.
	wantUSD := 1.55
	if !summary.Totals.PricingKnown || math.Abs(summary.Totals.EstimatedUSD-wantUSD) > 1e-9 {
		t.Fatalf("summary totals = %+v, want known $%.2f", summary.Totals, wantUSD)
	}
	if len(summary.ProviderModels) != 1 || summary.ProviderModels[0].Provider != "gemini" || summary.ProviderModels[0].Model != "gemini-4-carbon" {
		t.Fatalf("expected resolved model gemini-4-carbon, got %+v", summary.ProviderModels)
	}
}

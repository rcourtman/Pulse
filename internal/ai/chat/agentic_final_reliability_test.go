package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
)

func TestAgenticLoop_FinalSummaryPreservesRunStartPromptCacheAndResponseModel(t *testing.T) {
	t.Parallel()

	var requests []providers.ChatRequest
	var recorded []TurnUsage
	provider := &stubStreamingProvider{
		chatStream: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
			requests = append(requests, req)
			switch len(requests) {
			case 1:
				// Normal evidence turn before the final turn.
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{
						Model: "gemini-3.8-flash-001",
						ToolCalls: []providers.ToolCall{{
							ID:    "q-1",
							Name:  agentcapabilities.PulseQueryToolName,
							Input: map[string]interface{}{"action": "search", "query": "disks"},
						}},
					},
				})
				return nil
			case 2:
				// Final turn records the conclusion and crosses a wall-clock second boundary
				// so a fresh time.Now() call in ensureFinalTextResponseAt would mutate CURRENT TIME.
				time.Sleep(1100 * time.Millisecond)
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{
						Model: "gemini-3.8-flash-001",
						ToolCalls: []providers.ToolCall{{
							ID:   "c-1",
							Name: agentcapabilities.PatrolConcludeInvestigationToolName,
							Input: map[string]interface{}{
								"outcome": "needs_attention",
								"reason":  "disk usage high",
							},
						}},
					},
				})
				return nil
			default:
				callback(providers.StreamEvent{
					Type: "usage",
					Data: providers.UsageEvent{
						Model:                    "gemini-3.8-flash-001",
						InputTokens:              1200,
						OutputTokens:             140,
						CacheReadInputTokens:     1000,
						CacheCreationInputTokens: 0,
					},
				})
				callback(providers.StreamEvent{
					Type: "content",
					Data: providers.ContentEvent{Text: "Final investigation summary."},
				})
				callback(providers.StreamEvent{
					Type: "done",
					Data: providers.DoneEvent{},
				})
				return nil
			}
		},
	}

	capture := tools.NewProposalCapture(tools.ProposalIdentity{ProposalID: "p1", FindingID: "f1", InvestigationID: "i1"}, nil)
	loop := NewAgenticLoop(provider, newConclusionTestExecutor(capture), "Investigate finding.")
	loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)
	loop.SetProviderInfo("gemini", "gemini-3.8-flash")
	loop.SetMaxTurns(2)
	loop.SetTurnUsageRecorder(func(u TurnUsage) {
		recorded = append(recorded, u)
	})

	msgs, err := loop.ExecuteWithTools(
		context.Background(),
		"summary-cache-and-model",
		[]Message{{Role: "user", Content: "Investigate disk warning"}},
		investigationConclusionTestTools(),
		func(StreamEvent) {},
	)
	if err != nil {
		t.Fatalf("ExecuteWithTools returned error: %v", err)
	}
	if len(requests) != 3 {
		t.Fatalf("provider requests = %d, want 3 (evidence + conclude + final summary)", len(requests))
	}
	summaryReq := requests[2]
	if summaryReq.System != requests[0].System {
		t.Fatalf("final summary System mutated across second boundary:\nturn 1: %q\nsummary: %q", requests[0].System, summaryReq.System)
	}
	if summaryReq.SystemCacheablePrefix == "" {
		t.Fatal("final summary omitted SystemCacheablePrefix")
	}
	if summaryReq.SystemCacheablePrefix != requests[0].SystemCacheablePrefix {
		t.Fatalf("final summary SystemCacheablePrefix mutated:\nturn 1: %q\nsummary: %q", requests[0].SystemCacheablePrefix, summaryReq.SystemCacheablePrefix)
	}
	if len(msgs) == 0 || msgs[len(msgs)-1].Content != "Final investigation summary." {
		t.Fatalf("unexpected final message: %+v", msgs)
	}
	foundSummaryUsageModel := false
	for _, u := range recorded {
		if u.InputTokens == 1200 && u.OutputTokens == 140 && u.ResponseModel == "gemini-3.8-flash-001" {
			foundSummaryUsageModel = true
			break
		}
	}
	if !foundSummaryUsageModel {
		t.Fatalf("final summary usage event lost ResponseModel; recorded=%+v", recorded)
	}
}

func TestAgenticLoop_FinalSummaryCapturesStreamErrorAndIgnoresPostDoneError(t *testing.T) {
	t.Parallel()

	t.Run("stream error event with nil return surfaces real provider error", func(t *testing.T) {
		t.Parallel()
		calls := 0
		provider := &stubStreamingProvider{
			chatStream: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				calls++
				if calls == 1 {
					callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
					return nil
				}
				callback(providers.StreamEvent{
					Type: "error",
					Data: providers.ErrorEvent{Message: "upstream rate limit exceeded (429)"},
				})
				return nil
			},
		}

		loop := NewAgenticLoop(provider, newConclusionTestExecutor(nil), "Investigate")
		loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)

		_, err := loop.ExecuteWithTools(context.Background(), "summary-stream-err", []Message{{Role: "user", Content: "Check"}}, nil, func(StreamEvent) {})
		if err == nil {
			t.Fatal("expected error from final summary stream error event")
		}
		if !strings.Contains(err.Error(), "upstream rate limit exceeded (429)") {
			t.Fatalf("final summary lost stream error detail: %v", err)
		}
	})

	t.Run("transport error after done event keeps completed summary", func(t *testing.T) {
		t.Parallel()
		calls := 0
		provider := &stubStreamingProvider{
			chatStream: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
				calls++
				if calls == 1 {
					callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
					return nil
				}
				callback(providers.StreamEvent{
					Type: "content",
					Data: providers.ContentEvent{Text: "### Conclusion\nNEEDS_ATTENTION: disk full"},
				})
				callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
				return errors.New("unexpected EOF after close")
			},
		}

		loop := NewAgenticLoop(provider, newConclusionTestExecutor(nil), "Investigate")
		loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)

		msgs, err := loop.ExecuteWithTools(context.Background(), "summary-post-done-err", []Message{{Role: "user", Content: "Check"}}, nil, func(StreamEvent) {})
		if err != nil {
			t.Fatalf("post-done transport error discarded valid summary: %v", err)
		}
		if len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1].Content, "disk full") {
			t.Fatalf("missing completed summary after post-done error: %+v", msgs)
		}
	})
}

func TestAgenticLoop_RetryBackoffStopsImmediatelyOnContextCancel(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	calls := 0
	provider := &stubStreamingProvider{
		chatStream: func(callCtx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
			calls++
			// Cancel context shortly after returning a retryable error, while the
			// loop is sleeping in its 200ms retry backoff.
			go func() {
				time.Sleep(25 * time.Millisecond)
				cancel()
			}()
			return errors.New("connection reset by peer")
		},
	}

	loop := NewAgenticLoop(provider, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "Investigate")
	loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)

	_, err := loop.ExecuteWithTools(ctx, "retry-cancel-backoff", []Message{{Role: "user", Content: "Check"}}, nil, func(StreamEvent) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1 (canceled context must abort retry loop instead of starting attempt 2)", calls)
	}
}

func TestAgenticLoop_ContextOverflowAbortsWithoutOversizedSummary(t *testing.T) {
	t.Parallel()

	calls := 0
	provider := &stubStreamingProvider{
		chatStream: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
			calls++
			callback(providers.StreamEvent{Type: "content", Data: providers.ContentEvent{Text: "unexpected"}})
			callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
			return nil
		},
	}

	// gpt-4 has an 8,192-token context window; a 40,000-char prompt (~10,000+ tokens)
	// cannot fit even after dropping tools and pruning.
	hugePrompt := strings.Repeat("a", 40_000)
	loop := NewAgenticLoop(provider, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "System")
	loop.SetExecutionProfile(tools.ProfilePatrolInvestigation)
	loop.SetProviderInfo("openai", "gpt-4")

	_, err := loop.ExecuteWithTools(context.Background(), "overflow-abort", []Message{{Role: "user", Content: hugePrompt}}, nil, func(StreamEvent) {})
	if err == nil {
		t.Fatal("expected context window error when request cannot fit")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "context window") {
		t.Fatalf("error = %q, want context window phrasing for Patrol classifier", err.Error())
	}
	if calls != 0 {
		t.Fatalf("provider calls = %d, want 0 (must not fall through into ensureFinalTextResponse with oversized request)", calls)
	}
}

func TestAgenticLoop_ContextOverflowPruningDoesNotOrphanToolResults(t *testing.T) {
	t.Parallel()

	var captured providers.ChatRequest
	calls := 0
	provider := &stubStreamingProvider{
		chatStream: func(ctx context.Context, req providers.ChatRequest, callback providers.StreamCallback) error {
			calls++
			captured = req
			callback(providers.StreamEvent{Type: "content", Data: providers.ContentEvent{Text: "Recovered after prune."}})
			callback(providers.StreamEvent{Type: "done", Data: providers.DoneEvent{}})
			return nil
		},
	}

	// Build a 6-message history (len > 4) that exceeds gpt-4's 8,192-token limit
	// even after tool-result compaction, where the midpoint cut (len - len/2 = 3)
	// lands directly on a ToolResult message. Pruning must advance past the orphan
	// ToolResult and still fit the remaining messages under the limit.
	history := []Message{
		{Role: "user", Content: "Initial question"},
		{Role: "assistant", Content: strings.Repeat("x", 24_000), ToolCalls: []ToolCall{{ID: "call-1", Name: "pulse_query"}}},
		{Role: "user", ToolResult: &ToolResult{ToolUseID: "call-1", Content: strings.Repeat("r", 10_000)}},
		{Role: "user", ToolResult: &ToolResult{ToolUseID: "call-1b", Content: "second result of pruned assistant turn"}},
		{Role: "assistant", Content: strings.Repeat("y", 12_000)},
		{Role: "user", Content: "Latest follow-up"},
	}

	loop := NewAgenticLoop(provider, tools.NewPulseToolExecutor(tools.ExecutorConfig{}), "System")
	loop.SetProviderInfo("openai", "gpt-4")

	msgs, err := loop.ExecuteWithTools(context.Background(), "prune-no-orphan", history, nil, func(StreamEvent) {})
	if err != nil {
		t.Fatalf("ExecuteWithTools returned error: %v", err)
	}
	if calls != 1 {
		t.Fatalf("provider calls = %d, want 1", calls)
	}
	if len(captured.Messages) != 3 {
		t.Fatalf("pruned messages = %d, want 3 (initial prompt + assistant + latest user, without orphan tool result)", len(captured.Messages))
	}
	if captured.Messages[1].ToolResult != nil {
		t.Fatalf("pruning left an orphaned ToolResult directly after the initial prompt: %+v", captured.Messages)
	}
	if len(msgs) == 0 || msgs[len(msgs)-1].Content != "Recovered after prune." {
		t.Fatalf("unexpected final messages: %+v", msgs)
	}
}

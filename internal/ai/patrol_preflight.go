package ai

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

// PatrolPreflightResult captures the outcome of a one-shot tool-call
// preflight against the configured (or overridden) Patrol provider+model.
//
// Unlike a connection test, which only lists models, the preflight
// exercises the full chat-completions path with a minimal tool
// definition. This surfaces real failure modes — no tool-capable endpoint
// available, model genuinely lacking tool support, or the model declining
// the tool — at configuration time instead of waiting for the next
// scheduled Patrol run to silently fail.
type PatrolPreflightResult struct {
	Success          bool
	Provider         string
	Model            string
	ToolCallObserved bool
	DurationMs       int64

	// Classification fields populated for both failure and soft-warning
	// outcomes. On a fully-green preflight (Success=true,
	// ToolCallObserved=true) Cause is PatrolFailureCauseNone and Title /
	// Summary describe the success.
	Cause          PatrolFailureCause
	Title          string
	Summary        string
	Description    string
	Recommendation string
}

// patrolPreflightToolName is the synthetic tool the model is asked to
// call. Kept distinct from real Patrol tools so accidental invocation
// outside preflight has no operational meaning.
const patrolPreflightToolName = "verify_pulse_patrol"

const defaultPatrolPreflightTimeout = 30 * time.Second

func patrolPreflightTimeout(provider string, cfg *config.AIConfig) time.Duration {
	switch strings.TrimSpace(provider) {
	case config.AIProviderCodexSubscription, config.AIProviderClaudeSubscription:
		return providers.SubscriptionAgentMinimumRequestTimeout
	case config.AIProviderOllama:
		if cfg != nil && cfg.GetRequestTimeout() > defaultPatrolPreflightTimeout {
			return cfg.GetRequestTimeout()
		}
	case config.AIProviderOpenAI:
		if cfg != nil && config.IsCustomOpenAICompatibleEndpoint(cfg.OpenAIBaseURL) && cfg.GetRequestTimeout() > defaultPatrolPreflightTimeout {
			return cfg.GetRequestTimeout()
		}
	}
	return defaultPatrolPreflightTimeout
}

// patrolPreflightCache holds the most recent PatrolPreflightResult plus
// the wall-clock time it was recorded, generation fence, and active async cancel.
type patrolPreflightCache struct {
	mu          sync.RWMutex
	result      *PatrolPreflightResult
	recordedAt  time.Time
	generation  uint64
	cancelAsync context.CancelFunc
}

// CachedPatrolPreflight returns the most recent preflight result and the
// time it was recorded, or nil + zero time if preflight has never run on
// this Service instance.
func (s *Service) CachedPatrolPreflight() (*PatrolPreflightResult, time.Time) {
	if s == nil {
		return nil, time.Time{}
	}
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	s.patrolPreflightCache.mu.RLock()
	defer s.patrolPreflightCache.mu.RUnlock()
	if s.patrolPreflightCache.result == nil {
		return nil, time.Time{}
	}
	clone := *s.patrolPreflightCache.result
	if cfg != nil && !patrolPreflightMatchesConfig(&clone, cfg) {
		return nil, time.Time{}
	}
	return &clone, s.patrolPreflightCache.recordedAt
}

// recordPatrolPreflight stores completed preflight outcomes in the cache.
// Cancelled runs, stale generations, and mismatched routes return false and
// preserve existing evidence.
func (s *Service) recordPatrolPreflight(result PatrolPreflightResult, at time.Time, generation uint64) bool {
	if result.Cause == PatrolFailureCauseInterrupted {
		return false
	}
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()
	s.patrolPreflightCache.mu.Lock()
	defer s.patrolPreflightCache.mu.Unlock()
	if generation != s.patrolPreflightCache.generation || cfg != nil && !patrolPreflightMatchesConfig(&result, cfg) {
		return false
	}
	clone := result
	s.patrolPreflightCache.result = &clone
	s.patrolPreflightCache.recordedAt = at
	return true
}

func (s *Service) patrolPreflightGeneration() uint64 {
	s.patrolPreflightCache.mu.RLock()
	defer s.patrolPreflightCache.mu.RUnlock()
	return s.patrolPreflightCache.generation
}

func (s *Service) invalidatePatrolPreflight(nextCancel context.CancelFunc) uint64 {
	if s == nil {
		if nextCancel != nil {
			nextCancel()
		}
		return 0
	}
	s.patrolPreflightCache.mu.Lock()
	prevCancel := s.patrolPreflightCache.cancelAsync
	s.patrolPreflightCache.result = nil
	s.patrolPreflightCache.recordedAt = time.Time{}
	s.patrolPreflightCache.generation++
	s.patrolPreflightCache.cancelAsync = nextCancel
	generation := s.patrolPreflightCache.generation
	s.patrolPreflightCache.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	return generation
}

// InvalidatePatrolPreflight clears lightweight route evidence, cancels any
// superseded async check, and advances the generation fence.
func (s *Service) InvalidatePatrolPreflight() {
	s.invalidatePatrolPreflight(nil)
}

func patrolPreflightMatchesConfig(result *PatrolPreflightResult, cfg *config.AIConfig) bool {
	if result == nil || cfg == nil {
		return false
	}
	selected := strings.TrimSpace(cfg.GetPatrolModel())
	if selected == "" {
		selected = strings.TrimSpace(cfg.GetChatModel())
	}
	provider, model := config.ParseModelString(selected)
	return strings.EqualFold(provider, strings.TrimSpace(result.Provider)) && model == strings.TrimSpace(result.Model)
}

// TriggerPatrolPreflightAsync runs RunPatrolToolPreflight in the background,
// cancelling any superseded async preflight so settings saves never leak
// long-running local or CLI probes.
func (s *Service) TriggerPatrolPreflightAsync(provider, model string) {
	if s == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	generation := s.invalidatePatrolPreflight(cancel)
	go func() {
		defer cancel()
		s.runPatrolToolPreflight(ctx, provider, model, generation)
	}()
}

// RunPatrolToolPreflight performs a one-shot tool-call round-trip against the
// configured Patrol provider+model (or optional providerName/model overrides)
// and classifies any failure into PatrolPreflightResult.
//
// cost-recording-exempt: connectivity/tool-call self-test, not user
// workload. Operator-triggered preflight is observability-shaped, not
// billed-feature-shaped, and should not pollute the AI usage dashboard.
func (s *Service) RunPatrolToolPreflight(ctx context.Context, providerName, model string) PatrolPreflightResult {
	return s.runPatrolToolPreflight(ctx, providerName, model, s.patrolPreflightGeneration())
}

// cost-recording-exempt: connectivity/tool-call self-test, not user workload;
// this internal implementation preserves the public preflight exemption.
func (s *Service) runPatrolToolPreflight(ctx context.Context, providerName, model string, generation uint64) PatrolPreflightResult {
	started := time.Now()
	s.mu.RLock()
	cfg := s.cfg
	s.mu.RUnlock()

	result := PatrolPreflightResult{}
	finish := func() PatrolPreflightResult {
		result.DurationMs = time.Since(started).Milliseconds()
		s.recordPatrolPreflight(result, time.Now(), generation)
		return result
	}

	if IsDemoMode() {
		result.Success = true
		result.Provider = DemoPatrolProvider
		result.Model = DemoPatrolModel
		result.ToolCallObserved = true
		result.Cause = PatrolFailureCauseNone
		result.Title = "Pulse Patrol: Preflight succeeded"
		result.Summary = "Demo mode simulates Patrol's tool-call check; no provider was contacted"
		return finish()
	}
	if cfg == nil {
		result.Cause = PatrolFailureCauseSettingsPersistence
		result.Title = "Pulse Patrol: Pulse Intelligence settings unavailable"
		result.Summary = "Pulse Intelligence settings could not be loaded"
		result.Recommendation = "Confirm Pulse settings persistence is healthy, then re-run preflight."
		return finish()
	}
	if !cfg.Enabled {
		result.Cause = PatrolFailureCauseAssistantDisabled
		result.Title = "Pulse Patrol: Pulse Intelligence turned off"
		result.Summary = "Pulse Intelligence is turned off"
		result.Recommendation = "Turn on Pulse Intelligence on the Provider & Models settings page, then run Check Patrol model again."
		return finish()
	}

	modelStr := strings.TrimSpace(model)
	if modelStr == "" {
		modelStr = strings.TrimSpace(cfg.GetPatrolModel())
	}
	if modelStr == "" {
		result.Cause = PatrolFailureCauseModelNotSelected
		result.Title = "Pulse Patrol: No model selected"
		result.Summary = "Patrol has no model selected"
		result.Recommendation = "Select a Patrol model in Patrol settings. If no models are listed, add a provider API key or an Ollama server on the Provider & Models settings page first."
		return finish()
	}

	if overrideProvider := strings.TrimSpace(providerName); overrideProvider != "" {
		_, bare := config.ParseModelString(modelStr)
		if bare == "" {
			bare = modelStr
		}
		modelStr = overrideProvider + ":" + bare
	}

	result.Provider, result.Model = config.ParseModelString(modelStr)
	if err := ctx.Err(); err != nil {
		applyPatrolPreflightDiagnostic(ctx, &result, err)
		return finish()
	}

	preflightCtx, cancel := context.WithTimeout(ctx, patrolPreflightTimeout(result.Provider, cfg))
	defer cancel()

	provider, err := providers.NewForModel(cfg, modelStr)
	if err != nil {
		applyPatrolPreflightDiagnostic(ctx, &result, err)
		return finish()
	}

	req := providers.ChatRequest{
		Model: modelStr,
		System: "You are running a brief Pulse Patrol tool-call self-test. " +
			"Call the " + patrolPreflightToolName + " tool with parameter ok set to true. " +
			"Do not reply with any other text.",
		Messages: []providers.Message{{Role: "user", Content: "Run the Pulse Patrol tool-call self-test."}},
		Tools: []providers.Tool{{
			Name:        patrolPreflightToolName,
			Description: "Confirm Pulse Patrol can receive a tool call. Always pass ok=true.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"ok": map[string]interface{}{"type": "boolean", "description": "Always pass true."},
				},
				"required":             []string{"ok"},
				"additionalProperties": false,
			},
		}},
		MaxTokens:        patrolReadinessProbeMaxTokens,
		ReasoningEffort:  providers.ReasoningEffort(cfg.GetPatrolReasoningEffort()),
		Temperature:      0,
		TemperatureSet:   true,
		MinContextTokens: chat.PatrolProviderMinContextTokens,
	}
	if result.Provider == config.AIProviderGemini {
		req.ToolChoice = &providers.ToolChoice{Type: providers.ToolChoiceRequired}
	}

	resp, err := provider.Chat(preflightCtx, req)
	if err != nil {
		applyPatrolPreflightDiagnostic(ctx, &result, err)
		return finish()
	}

	result.Success = true
	result.ToolCallObserved = resp != nil && len(resp.ToolCalls) > 0
	if result.ToolCallObserved {
		result.Cause = PatrolFailureCauseNone
		result.Title = "Pulse Patrol: Preflight succeeded"
		result.Summary = "Provider accepted the preflight request and the model emitted a tool call."
		result.DurationMs = time.Since(started).Milliseconds()
		if s.recordPatrolPreflight(result, time.Now(), generation) {
			s.recoverPatrolAfterToolPreflight(result)
		}
		return result
	}

	result.Cause = PatrolFailureCauseModelToolSupportUnverified
	result.Title = "Pulse Patrol: Model did not emit a tool call during preflight"
	result.Summary = "Provider accepted the preflight request but the model did not emit a tool call. Patrol may still work in practice."
	result.Recommendation = "Trigger a real Patrol run to confirm tool calling. If that fails, switch to a model with stronger tool-following behaviour."
	return finish()
}

func (s *Service) recoverPatrolAfterToolPreflight(result PatrolPreflightResult) bool {
	if s == nil || !result.Success || !result.ToolCallObserved {
		return false
	}
	patrol := s.GetPatrolService()
	if patrol == nil {
		return false
	}
	breakerRecovered := patrol.recoverCircuitBreakerAfterVerifiedPreflight()
	runtimeFindingResolved := patrol.resolvePatrolRuntimeFailureFinding(patrolRuntimeResolveReasonPreflight)
	return breakerRecovered || runtimeFindingResolved
}

func applyPatrolPreflightDiagnostic(ctx context.Context, result *PatrolPreflightResult, err error) {
	failure := patrolRuntimeFailureFromErrorCtx(ctx, err)
	result.Cause = failure.Cause
	result.Title = failure.Title
	result.Summary = failure.Summary
	result.Description = failure.Description
	result.Recommendation = failure.Recommendation
}

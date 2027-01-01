package chat

import (
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
)

const (
	// Watch is an automatic structured decision loop, not an open-ended
	// investigation. Keep enough room for complete finding arguments while
	// preventing a concise check from inheriting a provider's unbounded default.
	patrolDetectionRunOutputAllowance  = 7_000
	patrolDetectionTurnOutputAllowance = 2_048
	patrolDetectionRecoveryAllowance   = 4_096
	patrolDetectionSummaryAllowance    = 1_024
	patrolDetectionMinimumAllowance    = 512

	// PatrolProviderMinContextTokens is the minimum runtime context requested
	// for every Watch and investigation model turn. The readiness probe uses
	// the same value: certifying a model with a larger Ollama num_ctx than the
	// live loop would silently truncate the production prompt and tool schemas.
	// A full run's tool schemas take 10,000 to 13,000 tokens before any
	// infrastructure context, so 16,384 left no room for what Patrol reads.
	PatrolProviderMinContextTokens = 32_768
)

func applyExecutionRuntimeEnvelope(req *providers.ChatRequest, profile tools.ExecutionProfile) {
	if req == nil {
		return
	}
	if profile == tools.ProfilePatrolDetection || profile == tools.ProfilePatrolInvestigation {
		req.MinContextTokens = PatrolProviderMinContextTokens
	}
}

// requestContextLimit returns how many input tokens req may carry. A window the
// request itself sets also has to hold the model's answer.
func requestContextLimit(model string, req providers.ChatRequest) int {
	limit := providers.RequestContextWindowTokens(model, req.MinContextTokens)
	if limit < providers.ContextWindowTokens(model) {
		limit -= max(req.MaxTokens, patrolDetectionTurnOutputAllowance)
	}
	return limit
}

func effectivePatrolDetectionReasoningEffort(configured providers.ReasoningEffort) providers.ReasoningEffort {
	if configured != "" && configured.Valid() {
		return configured
	}
	return providers.ReasoningEffortLow
}

func effectivePatrolRecoveryReasoningEffort(configured providers.ReasoningEffort) providers.ReasoningEffort {
	if configured == providers.ReasoningEffortNone {
		return providers.ReasoningEffortNone
	}
	return providers.ReasoningEffortLow
}

func applyExecutionInferenceAllowance(req *providers.ChatRequest, profile tools.ExecutionProfile, summaryOnly bool, outputTokensUsed int, configuredEffort providers.ReasoningEffort) {
	if req == nil {
		return
	}
	if profile == tools.ProfilePatrolInvestigation {
		if configuredEffort != "" && configuredEffort.Valid() && req.ReasoningEffort == "" {
			req.ReasoningEffort = configuredEffort
		}
		return
	}
	if profile != tools.ProfilePatrolDetection {
		return
	}

	allowance := patrolDetectionTurnOutputAllowance
	if summaryOnly {
		allowance = patrolDetectionSummaryAllowance
	}
	if remaining := patrolDetectionRunOutputAllowance - outputTokensUsed; remaining < allowance {
		allowance = remaining
	}
	if allowance < patrolDetectionMinimumAllowance {
		allowance = patrolDetectionMinimumAllowance
	}

	req.MaxTokens = allowance
	req.ReasoningEffort = effectivePatrolDetectionReasoningEffort(configuredEffort)
}

func applyPatrolOutputLimitRecoveryAllowance(req *providers.ChatRequest, outputTokensUsed int, configuredEffort providers.ReasoningEffort) {
	if req == nil {
		return
	}

	allowance := patrolDetectionRecoveryAllowance
	if remaining := patrolDetectionRunOutputAllowance - outputTokensUsed; remaining < allowance {
		allowance = remaining
	}
	if allowance < patrolDetectionMinimumAllowance {
		allowance = patrolDetectionMinimumAllowance
	}

	req.MaxTokens = allowance
	req.ReasoningEffort = effectivePatrolRecoveryReasoningEffort(configuredEffort)
}

// Abort aborts an ongoing session.
func (a *AgenticLoop) Abort(sessionID string) {
	a.mu.Lock()
	a.aborted[sessionID] = true
	a.mu.Unlock()
}

// SetAutonomousMode sets whether the loop is in autonomous mode (for investigations).
// When enabled, approval requests don't block waiting for user input.
func (a *AgenticLoop) SetAutonomousMode(enabled bool) {
	a.mu.Lock()
	a.autonomousMode = enabled
	a.mu.Unlock()
}

// SetExecutionProfile applies the core-owned execution profile for this
// loop. The profile owns non-interactive question handling, provider
// stream allowance, and the prompt's execution-mode description;
// it is deliberately separate from autonomous mode, which only affects
// approval waiting and grants no mutation authority.
func (a *AgenticLoop) SetExecutionProfile(profile tools.ExecutionProfile) {
	if !profile.Valid() {
		panic("unknown execution profile: profiles are a closed vocabulary and cannot default to interactive permissions")
	}
	a.mu.Lock()
	a.executionProfile = profile
	if profile == tools.ProfilePatrolDetection || profile == tools.ProfilePatrolInvestigation {
		a.streamIdleTimeout = patrolProviderStreamIdleTimeout
	} else {
		a.streamIdleTimeout = 0
	}
	a.mu.Unlock()
}

func (a *AgenticLoop) currentExecutionProfile() tools.ExecutionProfile {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.executionProfile
}

// SetPatrolReasoningEffort overrides the reasoning-effort hint sent on Patrol
// turns. Passing empty leaves the profile default ("low" for Patrol detection,
// provider default for Patrol investigations).
func (a *AgenticLoop) SetPatrolReasoningEffort(effort providers.ReasoningEffort) {
	if !effort.Valid() {
		return
	}
	a.mu.Lock()
	a.patrolReasoningEffort = effort
	a.mu.Unlock()
}

func (a *AgenticLoop) currentPatrolReasoningEffort() providers.ReasoningEffort {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.patrolReasoningEffort
}

// SetKnowledgeAccumulator sets the knowledge accumulator for fact extraction.
// This must be called before Execute to enable knowledge accumulation.
func (a *AgenticLoop) SetKnowledgeAccumulator(ka *KnowledgeAccumulator) {
	a.mu.Lock()
	a.knowledgeAccumulator = ka
	a.mu.Unlock()
}

// SetMaxTurns overrides the maximum number of agentic turns for this loop.
func (a *AgenticLoop) SetMaxTurns(n int) {
	a.mu.Lock()
	a.maxTurns = n
	a.mu.Unlock()
}

// SetPatrolFindingDecisionPrompt sets the one follow-up question a Watch run
// asks when it ends in prose without recording any finding decision. Patrol
// sets it for a run on a resource with an active alert, where a model that
// describes a fault and calls no tool would otherwise leave nothing behind.
// The question is asked at most once, in the same conversation, and the turn
// that answers it may use the finding-decision tools only.
func (a *AgenticLoop) SetPatrolFindingDecisionPrompt(prompt string) {
	a.mu.Lock()
	a.patrolFindingDecisionPrompt = strings.TrimSpace(prompt)
	a.mu.Unlock()
}

// SetInvestigationProposalPrompt sets the one follow-up question an
// investigation asks when it ends in prose without proposing an action or
// recording a conclusion. The question is asked at most once, in the same
// conversation, and the turn that answers it may use the proposal and
// conclusion tools only.
func (a *AgenticLoop) SetInvestigationProposalPrompt(prompt string) {
	a.mu.Lock()
	a.investigationProposalPrompt = strings.TrimSpace(prompt)
	a.mu.Unlock()
}

// SetMaxEvidenceCalls bounds model-selected evidence gathering for a Patrol
// investigation. The terminal patrol_propose_action call is not evidence and
// remains available after this budget is exhausted.
func (a *AgenticLoop) SetMaxEvidenceCalls(n int) {
	a.mu.Lock()
	a.maxEvidenceCalls = n
	a.mu.Unlock()
}

// SetProviderInfo sets the provider/model info for telemetry.
func (a *AgenticLoop) SetProviderInfo(provider, model string) {
	a.mu.Lock()
	a.providerName = provider
	a.modelName = model
	a.mu.Unlock()
}

// SetExecutionID binds a stable higher-level execution identifier to all
// provider calls made by this loop so Patrol traces one logical run across
// agentic turns.
func (a *AgenticLoop) SetExecutionID(executionID string) {
	a.mu.Lock()
	a.executionID = executionID
	a.mu.Unlock()
}

// TurnUsage captures token usage reported by a single completed provider response.
type TurnUsage struct {
	ResponseModel            string `json:"response_model,omitempty"`
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
}

// SetBudgetChecker sets a function called after each agentic turn to enforce
// token spending limits. If the checker returns an error, the loop stops.
func (a *AgenticLoop) SetBudgetChecker(fn func() error) {
	a.budgetChecker = fn
}

// SetTurnUsageRecorder registers a callback invoked once per completed provider
// response before the mid-run budget check executes.
func (a *AgenticLoop) SetTurnUsageRecorder(fn func(TurnUsage)) {
	a.turnUsageRecorder = fn
}

func (a *AgenticLoop) recordDoneUsage(data providers.DoneEvent) {
	a.recordTurnUsage(TurnUsage{
		ResponseModel:            strings.TrimSpace(data.Model),
		InputTokens:              data.InputTokens,
		OutputTokens:             data.OutputTokens,
		CacheCreationInputTokens: data.CacheCreationInputTokens,
		CacheReadInputTokens:     data.CacheReadInputTokens,
	})
}

func (a *AgenticLoop) recordTurnUsage(usage TurnUsage) {
	if model := strings.TrimSpace(usage.ResponseModel); model != "" {
		usage.ResponseModel = model
		a.lastResponseModel = model
	}
	a.totalInputTokens += usage.InputTokens
	a.totalCacheCreationTokens += usage.CacheCreationInputTokens
	a.totalCacheReadTokens += usage.CacheReadInputTokens
	a.totalOutputTokens += usage.OutputTokens
	if usage.InputTokens > 0 || usage.OutputTokens > 0 || usage.CacheCreationInputTokens > 0 || usage.CacheReadInputTokens > 0 {
		a.recordedTurns = append(a.recordedTurns, usage)
		if a.turnUsageRecorder != nil {
			a.turnUsageRecorder(usage)
		}
	}
}

// GetResponseModel returns the last response model reported by the provider, if any.
func (a *AgenticLoop) GetResponseModel() string {
	return a.lastResponseModel
}

// GetTurnUsages returns a copy of per-response token usage records observed by this loop.
func (a *AgenticLoop) GetTurnUsages() []TurnUsage {
	if len(a.recordedTurns) == 0 {
		return nil
	}
	out := make([]TurnUsage, len(a.recordedTurns))
	copy(out, a.recordedTurns)
	return out
}

// GetTotalInputTokens returns the accumulated input tokens across all turns.
func (a *AgenticLoop) GetTotalInputTokens() int {
	return a.totalInputTokens
}

// GetTotalOutputTokens returns the accumulated output tokens across all turns.
func (a *AgenticLoop) GetTotalOutputTokens() int {
	return a.totalOutputTokens
}

// GetTotalCacheCreationTokens returns the accumulated prompt-cache writes
// across all turns; disjoint from GetTotalInputTokens.
func (a *AgenticLoop) GetTotalCacheCreationTokens() int {
	return a.totalCacheCreationTokens
}

// GetTotalCacheReadTokens returns the accumulated prompt-cache reads across
// all turns; disjoint from GetTotalInputTokens.
func (a *AgenticLoop) GetTotalCacheReadTokens() int {
	return a.totalCacheReadTokens
}

// GetTotalToolCalls returns the accepted model-selected tool call count across all turns.
func (a *AgenticLoop) GetTotalToolCalls() int {
	return a.totalToolCalls
}

// GetTotalModelTurns returns completed provider responses for this loop.
func (a *AgenticLoop) GetTotalModelTurns() int {
	return a.totalModelTurns
}

// GetTotalEvidenceCalls returns attempted model-selected Patrol investigation
// evidence calls. Failed and policy-blocked calls consume this explicit limit.
// The count does not establish whether a conclusion is grounded.
func (a *AgenticLoop) GetTotalEvidenceCalls() int {
	return a.totalEvidenceCalls
}

// ResetTokenCounts resets the accumulated token counts (for reuse across executions).
func (a *AgenticLoop) ResetTokenCounts() {
	a.totalInputTokens = 0
	a.totalOutputTokens = 0
	a.totalCacheCreationTokens = 0
	a.totalCacheReadTokens = 0
	a.recordedTurns = nil
	a.totalToolCalls = 0
}

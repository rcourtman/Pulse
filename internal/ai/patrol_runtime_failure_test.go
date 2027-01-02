package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/providers"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/tools"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
)

func TestPatrolRuntimeFailureFromError_PopulatesImpactForAllCauses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		err  error
	}{
		{"tool_calling_unsupported", errors.New(`API error (404): No endpoints found that support the provided 'tool_choice' value`)},
		{"model_unavailable", errors.New(`model "qwen3.5:2b" is not available`)},
		{"provider_billing", errors.New(`API error (402): insufficient balance`)},
		{"provider_rate_limited", errors.New(`API error (429): rate limit exceeded`)},
		{"provider_auth", errors.New(`API error (401): unauthorized`)},
		{"provider_not_configured", errors.New(`provider not configured`)},
		{"provider_connection", errors.New(`failed to connect: i/o timeout`)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			failure := patrolRuntimeFailureFromError(tc.err)
			if failure.Impact != patrolRuntimeFailureImpact {
				t.Fatalf("expected shared runtime-failure impact, got %q", failure.Impact)
			}
			finding := newPatrolRuntimeFailureFinding(failure, time.Now())
			if finding.Impact != patrolRuntimeFailureImpact {
				t.Fatalf("expected finding impact to inherit from failure, got %q", finding.Impact)
			}
		})
	}
}

func TestPatrolRuntimeFailurePreservesProviderRefusal(t *testing.T) {
	t.Parallel()
	failure := patrolRuntimeFailureFromError(providers.ErrProviderRequestRefused)
	if failure.Cause != PatrolFailureCauseProviderRefusal || failure.Summary != "Provider refused this request" {
		t.Fatalf("refusal misclassified: %+v", failure)
	}
	connection := ClassifyProviderConnectionFailure(providers.ErrProviderRequestRefused)
	if connection.Cause != failure.Cause || connection.Recommendation != failure.Recommendation {
		t.Fatalf("connection diagnostic lost refusal: %+v", connection)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if interrupted := patrolRuntimeFailureFromErrorCtx(ctx, providers.ErrProviderRequestRefused); interrupted.Cause != PatrolFailureCauseInterrupted {
		t.Fatalf("operator cancellation lost precedence: %+v", interrupted)
	}
	if generic := patrolRuntimeFailureFromError(errors.New("connection refused")); generic.Cause != PatrolFailureCauseProviderConnection {
		t.Fatalf("socket failure was misclassified as refusal: %+v", generic)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesNoToolCapableEndpoint(t *testing.T) {
	t.Parallel()
	// OpenRouter surfaces this when account-level provider/data filters
	// exclude every tool-capable route for the selected model.
	err := errors.New(`agentic patrol failed: API error (404): {"error":{"message":"No endpoints found that support the provided 'tool_choice' value."}}`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Title != "Pulse Patrol: No tool-capable provider endpoint available" {
		t.Fatalf("unexpected title %q", failure.Title)
	}
	if failure.Summary != "No tool-capable provider endpoint available" {
		t.Fatalf("unexpected summary %q", failure.Summary)
	}
	if failure.Cause != PatrolFailureCauseNoToolCapableEndpoint {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
	if !strings.Contains(failure.Recommendation, "routing") && !strings.Contains(failure.Recommendation, "filters") {
		t.Fatalf("expected recommendation to mention routing/filters, got %q", failure.Recommendation)
	}
	if strings.Contains(failure.Evidence, "tool_choice") || strings.Contains(failure.Evidence, "No endpoints found") {
		t.Fatalf("evidence leaked raw provider detail: %q", failure.Evidence)
	}
	if !strings.Contains(failure.Evidence, "no tool-capable endpoint") {
		t.Fatalf("expected evidence to keep safe classified detail, got %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesToolChoiceValueRejected(t *testing.T) {
	t.Parallel()
	// Direct DeepSeek path: provider accepts tools but rejects the
	// tool_choice request shape. Keep this distinct from "model does not
	// support tools" so operators see the right remediation.
	err := errors.New(`agentic patrol failed: provider error: API error (400): deepseek-reasoner does not support this tool_choice`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Title != "Pulse Patrol: Provider rejected tool-choice request" {
		t.Fatalf("unexpected title %q", failure.Title)
	}
	if failure.Summary != "Provider rejected tool-choice request" {
		t.Fatalf("unexpected summary %q", failure.Summary)
	}
	if failure.Cause != PatrolFailureCauseToolChoiceRejected {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
	if !strings.Contains(failure.Recommendation, "automatic tool selection") {
		t.Fatalf("expected recommendation to mention automatic tool selection, got %q", failure.Recommendation)
	}
	if strings.Contains(failure.Evidence, "deepseek-reasoner") || strings.Contains(failure.Evidence, "API error (400)") {
		t.Fatalf("evidence leaked raw provider detail: %q", failure.Evidence)
	}
	if !strings.Contains(failure.Evidence, "rejected") {
		t.Fatalf("expected evidence to keep safe classified detail, got %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesMalformedToolHistory(t *testing.T) {
	t.Parallel()
	// Real failure mode that bit Patrol after the DeepSeek tool_choice fix
	// landed and Patrol started actually executing tool calls: the
	// patrol-main session was reused across runs, so when one run ended
	// after the model emitted tool_calls but before all results landed,
	// the next run inherited orphan tool_calls and the provider rejected
	// the conversation structure with this exact phrasing.
	err := errors.New(`agentic patrol failed: provider error: API error (400): An assistant message with 'tool_calls' must be followed by tool messages responding to each 'tool_call_id'. (insufficient tool messages following tool_calls message)`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Title != "Pulse Patrol: Malformed tool-call conversation history" {
		t.Fatalf("unexpected title %q", failure.Title)
	}
	if failure.Cause != PatrolFailureCauseMalformedToolHistory {
		t.Fatalf("unexpected cause %q (want %q)", failure.Cause, PatrolFailureCauseMalformedToolHistory)
	}
	if !strings.Contains(failure.Description, "tool_calls without matching tool result messages") {
		t.Fatalf("expected description to explain orphan tool_calls, got %q", failure.Description)
	}
	if !strings.Contains(failure.Recommendation, "stateless") {
		t.Fatalf("expected recommendation to mention statelessness, got %q", failure.Recommendation)
	}
	// Same redaction invariant as the rest of the classifier — never
	// leak the literal upstream parameter names into Evidence.
	if strings.Contains(failure.Evidence, "tool_call_id") {
		t.Fatalf("evidence leaked raw provider parameter name: %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesGenericToolUnsupported(t *testing.T) {
	t.Parallel()
	// Generic "tools are not supported" fallback for providers that say
	// the model truly cannot call tools (not a value-rejection or routing
	// problem).
	err := errors.New(`API error (400): tools are not supported by this model family`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Title != "Pulse Patrol: Selected model does not support Patrol tools" {
		t.Fatalf("unexpected title %q", failure.Title)
	}
	if failure.Cause != PatrolFailureCauseModelUnsupportedTools {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesUnavailableModel(t *testing.T) {
	t.Parallel()
	err := errors.New(`connected to Ollama but model "qwen3.5:2b" is not available; found: qwen3.5:4b`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Title != "Pulse Patrol: Selected model unavailable" {
		t.Fatalf("unexpected title %q", failure.Title)
	}
	if failure.Summary != "Selected model unavailable" {
		t.Fatalf("unexpected summary %q", failure.Summary)
	}
	if failure.Cause != PatrolFailureCauseModelUnavailable {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
	if !strings.Contains(failure.Recommendation, "models currently returned by the provider") {
		t.Fatalf("unexpected recommendation %q", failure.Recommendation)
	}
}

func TestPatrolRuntimeFailureFromError_ClassifiesInvalidProviderModel(t *testing.T) {
	t.Parallel()
	err := errors.New(`agentic patrol failed: API error (400): invalid model "deepseek-v4-flush7pro"`)

	failure := patrolRuntimeFailureFromError(err)

	if failure.Cause != PatrolFailureCauseModelUnavailable {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
	if strings.Contains(failure.Evidence, "deepseek-v4-flush7pro") {
		t.Fatalf("evidence leaked raw provider model detail: %q", failure.Evidence)
	}
	if !strings.Contains(failure.Evidence, "Selected provider model is not available") {
		t.Fatalf("expected safe model-unavailable evidence, got %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureOmitsRawProviderEvidence(t *testing.T) {
	t.Parallel()
	diagnostic := patrolRuntimeFailureFromError(errors.New(`API error (401): {"error":"raw upstream credential body"}`))

	if diagnostic.Summary != "Provider authentication issue" {
		t.Fatalf("unexpected summary %q", diagnostic.Summary)
	}
	if diagnostic.Cause != PatrolFailureCauseProviderAuth {
		t.Fatalf("unexpected cause %q", diagnostic.Cause)
	}
	if strings.Contains(diagnostic.Description, "raw upstream credential body") {
		t.Fatalf("description leaked raw provider detail: %q", diagnostic.Description)
	}
	if strings.Contains(diagnostic.Recommendation, "raw upstream credential body") {
		t.Fatalf("recommendation leaked raw provider detail: %q", diagnostic.Recommendation)
	}
}

func TestClassifyProviderConnectionFailureUsesNeutralProviderCopy(t *testing.T) {
	t.Parallel()
	diagnostic := ClassifyProviderConnectionFailure(errors.New(`Ollama returned status 500: raw upstream body`))

	if diagnostic.Summary != "Provider connection issue" {
		t.Fatalf("unexpected summary %q", diagnostic.Summary)
	}
	if diagnostic.Cause != PatrolFailureCauseProviderConnection {
		t.Fatalf("unexpected cause %q", diagnostic.Cause)
	}
	for _, field := range []string{diagnostic.Title, diagnostic.Description, diagnostic.Recommendation} {
		if strings.Contains(field, "Patrol") {
			t.Fatalf("provider diagnostic leaked Patrol copy: %q", field)
		}
	}
	if !strings.Contains(diagnostic.Description, "this provider") {
		t.Fatalf("expected provider-specific description, got %q", diagnostic.Description)
	}
}

func TestSubscriptionAgentSetupFailureUsesLocalServiceAccountRemediation(t *testing.T) {
	t.Parallel()
	err := &providers.SubscriptionAgentSetupError{
		Agent: providers.SubscriptionAgentClaude,
		Issue: providers.SubscriptionAgentExecutableMissing,
	}
	diagnostic := ClassifyProviderConnectionFailure(err)
	if diagnostic.Summary != "Local Claude CLI not ready" || diagnostic.Cause != PatrolFailureCauseProviderNotConfigured {
		t.Fatalf("connection diagnostic = %#v", diagnostic)
	}
	if !strings.Contains(diagnostic.Recommendation, "`pulse` account") || !strings.Contains(diagnostic.Recommendation, "`claude auth login`") {
		t.Fatalf("connection recommendation lacks service-account remediation: %q", diagnostic.Recommendation)
	}

	failure := patrolRuntimeFailureFromError(err)
	if failure.Summary != "Local Claude CLI not ready" || failure.Cause != PatrolFailureCauseProviderNotConfigured {
		t.Fatalf("Patrol failure = %#v", failure)
	}
	if strings.Contains(failure.Description, "/root") || strings.Contains(failure.Recommendation, "/root") {
		t.Fatalf("subscription setup copy encouraged sharing a privileged home: %#v", failure)
	}
}

func TestClassifyProviderConnectionFailureKeepsSafeModelUnavailableCopy(t *testing.T) {
	t.Parallel()
	diagnostic := ClassifyProviderConnectionFailure(errors.New(`connected to Ollama but model "qwen3.5:2b" is not available; found: qwen3.5:4b`))

	if diagnostic.Summary != "Selected model unavailable" {
		t.Fatalf("unexpected summary %q", diagnostic.Summary)
	}
	if diagnostic.Cause != PatrolFailureCauseModelUnavailable {
		t.Fatalf("unexpected cause %q", diagnostic.Cause)
	}
	for _, field := range []string{diagnostic.Description, diagnostic.Recommendation} {
		if strings.Contains(field, "Patrol") || strings.Contains(field, "qwen3.5") {
			t.Fatalf("provider diagnostic leaked scoped or raw detail: %q", field)
		}
	}
}

func TestPatrolRuntimeFailureFromErrorRedactsSecretLikeDetail(t *testing.T) {
	t.Parallel()
	failure := patrolRuntimeFailureFromError(errors.New(`request failed: Get "https://generativelanguage.googleapis.com/v1beta/models?key=AIzaSy-secret-token": Authorization: Bearer sk-live-secret {"api_key":"sk-json-secret"} https://user:pass@example.test/v1`))

	for _, secret := range []string{"AIzaSy-secret-token", "sk-live-secret", "sk-json-secret", "user:pass@"} {
		if strings.Contains(failure.Evidence, secret) {
			t.Fatalf("evidence leaked secret-shaped detail %q: %s", secret, failure.Evidence)
		}
	}
	if !strings.Contains(failure.Evidence, "[redacted]") {
		t.Fatalf("expected evidence to retain redacted context, got %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureFromErrorSummarizesReasoningContentProtocolDetail(t *testing.T) {
	t.Parallel()
	failure := patrolRuntimeFailureFromError(errors.New("API error (400): The `reasoning_content` in the thinking mode must be passed back to the API."))

	if strings.Contains(failure.Evidence, "reasoning_content") {
		t.Fatalf("evidence leaked raw provider protocol detail: %q", failure.Evidence)
	}
	if !strings.Contains(failure.Evidence, "Provider rejected Patrol reasoning state") {
		t.Fatalf("expected safe reasoning-state summary, got %q", failure.Evidence)
	}
}

func TestPatrolRuntimeFailureFromError_DefaultIsActionable(t *testing.T) {
	t.Parallel()
	failure := patrolRuntimeFailureFromError(errors.New("upstream returned unexpected eof"))

	if strings.Contains(strings.ToLower(failure.Title), "analysis failed") {
		t.Fatalf("default title should not collapse to analysis failed: %q", failure.Title)
	}
	if failure.Summary != "Provider analysis error" {
		t.Fatalf("unexpected summary %q", failure.Summary)
	}
	if failure.Cause != PatrolFailureCauseProviderConnection {
		t.Fatalf("unexpected cause %q", failure.Cause)
	}
}

func TestNewPatrolRuntimeFailureFindingUsesCanonicalRuntimeIdentity(t *testing.T) {
	t.Parallel()
	failure := patrolRuntimeFailureFromError(errors.New("rate limit exceeded"))
	finding := newPatrolRuntimeFailureFinding(failure, time.Unix(123, 0))

	if finding.Key != patrolRuntimeFindingKey {
		t.Fatalf("unexpected key %q", finding.Key)
	}
	if finding.ResourceID != patrolRuntimeResourceID {
		t.Fatalf("unexpected resource ID %q", finding.ResourceID)
	}
	if finding.Title != "Pulse Patrol: Provider rate limited" {
		t.Fatalf("unexpected title %q", finding.Title)
	}
	if finding.FailureCause != string(PatrolFailureCauseProviderRateLimited) {
		t.Fatalf("unexpected failure cause %q", finding.FailureCause)
	}
	if finding.LastSeenAt.Unix() != 123 {
		t.Fatalf("unexpected last seen %v", finding.LastSeenAt)
	}
}

func TestRunPatrolRecordsStructuredRuntimeFailure(t *testing.T) {
	t.Parallel()
	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "openrouter/free-model"}
	svc.provider = &mockProvider{}
	svc.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return nil, errors.New(`API error (404): {"error":{"message":"No endpoints found that support the provided 'tool_choice' value."}}`)
		},
	})

	ps := NewPatrolService(svc, &mockStateProvider{
		state: models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online", CPU: 95}},
		},
	})
	ps.SetConfig(PatrolConfig{
		Enabled:      true,
		Interval:     time.Hour,
		AnalyzeNodes: true,
	})

	ps.runPatrol(context.Background())

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected one patrol run, got %d", len(runs))
	}
	if runs[0].ErrorSummary != "No tool-capable provider endpoint available" {
		t.Fatalf("expected structured run error summary, got %q", runs[0].ErrorSummary)
	}
	if strings.Contains(runs[0].ErrorDetail, "tool_choice") || strings.Contains(runs[0].ErrorDetail, "No endpoints found") {
		t.Fatalf("run error detail leaked raw provider message: %q", runs[0].ErrorDetail)
	}
	if !strings.Contains(runs[0].ErrorDetail, "no tool-capable endpoint") {
		t.Fatalf("expected run error detail to preserve safe classified detail, got %q", runs[0].ErrorDetail)
	}

	finding := ps.findings.Get(generateFindingID(patrolRuntimeResourceID, "reliability", patrolRuntimeFindingKey))
	if finding == nil {
		t.Fatal("expected Patrol runtime finding")
	}
	if finding.Title != "Pulse Patrol: No tool-capable provider endpoint available" {
		t.Fatalf("unexpected runtime finding title %q", finding.Title)
	}
	if finding.FailureCause != string(PatrolFailureCauseNoToolCapableEndpoint) {
		t.Fatalf("unexpected runtime finding cause %q", finding.FailureCause)
	}
}

func TestPatrolRunRecordJSONNormalizesRuntimeFailureDetail(t *testing.T) {
	t.Parallel()
	run := PatrolRunRecord{
		ID:           "run-1",
		Status:       "error",
		ErrorSummary: "Selected model does not support Patrol tools",
		ErrorDetail:  `agentic patrol failed: provider error: API error (400): deepseek-reasoner does not support this tool_choice at https://openrouter.ai/settings/keys for user_test`,
	}

	body, err := json.Marshal(run)
	if err != nil {
		t.Fatalf("marshal run: %v", err)
	}
	text := string(body)
	for _, raw := range []string{"tool_choice", "openrouter.ai/settings/keys", "user_test", "deepseek-reasoner"} {
		if strings.Contains(text, raw) {
			t.Fatalf("marshaled run leaked raw provider detail %q: %s", raw, text)
		}
	}
	if !strings.Contains(text, "rejected") {
		t.Fatalf("expected safe classified detail in marshaled run, got %s", text)
	}
}

func TestRunScopedPatrolRecordsStructuredRuntimeFailure(t *testing.T) {
	t.Parallel()
	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "ollama:qwen3.5:2b"}
	svc.provider = &mockProvider{}
	svc.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			return nil, errors.New(`connected to Ollama but model "qwen3.5:2b" is not available; found: qwen3.5:4b`)
		},
	})

	ps := NewPatrolService(svc, &mockStateProvider{
		state: models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online", CPU: 95}},
		},
	})
	ps.SetConfig(PatrolConfig{
		Enabled:      true,
		Interval:     time.Hour,
		AnalyzeNodes: true,
	})
	ps.findings.Add(&Finding{
		ID:           "existing-node-finding",
		Severity:     FindingSeverityWarning,
		Category:     FindingCategoryPerformance,
		ResourceID:   "node-1",
		ResourceName: "pve-1",
		ResourceType: "node",
		Title:        "Existing node finding",
		DetectedAt:   time.Now(),
		LastSeenAt:   time.Now(),
	})

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"node-1"},
		Reason:      TriggerReasonManual,
		NoStream:    true,
	})

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected one scoped patrol run, got %d", len(runs))
	}
	if runs[0].ErrorSummary != "Selected model unavailable" {
		t.Fatalf("expected structured run error summary, got %q", runs[0].ErrorSummary)
	}

	finding := ps.findings.Get(generateFindingID(patrolRuntimeResourceID, "reliability", patrolRuntimeFindingKey))
	if finding == nil {
		t.Fatal("expected Patrol runtime finding")
	}
	if finding.Title != "Pulse Patrol: Selected model unavailable" {
		t.Fatalf("unexpected runtime finding title %q", finding.Title)
	}
}

func TestRunScopedPatrolPersistsPartialEvidenceOnProviderError(t *testing.T) {
	t.Parallel()
	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "mock:model"}
	svc.provider = &mockProvider{}

	executor := tools.NewPulseToolExecutor(tools.ExecutorConfig{})
	var findingID string
	svc.SetChatService(&mockChatService{
		executor: executor,
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			creator := executor.GetPatrolFindingCreator()
			if creator == nil {
				return nil, errors.New("patrol finding creator not set")
			}
			var err error
			findingID, _, err = creator.CreateFinding(tools.PatrolFindingInput{
				Key: "node-cpu-high", Severity: "warning", Category: "performance",
				ResourceID: "node-1", ResourceName: "pve-1", ResourceType: "node",
				Title: "Node CPU is saturated", Description: "Sustained high CPU was observed.",
				Evidence: "CPU usage is 95%.", Recommendation: "Inspect the highest CPU consumers.",
			})
			if err != nil {
				return nil, err
			}

			start, _ := json.Marshal(map[string]string{"id": "call-1", "name": "pulse_query", "input": `{"action":"get"}`})
			callback(ChatStreamEvent{Type: "tool_start", Data: start})
			end, _ := json.Marshal(map[string]any{
				"id": "call-1", "name": "pulse_query", "input": `{"action":"get"}`,
				"output": `{"cpu":0.95}`, "success": true,
			})
			callback(ChatStreamEvent{Type: "tool_end", Data: end})

			return &PatrolStreamResponse{
				Content:     "The node CPU fault was confirmed before interruption.",
				InputTokens: 321, OutputTokens: 45,
			}, errors.New("provider interrupted after partial output")
		},
	})

	ps := NewPatrolService(svc, &mockStateProvider{state: models.StateSnapshot{
		Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online", CPU: 0.95}},
	}})
	ps.SetConfig(PatrolConfig{Enabled: true, Interval: time.Hour, AnalyzeNodes: true})

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"node-1"}, Reason: TriggerReasonManual, NoStream: true,
	})

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected one scoped patrol run, got %d", len(runs))
	}
	run := runs[0]
	if run.Status != "error" || run.ErrorCount != 1 {
		t.Fatalf("partial run status = %q with %d errors", run.Status, run.ErrorCount)
	}
	if run.InputTokens != 321 || run.OutputTokens != 45 {
		t.Fatalf("partial run tokens = %d/%d", run.InputTokens, run.OutputTokens)
	}
	if run.ToolCallCount != 1 || len(run.ToolCalls) != 1 || run.ToolCalls[0].ToolName != "pulse_query" || !run.ToolCalls[0].Success {
		t.Fatalf("partial run tool evidence = count %d calls %+v", run.ToolCallCount, run.ToolCalls)
	}
	if !containsScopeID(run.FindingIDs, findingID) {
		t.Fatalf("partial run finding IDs %v do not contain accepted finding %q", run.FindingIDs, findingID)
	}
	if !strings.Contains(run.AIAnalysis, "confirmed before interruption") {
		t.Fatalf("partial run analysis = %q", run.AIAnalysis)
	}
}

func TestRunScopedPatrolResolvesPreviousRuntimeFailureOnSuccess(t *testing.T) {
	t.Parallel()
	svc := NewService(config.NewConfigPersistence(t.TempDir()), nil)
	svc.cfg = &config.AIConfig{Enabled: true, PatrolModel: "deepseek:deepseek-v4-flash", DeepSeekAPIKey: "sk-test"}
	svc.provider = &mockProvider{}
	var patrolStreamCalled bool
	svc.SetChatService(&mockChatService{
		executor: tools.NewPulseToolExecutor(tools.ExecutorConfig{}),
		executePatrolStreamFunc: func(ctx context.Context, req PatrolExecuteRequest, callback ChatStreamCallback) (*PatrolStreamResponse, error) {
			patrolStreamCalled = true
			return &PatrolStreamResponse{Content: "scoped patrol completed without provider errors"}, nil
		},
	})

	ps := NewPatrolService(svc, &mockStateProvider{
		state: models.StateSnapshot{
			Nodes: []models.Node{{ID: "node-1", Name: "pve-1", Status: "online", CPU: 0.95}},
		},
	})
	ps.SetConfig(PatrolConfig{
		Enabled:      true,
		Interval:     time.Hour,
		AnalyzeNodes: true,
	})
	runtimeFinding := newPatrolRuntimeFailureFinding(patrolRuntimeFailureFromError(errors.New("provider connection failed")), time.Now().Add(-time.Hour))
	ps.recordFinding(runtimeFinding)

	ps.runScopedPatrol(context.Background(), PatrolScope{
		ResourceIDs: []string{"node-1"},
		Reason:      TriggerReasonManual,
		NoStream:    true,
	})

	if !patrolStreamCalled {
		t.Fatal("expected scoped patrol success to exercise the provider-backed patrol stream")
	}

	finding := ps.findings.Get(runtimeFinding.ID)
	if finding == nil {
		t.Fatal("expected runtime finding to remain available as resolved history")
	}
	if !finding.IsResolved() {
		t.Fatalf("expected successful scoped patrol to auto-resolve runtime finding, got resolved_at=%v", finding.ResolvedAt)
	}

	runs := ps.runHistoryStore.GetRecent(1)
	if len(runs) != 1 {
		t.Fatalf("expected one scoped patrol run, got %d", len(runs))
	}
	if runs[0].ErrorCount != 0 {
		t.Fatalf("expected successful scoped run without runtime errors, got %d", runs[0].ErrorCount)
	}
	if runs[0].ResolvedFindings != 1 {
		t.Fatalf("expected scoped run to record resolved runtime finding, got %d", runs[0].ResolvedFindings)
	}
}

func TestPatrolRuntimeFailureFromError_ExplainsOutputLimit(t *testing.T) {
	t.Parallel()
	// "max_tokens" must not read as a billing problem.
	for _, stop := range []string{"length", "max_tokens"} {
		failure := patrolRuntimeFailureFromError(fmt.Errorf("agentic patrol failed: Patrol model exhausted its output budget twice before completing a finding decision (last stop reason %q)", stop))
		if failure.Cause != PatrolFailureCauseOutputLimitReached {
			t.Fatalf("%s: cause = %q", stop, failure.Cause)
		}
		if !strings.Contains(failure.Recommendation, "How much the model thinks") {
			t.Fatalf("%s: recommendation = %q", stop, failure.Recommendation)
		}
		if !strings.Contains(failure.Detail, stop) || strings.Contains(failure.Detail, "credits") {
			t.Fatalf("%s: detail = %q", stop, failure.Detail)
		}
	}
}

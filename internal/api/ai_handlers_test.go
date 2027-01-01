package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/agentcapabilities"
	"github.com/rcourtman/pulse-go-rewrite/internal/agentexec"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/approval"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
	"github.com/rcourtman/pulse-go-rewrite/pkg/aicontracts"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mockAlertAnalyzerForTest satisfies aicontracts.AlertAnalyzer for test assertions.
type mockAlertAnalyzerForTest struct{ enabled bool }

func (m *mockAlertAnalyzerForTest) OnAlertFired(aicontracts.AlertPayload) {}
func (m *mockAlertAnalyzerForTest) SetEnabled(e bool)                     { m.enabled = e }
func (m *mockAlertAnalyzerForTest) IsEnabled() bool                       { return m.enabled }
func (m *mockAlertAnalyzerForTest) Start()                                {}
func (m *mockAlertAnalyzerForTest) Stop()                                 {}

func newTestAISettingsHandler(cfg *config.Config, persistence *config.ConfigPersistence, agentServer *agentexec.Server) *AISettingsHandler {
	handler := NewAISettingsHandler(nil, nil, agentServer)
	handler.defaultConfig = cfg
	handler.defaultPersistence = persistence
	if persistence != nil {
		handler.defaultAIService = ai.NewService(persistence, agentServer)
		_ = handler.defaultAIService.LoadConfig()
	}
	return handler
}

func saveEnabledTestAIConfig(t *testing.T, persistence *config.ConfigPersistence) {
	t.Helper()

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
}

func TestOrchestratorChatAdapterCarriesTypedInvestigationScope(t *testing.T) {
	source, err := os.ReadFile("ai_handlers.go")
	require.NoError(t, err)
	text := string(source)
	require.Contains(t, text, "ResourceType:     req.ResourceType")
	require.NotContains(t, text, "ResourceType:     req.Prompt")
}

func TestAISettingsHandler_AnthropicOAuthSetupFailsClosed(t *testing.T) {
	handler := &AISettingsHandler{}

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		call   func(http.ResponseWriter, *http.Request)
	}{
		{
			name:   "start",
			method: http.MethodGet,
			path:   "/api/ai/oauth/start",
			call:   handler.HandleOAuthStart,
		},
		{
			name:   "exchange",
			method: http.MethodPost,
			path:   "/api/ai/oauth/exchange",
			body:   `{"code":"code","state":"state"}`,
			call:   handler.HandleOAuthExchange,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newLoopbackRequest(tt.method, tt.path, strings.NewReader(tt.body))
			rec := httptest.NewRecorder()

			tt.call(rec, req)

			require.Equal(t, http.StatusNotImplemented, rec.Code, rec.Body.String())
			var resp struct {
				Success bool   `json:"success"`
				Error   string `json:"error"`
				Message string `json:"message"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
			require.False(t, resp.Success)
			require.Equal(t, "unsupported_anthropic_oauth", resp.Error)
			require.Contains(t, resp.Message, "Configure an Anthropic API key")
		})
	}
}

func TestAISettingsHandler_PatrolFindingLifecycleUsesAgentStableUnavailableEnvelope(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	handler := newTestAISettingsHandler(cfg, nil, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/acknowledge", strings.NewReader(`{"finding_id":"finding-1"}`))
	rec := httptest.NewRecorder()
	handler.HandleAcknowledgeFinding(rec, req)

	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	var resp agentStableErrorEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, agentcapabilities.AgentErrCodePatrolUnavailable, resp.Error)
	require.Equal(t, "Pulse Patrol service not available", resp.Message)
}

func TestAISettingsHandler_ResolveFindingPersistsResolutionNote(t *testing.T) {
	handler, patrol, unifiedStore, _ := setupAIHandlerWithPatrol(t)
	detectedAt := time.Now().Add(-2 * time.Hour)
	addPatrolFinding(t, patrol, "finding-resolve-note", detectedAt)
	addUnifiedFinding(unifiedStore, "finding-resolve-note", detectedAt)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/resolve", strings.NewReader(`{"finding_id":"finding-resolve-note","resolution_note":" fixed after restarting the worker "}`))
	req = req.WithContext(chat.WithHostCommandAuthority(req.Context(), true))
	rec := httptest.NewRecorder()

	handler.HandleResolveFinding(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	patrolFinding := patrol.GetFindings().Get("finding-resolve-note")
	require.NotNil(t, patrolFinding)
	require.NotNil(t, patrolFinding.ResolvedAt)
	require.Equal(t, "fixed after restarting the worker", patrolFinding.UserNote)
}

func TestAISettingsHandler_PatrolAutonomyMonitorOnlyAllowsMonitor(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)
	policyMutationCalls := 0
	handler.SetPolicyMutationCoordinator(func(write func() error) error {
		policyMutationCalls++
		return write()
	})

	body := `{"autonomy_level":"monitor","full_mode_unlocked":true,"investigation_budget":2,"investigation_timeout_sec":30}`
	req := newLoopbackRequest(http.MethodPut, "/api/ai/patrol/autonomy", strings.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdatePatrolAutonomyMonitorOnly(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp struct {
		Success  bool                   `json:"success"`
		Settings PatrolAutonomyResponse `json:"settings"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, config.PatrolAutonomyMonitor, resp.Settings.AutonomyLevel)
	require.False(t, resp.Settings.FullModeUnlocked)
	require.Equal(t, 5, resp.Settings.InvestigationBudget)
	require.Equal(t, 60, resp.Settings.InvestigationTimeoutSec)
	require.NotContains(t, rec.Body.String(), "max_turns", "wire-compatible investigation_budget must not expose the derived model-turn ceiling")

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, config.PatrolAutonomyMonitor, saved.PatrolAutonomyLevel)
	require.False(t, saved.PatrolFullModeUnlocked)
	require.Equal(t, 5, saved.PatrolInvestigationBudget)
	require.Equal(t, 60, saved.PatrolInvestigationTimeoutSec)
	require.Equal(t, 1, policyMutationCalls)

	premiumBody := `{"autonomy_level":"approval","investigation_budget":10,"investigation_timeout_sec":120}`
	premiumReq := newLoopbackRequest(http.MethodPut, "/api/ai/patrol/autonomy", strings.NewReader(premiumBody))
	premiumRec := httptest.NewRecorder()
	handler.HandleUpdatePatrolAutonomyMonitorOnly(premiumRec, premiumReq)

	require.Equal(t, http.StatusPaymentRequired, premiumRec.Code, premiumRec.Body.String())
	require.Contains(t, premiumRec.Body.String(), "limited to Monitor")
}

func TestMutatePatrolAutopilotConfigReconcilesBacklogOnlyWhenLeavingMonitor(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.PatrolAutonomyLevel = config.PatrolAutonomyMonitor
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))

	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
	service := handler.GetAIService(context.Background())
	require.NotNil(t, service)
	service.SetStateProvider(&stubStateProvider{})
	patrol := service.GetPatrolService()
	require.NotNil(t, patrol)
	patrol.GetFindings().Add(&ai.Finding{
		ID: "backlog-warning", Severity: ai.FindingSeverityWarning,
		ResourceID: "vm-100", DetectedAt: time.Now().Add(-time.Hour),
	})
	orchestrator := &stubInvestigationOrchestrator{investigateCh: make(chan string, 2)}
	patrol.SetInvestigationOrchestrator(orchestrator)

	setApproval := func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		changed := cfg.PatrolAutonomyLevel != config.PatrolAutonomyApproval
		cfg.PatrolAutonomyLevel = config.PatrolAutonomyApproval
		return changed, nil
	}
	require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), setApproval))
	select {
	case findingID := <-orchestrator.investigateCh:
		require.Equal(t, "backlog-warning", findingID)
	case <-time.After(time.Second):
		t.Fatal("leaving Watch Only did not reconcile the actionable finding backlog")
	}

	require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), setApproval))
	select {
	case findingID := <-orchestrator.investigateCh:
		t.Fatalf("no-op paid-mode save retriggered finding %q", findingID)
	case <-time.After(50 * time.Millisecond):
	}

	setMonitor := func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		changed := cfg.PatrolAutonomyLevel != config.PatrolAutonomyMonitor
		cfg.PatrolAutonomyLevel = config.PatrolAutonomyMonitor
		return changed, nil
	}
	require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), setMonitor))
	select {
	case findingID := <-orchestrator.investigateCh:
		t.Fatalf("demotion to Watch Only retriggered finding %q", findingID)
	case <-time.After(50 * time.Millisecond):
	}

	updateBudget := func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		cfg.PatrolInvestigationBudget++
		return true, nil
	}
	require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), updateBudget))
	select {
	case findingID := <-orchestrator.investigateCh:
		t.Fatalf("Watch Only control update retriggered finding %q", findingID)
	case <-time.After(50 * time.Millisecond):
	}
}

// readHookBody runs a hook the first time the handler reads the request body,
// which is the moment a client that withholds its body would release it.
type readHookBody struct {
	hook func()
	body *strings.Reader
}

func (b *readHookBody) Read(p []byte) (int, error) {
	if b.hook != nil {
		hook := b.hook
		b.hook = nil
		hook()
	}
	return b.body.Read(p)
}

func TestAISettingsHandler_UpdateSettingsCannotRestorePatrolAutonomyChangedWhileBodyWasHeld(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.PatrolAutonomyLevel = config.PatrolAutonomyApproval
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)

	setMonitor := func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		cfg.PatrolAutonomyLevel = config.PatrolAutonomyMonitor
		return true, nil
	}
	body := &readHookBody{
		hook: func() { require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), setMonitor)) },
		body: strings.NewReader(`{"request_timeout_seconds":120}`),
	}
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", body)
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	persisted, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, 120, persisted.RequestTimeoutSeconds)
	require.Equal(t, config.PatrolAutonomyMonitor, persisted.PatrolAutonomyLevel, "a settings save must not write back the mode it loaded")
	require.Equal(t, config.PatrolAutonomyMonitor, handler.GetAIService(context.Background()).GetConfig().PatrolAutonomyLevel)
}

func TestSaveAISettingsConfigKeepsStoredPatrolAuthority(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.PatrolAutonomyLevel = config.PatrolAutonomyApproval
	aiCfg.PatrolInvestigationBudget = 10
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
	policyMutationCalls := 0
	handler.SetPolicyMutationCoordinator(func(write func() error) error {
		policyMutationCalls++
		return write()
	})

	// A settings writer loads its copy, then the mode changes before it saves.
	stale, err := handler.loadAIConfig(context.Background())
	require.NoError(t, err)
	loaded := *stale
	require.NoError(t, handler.mutatePatrolAutopilotConfig(context.Background(), func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
		cfg.PatrolAutonomyLevel = config.PatrolAutonomyMonitor
		cfg.PatrolInvestigationBudget = 20
		return true, nil
	}))
	stale.RequestTimeoutSeconds = 120
	require.NoError(t, handler.saveAISettingsConfig(context.Background(), loaded, stale))

	require.Equal(t, 2, policyMutationCalls, "the settings save must serialize with autonomy mutations")
	persisted, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, 120, persisted.RequestTimeoutSeconds)
	require.Equal(t, config.PatrolAutonomyMonitor, persisted.PatrolAutonomyLevel)
	require.Equal(t, 20, persisted.PatrolInvestigationBudget)
}

func TestAISettingsProvidersProjectionCarriesSuggestedModelWireShape(t *testing.T) {
	payload, err := json.Marshal(aiProviderDefinitionResponses(nil))
	require.NoError(t, err)

	var decoded []map[string]any
	require.NoError(t, json.Unmarshal(payload, &decoded))

	var ollama map[string]any
	for _, entry := range decoded {
		if entry["id"] == config.AIProviderOllama {
			ollama = entry
			continue
		}
		// omitempty: providers without a blessing must not emit the keys.
		require.NotContains(t, entry, "suggested_model")
		require.NotContains(t, entry, "suggested_model_note")
		require.NotContains(t, entry, "suggested_model_equivalents")
	}
	require.NotNil(t, ollama)
	require.Equal(t, config.OllamaSuggestedPatrolModel, ollama["suggested_model"])
	require.NotEmpty(t, ollama["suggested_model_note"])
	require.NotEmpty(t, ollama["suggested_model_equivalents"])
}

func TestAISettingsProvidersProjectionCarriesLocalSubscriptionAgentContract(t *testing.T) {
	settings := config.NewDefaultAIConfig()
	settings.CodexSubscriptionEnabled = true

	definitions := aiProviderDefinitionResponses(settings)
	byID := make(map[string]AIProviderDefinitionResponse, len(definitions))
	for _, definition := range definitions {
		byID[definition.ID] = definition
	}

	codex := byID[config.AIProviderCodexSubscription]
	require.Equal(t, string(config.AIProviderProtocolSubscriptionAgent), codex.Protocol)
	require.True(t, codex.Configured)
	require.False(t, codex.RequiresAPIKey)
	require.Empty(t, codex.APIKeyField)
	require.Empty(t, codex.EnvVars)

	claude := byID[config.AIProviderClaudeSubscription]
	require.Equal(t, string(config.AIProviderProtocolSubscriptionAgent), claude.Protocol)
	require.False(t, claude.Configured)
	require.False(t, claude.RequiresAPIKey)
	require.Empty(t, claude.APIKeyField)
	require.Empty(t, claude.EnvVars)

	enabled := true
	request := AISettingsUpdateRequest{CodexSubscriptionEnabled: &enabled}
	require.True(t, shouldRestartAIChat(request))
	require.True(t, aiSettingsUpdateTouchesPatrolReadiness(request))
}

func TestAISettingsHandler_PatrolReadinessFlagsReasoningOnlyModel(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.PatrolModel = "ollama:deepseek-r1:7b-llama-distill-q4_K_M"
	aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))

	handler := newTestAISettingsHandler(cfg, persistence, nil)
	readiness := handler.buildPatrolReadiness(context.Background(), handler.GetAIService(context.Background()), true)

	require.Equal(t, patrolReadinessNotReady, readiness.Status)
	require.False(t, readiness.Ready)
	require.Equal(t, "ollama", readiness.Provider)
	require.Equal(t, "ollama:deepseek-r1:7b-llama-distill-q4_K_M", readiness.Model)
	require.Contains(t, readiness.Summary, "reasoning-only model family")

	var toolCheck *PatrolReadinessCheck
	for i := range readiness.Checks {
		if readiness.Checks[i].ID == "tools" {
			toolCheck = &readiness.Checks[i]
			break
		}
	}
	require.NotNil(t, toolCheck)
	require.Equal(t, patrolReadinessNotReady, toolCheck.Status)
}

func TestAISettingsHandler_UpdateSettingsPersistsNotReadyPatrolModelWithReadiness(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	model := "ollama:deepseek-r1:7b-llama-distill-q4_K_M"
	body, err := json.Marshal(AISettingsUpdateRequest{
		Enabled:       ptr(true),
		Model:         ptr(model),
		PatrolModel:   ptr(model),
		OllamaBaseURL: ptr("http://127.0.0.1:11434"),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var payload AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	require.True(t, payload.Enabled)
	require.NotNil(t, payload.PatrolReadiness)
	require.Equal(t, patrolReadinessNotReady, payload.PatrolReadiness.Status)
	require.Equal(t, string(ai.PatrolFailureCauseModelUnsupportedTools), payload.PatrolReadiness.Cause)
	require.Contains(t, payload.PatrolReadiness.Summary, "reasoning-only model family")
	require.Equal(t, "ollama", payload.PatrolReadiness.Provider)
	require.Equal(t, model, payload.PatrolReadiness.Model)

	persisted, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.True(t, persisted.Enabled)
	require.Equal(t, model, persisted.PatrolModel)
}

func TestAISettingsHandler_PatrolConfigReadinessUsesControlLabel(t *testing.T) {
	readiness := patrolReadinessResponseFromConfigReadiness(ai.PatrolConfigReadiness{
		Status:   ai.PatrolReadinessWarning,
		Ready:    true,
		Cause:    ai.PatrolFailureCauseModelToolSupportUnverified,
		Summary:  "Ollama connectivity alone does not prove tool support.",
		Provider: "ollama",
		Model:    "ollama:llama3",
	})

	require.Equal(t, patrolReadinessWarning, readiness.Status)
	require.True(t, readiness.Ready)
	check := requirePatrolReadinessCheck(t, readiness, "configuration")
	require.Equal(t, "Patrol control", check.Label)
	require.NotContains(t, check.Label, "configuration")
}

func TestAISettingsHandler_UpdateSettingsDoesNotLockUnrelatedSavesBehindExistingPatrolReadiness(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	model := "ollama:deepseek-r1:7b-llama-distill-q4_K_M"
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = model
	aiCfg.PatrolModel = model
	aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		RequestTimeoutSeconds: ptr(120),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	persisted, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, 120, persisted.RequestTimeoutSeconds)
	require.Equal(t, model, persisted.PatrolModel)
}

func TestAISettingsHandler_UpdateSettingsRefreshesAssistantToolVisibilityForControlChanges(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	controlRefreshes := 0
	handler.SetOnControlSettingsChange(func() {
		controlRefreshes++
	})

	unrelatedBody, err := json.Marshal(AISettingsUpdateRequest{
		RequestTimeoutSeconds: ptr(90),
	})
	require.NoError(t, err)
	unrelatedReq := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(unrelatedBody))
	unrelatedRec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(unrelatedRec, unrelatedReq)

	require.Equal(t, http.StatusOK, unrelatedRec.Code, unrelatedRec.Body.String())
	require.Equal(t, 0, controlRefreshes, "non-control settings must not refresh Assistant tool visibility")

	controlBody, err := json.Marshal(AISettingsUpdateRequest{
		ControlLevel: ptr(config.ControlLevelControlled),
	})
	require.NoError(t, err)
	controlReq := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(controlBody))
	controlRec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(controlRec, controlReq)

	require.Equal(t, http.StatusOK, controlRec.Code, controlRec.Body.String())
	require.Equal(t, 1, controlRefreshes, "control level changes must refresh Assistant tool visibility")

	// The retired Protected guests field is tolerated from older clients and
	// scripts, but it is not a setting any more: it changes nothing and does not
	// refresh Assistant tool visibility.
	staleReq := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", strings.NewReader(`{"protected_guests":["vm-101"]}`))
	staleRec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(staleRec, staleReq)

	require.Equal(t, http.StatusOK, staleRec.Code, staleRec.Body.String())
	require.Equal(t, 1, controlRefreshes, "the retired protected_guests field must not refresh Assistant tool visibility")
	require.NotContains(t, staleRec.Body.String(), "protected_guests")

	persisted, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, config.ControlLevelControlled, persisted.GetControlLevel())
}

func TestAISettingsHandler_PatrolReadinessBranches(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		patrolAvailable bool
		configure       func(*config.AIConfig)
		wantStatus      string
		wantReady       bool
		wantCheckID     string
		wantCheck       string
		wantSummary     string
	}{
		{
			name:            "disabled assistant blocks patrol",
			patrolAvailable: true,
			wantStatus:      patrolReadinessNotReady,
			wantReady:       false,
			wantCheckID:     "enabled",
			wantCheck:       patrolReadinessNotReady,
			wantSummary:     "turned off",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = false
				aiCfg.Model = "ollama:llama3"
				aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
			},
		},
		{
			name:            "provider configured without model blocks patrol",
			patrolAvailable: true,
			wantStatus:      patrolReadinessNotReady,
			wantReady:       false,
			wantCheckID:     "model",
			wantCheck:       patrolReadinessNotReady,
			wantSummary:     "No concrete Patrol model",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
			},
		},
		{
			name:            "selected model provider must be configured",
			patrolAvailable: true,
			wantStatus:      patrolReadinessNotReady,
			wantReady:       false,
			wantCheckID:     "model",
			wantCheck:       patrolReadinessNotReady,
			wantSummary:     "provider is not configured",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "anthropic:claude-3-5-sonnet-latest"
				aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
			},
		},
		{
			name:            "ollama tool support is a warning",
			patrolAvailable: true,
			wantStatus:      patrolReadinessWarning,
			wantReady:       true,
			wantCheckID:     "tools",
			wantCheck:       patrolReadinessWarning,
			wantSummary:     "Ollama connectivity alone does not prove tool support",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "ollama:llama3"
				aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
			},
		},
		{
			name:            "anthropic model is ready",
			patrolAvailable: true,
			wantStatus:      patrolReadinessReady,
			wantReady:       true,
			wantCheckID:     "tools",
			wantCheck:       patrolReadinessReady,
			wantSummary:     "ready to run",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "anthropic:claude-3-5-sonnet-latest"
				aiCfg.AnthropicAPIKey = "test-key"
			},
		},
		{
			name:            "deepseek v4 flash is ready",
			patrolAvailable: true,
			wantStatus:      patrolReadinessReady,
			wantReady:       true,
			wantCheckID:     "tools",
			wantCheck:       patrolReadinessReady,
			wantSummary:     "ready to run",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "deepseek:deepseek-v4-flash"
				aiCfg.DeepSeekAPIKey = "test-key"
			},
		},
		{
			name:            "deepseek legacy aliases warn instead of silently ready",
			patrolAvailable: true,
			wantStatus:      patrolReadinessWarning,
			wantReady:       true,
			wantCheckID:     "tools",
			wantCheck:       patrolReadinessWarning,
			wantSummary:     "legacy alias currently routes to V4 Flash",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "deepseek:deepseek-chat"
				aiCfg.DeepSeekAPIKey = "test-key"
			},
		},
		{
			name:            "deepseek typo blocks before Patrol runtime",
			patrolAvailable: true,
			wantStatus:      patrolReadinessNotReady,
			wantReady:       false,
			wantCheckID:     "tools",
			wantCheck:       patrolReadinessNotReady,
			wantSummary:     "current official DeepSeek API catalog",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "deepseek:deepseek-v4-flush7pro"
				aiCfg.DeepSeekAPIKey = "test-key"
			},
		},
		{
			name:            "missing patrol service blocks before settings checks",
			patrolAvailable: false,
			wantStatus:      patrolReadinessNotReady,
			wantReady:       false,
			wantCheckID:     "service",
			wantCheck:       patrolReadinessNotReady,
			wantSummary:     "Pulse Patrol service is not available",
			configure: func(aiCfg *config.AIConfig) {
				aiCfg.Enabled = true
				aiCfg.Model = "anthropic:claude-3-5-sonnet-latest"
				aiCfg.AnthropicAPIKey = "test-key"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmp := t.TempDir()
			cfg := &config.Config{DataPath: tmp}
			persistence := config.NewConfigPersistence(tmp)
			aiCfg := config.NewDefaultAIConfig()
			if tt.configure != nil {
				tt.configure(aiCfg)
			}
			require.NoError(t, persistence.SaveAIConfig(*aiCfg))

			handler := newTestAISettingsHandler(cfg, persistence, nil)
			readiness := handler.buildPatrolReadiness(context.Background(), handler.GetAIService(context.Background()), tt.patrolAvailable)

			require.Equal(t, tt.wantStatus, readiness.Status)
			require.Equal(t, tt.wantReady, readiness.Ready)
			require.Contains(t, readiness.Summary, tt.wantSummary)
			check := requirePatrolReadinessCheck(t, readiness, tt.wantCheckID)
			require.Equal(t, tt.wantCheck, check.Status)
		})
	}
}

func TestAISettingsHandler_PatrolReadinessMissingAssistantServiceUsesNativeSurfaceIdentity(t *testing.T) {
	t.Parallel()

	handler := &AISettingsHandler{}
	readiness := handler.buildPatrolReadiness(context.Background(), nil, true)

	require.Equal(t, patrolReadinessNotReady, readiness.Status)
	require.False(t, readiness.Ready)
	require.Equal(t, "Pulse Assistant runtime service is not available.", readiness.Summary)
	require.NotContains(t, readiness.Summary, "Pulse AI")

	check := requirePatrolReadinessCheck(t, readiness, "service")
	require.Equal(t, "Assistant runtime service", check.Label)
	require.Equal(t, "Pulse Assistant runtime service is not available.", check.Message)
	require.NotContains(t, check.Message, "Pulse AI")
}

func TestAISettingsHandler_PatrolReadinessNotReadyTakesPrecedenceOverWarnings(t *testing.T) {
	readiness := summarizePatrolReadiness("ollama", "ollama:llama3", []PatrolReadinessCheck{
		{ID: "tools", Status: patrolReadinessWarning, Message: "warning message"},
		{ID: "model", Status: patrolReadinessNotReady, Message: "not ready message"},
	})

	require.Equal(t, patrolReadinessNotReady, readiness.Status)
	require.False(t, readiness.Ready)
	require.Equal(t, "not ready message", readiness.Summary)
}

func requirePatrolReadinessCheck(t *testing.T, readiness PatrolReadinessResponse, id string) PatrolReadinessCheck {
	t.Helper()
	for _, check := range readiness.Checks {
		if check.ID == id {
			return check
		}
	}
	t.Fatalf("readiness check %q not found in %+v", id, readiness.Checks)
	return PatrolReadinessCheck{}
}

func TestAISettingsHandler_GetAndUpdateSettings_RoundTrip(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// GET should return defaults if no config has been saved yet.
	{
		req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
		rec := httptest.NewRecorder()
		handler.HandleGetAISettings(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body=%s", rec.Code, rec.Body.String())
		}

		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if resp.Enabled {
			t.Fatalf("expected default Enabled=false, got %+v", resp)
		}
		responseBody := rec.Body.String()
		if !strings.Contains(responseBody, `"available_models":[]`) ||
			!strings.Contains(responseBody, `"configured_providers":[]`) {
			t.Fatalf("expected AI settings response collections in JSON body, got %s", responseBody)
		}
	}

	// Update settings to enable AI via Ollama.
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			Enabled:         ptr(true),
			Model:           ptr("ollama:llama3"),
			OllamaBaseURL:   ptr("http://localhost:11434"),
			OllamaUsername:  ptr("unai"),
			OllamaPassword:  ptr("secret"),
			OllamaKeepAlive: ptr("24h"),
			ZaiBaseURL:      ptr("https://api.z.ai/api/coding/paas/v4"),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("PUT status = %d, body=%s", rec.Code, rec.Body.String())
		}

		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !resp.Enabled || !resp.OllamaConfigured {
			t.Fatalf("expected enabled + ollama configured, got %+v", resp)
		}
		if resp.OllamaBaseURL != "http://localhost:11434" {
			t.Fatalf("unexpected ollama base url: %+v", resp)
		}
		if resp.ZaiBaseURL != "https://api.z.ai/api/coding/paas/v4" {
			t.Fatalf("unexpected zai base url: %+v", resp)
		}
		if resp.OllamaUsername != "unai" || !resp.OllamaPasswordSet {
			t.Fatalf("expected ollama auth state in response, got %+v", resp)
		}
		if resp.OllamaKeepAlive != "24h" {
			t.Fatalf("expected ollama keep alive in response, got %+v", resp)
		}
		responseBody := rec.Body.String()
		if !strings.Contains(responseBody, `"available_models":[]`) ||
			!strings.Contains(responseBody, `"configured_providers":[`) {
			t.Fatalf("expected AI settings response collections in JSON body, got %s", responseBody)
		}
	}

	// GET again should reflect persisted updates.
	{
		req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
		rec := httptest.NewRecorder()
		handler.HandleGetAISettings(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("GET status = %d, body=%s", rec.Code, rec.Body.String())
		}

		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if !resp.Enabled || !resp.OllamaConfigured {
			t.Fatalf("expected enabled + ollama configured, got %+v", resp)
		}
		if resp.OllamaUsername != "unai" || !resp.OllamaPasswordSet {
			t.Fatalf("expected persisted ollama auth state, got %+v", resp)
		}
		if resp.OllamaKeepAlive != "24h" {
			t.Fatalf("expected persisted ollama keep alive, got %+v", resp)
		}
		responseBody := rec.Body.String()
		if !strings.Contains(responseBody, `"available_models":[]`) ||
			!strings.Contains(responseBody, `"configured_providers":[`) {
			t.Fatalf("expected AI settings response collections in JSON body, got %s", responseBody)
		}
	}
}

func TestAISettingsHandler_GetSettingsClampsPaidControlsToEntitlements(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = "http://127.0.0.1:11434"
	aiCfg.ControlLevel = config.ControlLevelAutonomous
	aiCfg.PatrolAutoFix = true
	aiCfg.AlertTriggeredAnalysis = true
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))

	handler := newTestAISettingsHandler(cfg, persistence, nil)
	handler.defaultAIService.SetLicenseChecker(stubLicenseChecker{allow: false})

	req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, config.ControlLevelControlled, resp.ControlLevel)
	require.False(t, resp.PatrolAutoFix)
	require.False(t, resp.AlertTriggeredAnalysis)
}

func TestAISettingsHandler_UpdateSettings_OllamaKeepAlive(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		Enabled:         ptr(true),
		Model:           ptr("ollama:llama3"),
		OllamaBaseURL:   ptr("http://127.0.0.1:11434"),
		OllamaKeepAlive: ptr(""),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Empty(t, resp.OllamaKeepAlive)

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Empty(t, saved.OllamaKeepAlive)

	body, err = json.Marshal(AISettingsUpdateRequest{
		OllamaKeepAlive: ptr("24h"),
	})
	require.NoError(t, err)
	req = newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "24h", resp.OllamaKeepAlive)

	saved, err = persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "24h", saved.OllamaKeepAlive)
}

func TestAISettingsHandler_RemoveProviderPersistsCompleteLifecycle(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	appConfig := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	aiConfig := config.NewDefaultAIConfig()
	aiConfig.Enabled = true
	aiConfig.Model = "openai:opaque-local-model"
	aiConfig.ChatModel = "openai:opaque-local-model"
	aiConfig.PatrolModel = "openai:opaque-local-model"
	aiConfig.OpenAIAPIKey = "secret"
	aiConfig.OpenAIBaseURL = "http://127.0.0.1:8080/v1"
	require.NoError(t, persistence.SaveAIConfig(*aiConfig))

	handler := newTestAISettingsHandler(appConfig, persistence, nil)
	body, err := json.Marshal(AISettingsUpdateRequest{
		RemoveProviders: []string{config.AIProviderOpenAI},
	})
	require.NoError(t, err)
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var response AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.False(t, response.Enabled)
	require.False(t, response.OpenAIConfigured)
	require.Empty(t, response.Model)
	require.Empty(t, response.ChatModel)
	require.Empty(t, response.PatrolModel)
	require.Empty(t, response.ConfiguredProviders)

	reopened, err := config.NewConfigPersistence(tmp).LoadAIConfig()
	require.NoError(t, err)
	require.Empty(t, reopened.OpenAIAPIKey)
	require.Empty(t, reopened.OpenAIBaseURL)
	require.Empty(t, reopened.Model)
	require.Empty(t, reopened.ChatModel)
	require.Empty(t, reopened.PatrolModel)
	require.False(t, reopened.Enabled)
}

func TestAISettingsHandler_KeylessOpenAICompatibleSetupIsConfiguredAndValidated(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	appConfig := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(appConfig, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		OpenAIBaseURL: ptr("http://127.0.0.1:8080/v1/"),
	})
	require.NoError(t, err)
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var response AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.True(t, response.OpenAIConfigured)
	require.Contains(t, response.ConfiguredProviders, config.AIProviderOpenAI)
	require.Equal(t, "http://127.0.0.1:8080/v1", response.OpenAIBaseURL)

	reopened, err := config.NewConfigPersistence(tmp).LoadAIConfig()
	require.NoError(t, err)
	require.Empty(t, reopened.OpenAIAPIKey)
	require.Equal(t, "http://127.0.0.1:8080/v1", reopened.OpenAIBaseURL)

	body, err = json.Marshal(AISettingsUpdateRequest{
		OpenAIBaseURL: ptr("http://127.0.0.1:8080/v1?token=secret"),
	})
	require.NoError(t, err)
	req = newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec = httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "openai_base_url")
}

func TestAISettingsHandler_ZaiBaseURLIsValidatedAndNormalizedAtSave(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	appConfig := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(appConfig, persistence, nil)

	update := func(t *testing.T, req AISettingsUpdateRequest) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(req)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body)))
		return rec
	}
	stored := func(t *testing.T) string {
		t.Helper()
		reopened, err := config.NewConfigPersistence(tmp).LoadAIConfig()
		require.NoError(t, err)
		return reopened.ZaiBaseURL
	}

	rec := update(t, AISettingsUpdateRequest{
		ZaiAPIKey:  ptr("zai-secret"),
		ZaiBaseURL: ptr("  https://api.z.ai/api/coding/paas/v4/  "),
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var response AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, "https://api.z.ai/api/coding/paas/v4", response.ZaiBaseURL)
	require.Equal(t, "https://api.z.ai/api/coding/paas/v4", stored(t))

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"non-http scheme", "ftp://api.z.ai/api/paas/v4"},
		{"file scheme", "file:///etc/passwd"},
		{"missing scheme", "api.z.ai/api/paas/v4"},
		{"embedded userinfo", "https://user:pass@api.z.ai/api/paas/v4"},
		{"query string", "https://api.z.ai/api/paas/v4?token=secret"},
		{"fragment", "https://api.z.ai/api/paas/v4#frag"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := update(t, AISettingsUpdateRequest{ZaiBaseURL: ptr(tc.url)})
			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Contains(t, rec.Body.String(), "zai_base_url")
			require.Equal(t, "https://api.z.ai/api/coding/paas/v4", stored(t), "a rejected URL must not replace the saved one")
		})
	}

	rec = update(t, AISettingsUpdateRequest{ZaiBaseURL: ptr("   ")})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Empty(t, stored(t))
}

func TestAISettingsHandler_UpdateSettingsKeepsStoredSecretsOnTheirOrigin(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	appConfig := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	aiConfig := config.NewDefaultAIConfig()
	aiConfig.OpenAIAPIKey = "openai-secret"
	aiConfig.OpenAIBaseURL = "http://127.0.0.1:8080/v1"
	aiConfig.ZaiAPIKey = "zai-secret"
	aiConfig.OllamaBaseURL = "http://127.0.0.1:11434"
	aiConfig.OllamaUsername = "pulse"
	aiConfig.OllamaPassword = "ollama-secret"
	require.NoError(t, persistence.SaveAIConfig(*aiConfig))
	handler := newTestAISettingsHandler(appConfig, persistence, nil)

	update := func(update AISettingsUpdateRequest) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(update)
		require.NoError(t, err)
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body)))
		return rec
	}

	for _, moved := range []struct {
		name   string
		update AISettingsUpdateRequest
	}{
		{"openai host", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://192.0.2.10:8080/v1")}},
		{"openai port", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://127.0.0.1:8081/v1")}},
		{"openai default", AISettingsUpdateRequest{OpenAIBaseURL: ptr("")}},
		{"zai", AISettingsUpdateRequest{ZaiBaseURL: ptr("https://192.0.2.10/api/paas/v4")}},
		{"ollama", AISettingsUpdateRequest{OllamaBaseURL: ptr("http://192.0.2.10:11434")}},
		{"ollama password kept", AISettingsUpdateRequest{OllamaBaseURL: ptr("http://192.0.2.10:11434"), ClearOllamaPassword: ptr(false)}},
	} {
		rec := update(moved.update)
		require.Equal(t, http.StatusBadRequest, rec.Code, moved.name)
		require.Contains(t, rec.Body.String(), "credential", moved.name)
	}
	reopened, err := config.NewConfigPersistence(tmp).LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "http://127.0.0.1:8080/v1", reopened.OpenAIBaseURL)
	require.Empty(t, reopened.ZaiBaseURL)
	require.Equal(t, "http://127.0.0.1:11434", reopened.OllamaBaseURL)

	for _, allowed := range []struct {
		name   string
		update AISettingsUpdateRequest
	}{
		{"same origin path", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://127.0.0.1:8080/v2")}},
		{"openai key entered", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://192.0.2.10:8080/v1"), OpenAIAPIKey: ptr("new-secret")}},
		{"zai key cleared", AISettingsUpdateRequest{ZaiBaseURL: ptr("https://192.0.2.10/api/paas/v4"), ClearZaiKey: ptr(true)}},
		{"ollama password entered", AISettingsUpdateRequest{OllamaBaseURL: ptr("http://192.0.2.10:11434"), OllamaPassword: ptr("new-secret")}},
		{"ollama url cleared", AISettingsUpdateRequest{ClearOllamaURL: ptr(true)}},
	} {
		rec := update(allowed.update)
		require.Equal(t, http.StatusOK, rec.Code, allowed.name+": "+rec.Body.String())
	}
	reopened, err = config.NewConfigPersistence(tmp).LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "new-secret", reopened.OpenAIAPIKey)
	require.Equal(t, "http://192.0.2.10:8080/v1", reopened.OpenAIBaseURL)
	require.Empty(t, reopened.ZaiAPIKey)
	require.Empty(t, reopened.OllamaBaseURL)
	require.Equal(t, "new-secret", reopened.OllamaPassword)

	// The stored password stays behind a cleared URL, so the next address
	// still needs it entered.
	rec := update(AISettingsUpdateRequest{OllamaBaseURL: ptr("http://192.0.2.20:11434")})
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	// An unset OpenAI URL is the official API: naming it is not a move, but
	// its cleartext port or a custom server is.
	for _, official := range []struct {
		name   string
		update AISettingsUpdateRequest
		status int
	}{
		{"key for the official API", AISettingsUpdateRequest{OpenAIBaseURL: ptr(""), OpenAIAPIKey: ptr("official-secret")}, http.StatusOK},
		{"official named", AISettingsUpdateRequest{OpenAIBaseURL: ptr("https://api.openai.com/v1")}, http.StatusOK},
		{"official unset", AISettingsUpdateRequest{OpenAIBaseURL: ptr("")}, http.StatusOK},
		{"official cleartext", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://api.openai.com/v1")}, http.StatusBadRequest},
		{"official to custom", AISettingsUpdateRequest{OpenAIBaseURL: ptr("http://192.0.2.10:8080/v1")}, http.StatusBadRequest},
	} {
		rec := update(official.update)
		require.Equal(t, official.status, rec.Code, official.name+": "+rec.Body.String())
	}
	reopened, err = config.NewConfigPersistence(tmp).LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "official-secret", reopened.OpenAIAPIKey)
	require.Empty(t, reopened.OpenAIBaseURL)
}

func TestAISettingsHandler_UpdateSettingsRejectsInvalidOllamaKeepAlive(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		OllamaKeepAlive: ptr("forever"),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "ollama_keep_alive")
}

func TestAISettingsHandler_UpdateSettings_PatrolAlertTriggerPolicy(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		PatrolAlertTriggerMinSeverity: ptr("warning"),
		PatrolAlertTriggerTypes:       ptr([]string{"CPU", " cpu ", "memory", ""}),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "warning", resp.PatrolAlertTriggerMinSeverity)
	require.Equal(t, []string{"cpu", "memory"}, resp.PatrolAlertTriggerTypes)

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "warning", saved.PatrolAlertTriggerMinSeverity)
	require.Equal(t, []string{"cpu", "memory"}, saved.PatrolAlertTriggerTypes)
}

func TestAISettingsHandler_UpdateSettingsRejectsInvalidPatrolAlertTriggerMinSeverity(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, err := json.Marshal(AISettingsUpdateRequest{
		PatrolAlertTriggerMinSeverity: ptr("emergency"),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	require.Contains(t, rec.Body.String(), "patrol_alert_trigger_min_severity")
}

func TestAISettingsHandler_UpdateSettings_PatrolReasoningEffort(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Set to "none" (case/whitespace normalized)
	body, err := json.Marshal(AISettingsUpdateRequest{
		PatrolReasoningEffort: ptr(" NONE "),
	})
	require.NoError(t, err)

	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, config.PatrolReasoningEffortNone, resp.PatrolReasoningEffort)

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, config.PatrolReasoningEffortNone, saved.PatrolReasoningEffort)

	// GET projects saved override
	getReq := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	getRec := httptest.NewRecorder()
	handler.HandleGetAISettings(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code, getRec.Body.String())
	var getResp AISettingsResponse
	require.NoError(t, json.Unmarshal(getRec.Body.Bytes(), &getResp))
	require.Equal(t, config.PatrolReasoningEffortNone, getResp.PatrolReasoningEffort)

	// Invalid value returns 400 without mutating stored setting
	badBody, err := json.Marshal(AISettingsUpdateRequest{
		PatrolReasoningEffort: ptr("maximum"),
	})
	require.NoError(t, err)
	badReq := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(badBody))
	badRec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(badRec, badReq)
	require.Equal(t, http.StatusBadRequest, badRec.Code, badRec.Body.String())
	require.Contains(t, badRec.Body.String(), "patrol_reasoning_effort")

	savedAfterBad, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, config.PatrolReasoningEffortNone, savedAfterBad.PatrolReasoningEffort)

	// Clearing with empty string restores default and omits from wire JSON
	clearBody, err := json.Marshal(AISettingsUpdateRequest{
		PatrolReasoningEffort: ptr(""),
	})
	require.NoError(t, err)
	clearReq := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(clearBody))
	clearRec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(clearRec, clearReq)
	require.Equal(t, http.StatusOK, clearRec.Code, clearRec.Body.String())
	require.NotContains(t, clearRec.Body.String(), `"patrol_reasoning_effort"`)

	savedAfterClear, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Empty(t, savedAfterClear.PatrolReasoningEffort)

	// Verify change triggers provider config refresh and Patrol preflight invalidation
	require.True(t, aiSettingsUpdateTouchesProviderConfig(AISettingsUpdateRequest{PatrolReasoningEffort: ptr("none")}))
	oldCfg := &config.AIConfig{Enabled: true, PatrolModel: "openai:qwen3-8b", OpenAIBaseURL: "http://127.0.0.1:8080/v1"}
	newCfg := &config.AIConfig{Enabled: true, PatrolModel: "openai:qwen3-8b", OpenAIBaseURL: "http://127.0.0.1:8080/v1", PatrolReasoningEffort: config.PatrolReasoningEffortNone}
	require.True(t, aiSettingsUpdateRequiresPatrolPreflight(oldCfg, newCfg))
}

func TestAISettingsHandler_GetAIService_TenantPatrolUsesCanonicalProviders(t *testing.T) {
	tmp := t.TempDir()
	mtp := config.NewMultiTenantPersistence(tmp)

	defaultMonitor, _, _ := newTestMonitor(t)
	tenantAdapter := unifiedresources.NewMonitorAdapter(unifiedresources.NewRegistry(nil))
	tenantMonitor := &monitoring.Monitor{}
	tenantMonitor.SetResourceStore(tenantAdapter)

	mtm := &monitoring.MultiTenantMonitor{}
	setUnexportedField(t, mtm, "monitors", map[string]*monitoring.Monitor{
		"default":  defaultMonitor,
		"tenant-1": tenantMonitor,
	})

	handler := NewAISettingsHandler(mtp, mtm, nil)
	handler.SetStateProvider(defaultMonitor)

	ctx := context.WithValue(context.Background(), OrgIDContextKey, "tenant-1")
	svc := handler.GetAIService(ctx)
	if svc == nil {
		t.Fatal("expected tenant AI service")
	}
	if svc.GetStateProvider() != nil {
		t.Fatal("expected tenant AI service to avoid snapshot provider bridge")
	}
	if svc.GetPatrolService() == nil {
		t.Fatal("expected tenant patrol service to initialize from canonical providers")
	}
}

func TestAISettingsResponse_UsesCanonicalEmptyCollections(t *testing.T) {
	payload, err := json.Marshal(AISettingsResponse{}.NormalizeCollections())
	if err != nil {
		t.Fatalf("marshal empty AI settings response: %v", err)
	}
	if !strings.Contains(string(payload), `"available_models":[]`) {
		t.Fatalf("expected empty AI settings response to retain available_models, got %s", payload)
	}
	if !strings.Contains(string(payload), `"configured_providers":[]`) {
		t.Fatalf("expected empty AI settings response to retain configured_providers, got %s", payload)
	}
	if strings.Contains(string(payload), "protected_guests") {
		t.Fatalf("AI settings response must not carry the retired protected_guests field, got %s", payload)
	}
}

func TestAISettingsHandler_GetHostedSettings_DoesNotBootstrapQuickstart(t *testing.T) {
	t.Setenv("PULSE_HOSTED_MODE", "true")

	tmp := t.TempDir()
	mtp := config.NewMultiTenantPersistence(tmp)
	persistence, err := mtp.GetPersistence("default")
	require.NoError(t, err)

	seedHostedAIBillingState(t, mtp, "default")

	handler := NewAISettingsHandler(mtp, nil, nil)
	handler.defaultConfig = &config.Config{DataPath: tmp}

	req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Enabled)
	assert.False(t, resp.Configured)
	assert.Empty(t, resp.Model)
	assert.False(t, persistence.HasAIConfig())
}

func TestAISettingsHandler_GetHostedTenantSettings_DoesNotBootstrapQuickstartFromDefaultBillingState(t *testing.T) {
	t.Setenv("PULSE_HOSTED_MODE", "true")

	tmp := t.TempDir()
	mtp := config.NewMultiTenantPersistence(tmp)
	persistence, err := mtp.GetPersistence("t-tenant")
	require.NoError(t, err)

	seedHostedAIBillingState(t, mtp, "default")

	handler := NewAISettingsHandler(mtp, nil, nil)
	handler.defaultConfig = &config.Config{DataPath: tmp}

	req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, "t-tenant"))
	rec := httptest.NewRecorder()
	handler.HandleGetAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Enabled)
	assert.False(t, resp.Configured)
	assert.Empty(t, resp.Model)
	assert.False(t, persistence.HasAIConfig())
}

func TestAISettingsHandler_GetSettings_RetiresLegacyQuickstartAliases(t *testing.T) {
	tmp := t.TempDir()
	mtp := config.NewMultiTenantPersistence(tmp)
	persistence, err := mtp.GetPersistence("default")
	require.NoError(t, err)

	raw, err := json.Marshal(map[string]any{
		"enabled":        true,
		"model":          "quickstart:minimax-2.5m",
		"chat_model":     "quickstart:minimax-2.5m",
		"patrol_model":   "quickstart:minimax-2.5m",
		"auto_fix_model": "quickstart:minimax-2.5m",
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(persistence.DataDir(), "ai.enc"), raw, 0o600))

	handler := NewAISettingsHandler(mtp, nil, nil)
	handler.defaultConfig = &config.Config{DataPath: tmp}

	req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Empty(t, resp.Model)
	assert.Empty(t, resp.ChatModel)
	assert.Empty(t, resp.PatrolModel)
	assert.Empty(t, resp.AutoFixModel)
}

func TestAISettingsHandler_GetSettings_DoesNotExposeQuickstartSurface(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Configured)
	assert.NotContains(t, rec.Body.String(), "quickstart_")
	assert.NotContains(t, rec.Body.String(), "using_quickstart")
}

func TestAISettingsHandler_UpdateSettings_RequiresProviderBeforeEnable(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, _ := json.Marshal(AISettingsUpdateRequest{
		Enabled: ptr(true),
	})
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Please configure a provider")
}

func TestAISettingsHandler_UpdateSettings_DoesNotBootstrapQuickstartWithActivationIdentity(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, _ := json.Marshal(AISettingsUpdateRequest{
		Enabled: ptr(true),
	})
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code, "body=%s", rec.Body.String())
	assert.Contains(t, rec.Body.String(), "Please configure a provider")
}

func TestAISettingsHandler_UpdateSettings_ResolvesProviderModelWhenOmitted(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "llama3:latest"},
					{"name": "mistral:latest"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, _ := json.Marshal(AISettingsUpdateRequest{
		Enabled:       ptr(true),
		OllamaBaseURL: ptr(ollama.URL),
	})
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleUpdateAISettings(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var resp AISettingsResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.True(t, resp.Enabled)
	assert.True(t, resp.OllamaConfigured)
	assert.Equal(t, "ollama:llama3:latest", resp.Model)

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.NotNil(t, saved)
	assert.Equal(t, "ollama:llama3:latest", saved.Model)
	assert.Equal(t, ollama.URL, saved.OllamaBaseURL)
}

func TestAISettingsHandler_UpdateSettings_OpenRouterKeySetAndClear(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Set OpenRouter key.
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			OpenRouterAPIKey: ptr("  sk-or-test-key  "),
			Model:            ptr("openrouter:openai/gpt-4o-mini"),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

		var resp AISettingsResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.OpenRouterConfigured)
		assert.Contains(t, resp.ConfiguredProviders, config.AIProviderOpenRouter)

		saved, err := persistence.LoadAIConfig()
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Equal(t, "sk-or-test-key", saved.OpenRouterAPIKey)
	}

	// Clear OpenRouter key.
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			ClearOpenRouterKey: ptr(true),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

		var resp AISettingsResponse
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		assert.False(t, resp.OpenRouterConfigured)
		assert.NotContains(t, resp.ConfiguredProviders, config.AIProviderOpenRouter)

		saved, err := persistence.LoadAIConfig()
		require.NoError(t, err)
		require.NotNil(t, saved)
		assert.Empty(t, saved.OpenRouterAPIKey)
	}
}

func TestAISettingsHandler_ListModels_Ollama(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"models": []map[string]any{
					{"name": "llama3:latest"},
					{"name": "tinyllama:latest"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/models", nil)
	rec := httptest.NewRecorder()
	handler.HandleListModels(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Models []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Error != "" {
		t.Fatalf("unexpected error: %s", resp.Error)
	}
	if len(resp.Models) != 2 {
		t.Fatalf("expected 2 models, got %+v", resp.Models)
	}
}

func TestAISettingsHandler_Execute_Ollama(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/chat":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":      "llama3",
				"created_at": time.Now().Format(time.RFC3339),
				"message": map[string]any{
					"role":    "assistant",
					"content": "hello from ollama",
				},
				"done":              true,
				"done_reason":       "stop",
				"prompt_eval_count": 3,
				"eval_count":        5,
			})
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.1.0"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "llama3"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body, _ := json.Marshal(AIExecuteRequest{Prompt: "hi"})
	req := newLoopbackRequest(http.MethodPost, "/api/ai/execute", bytes.NewReader(body))
	req = req.WithContext(context.Background())
	rec := httptest.NewRecorder()
	handler.HandleExecute(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp AIExecuteResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Content != "hello from ollama" || resp.Model == "" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.ToolCalls == nil {
		t.Fatalf("expected tool_calls to normalize to an empty array")
	}
	if resp.PendingApprovals == nil {
		t.Fatalf("expected pending_approvals to normalize to an empty array")
	}
}

func TestAIExecuteResponse_UsesCanonicalEmptyCollections(t *testing.T) {
	payload, err := json.Marshal(AIExecuteResponse{}.NormalizeCollections())
	if err != nil {
		t.Fatalf("marshal empty AI execute response: %v", err)
	}
	if !strings.Contains(string(payload), `"tool_calls":[]`) {
		t.Fatalf("expected empty AI execute response to retain tool_calls array, got %s", payload)
	}
	if !strings.Contains(string(payload), `"pending_approvals":[]`) {
		t.Fatalf("expected empty AI execute response to retain pending_approvals array, got %s", payload)
	}
}

func TestHandleExecute_RejectsLegacyHostTargetType(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	saveEnabledTestAIConfig(t, persistence)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{"prompt":"hi","target_type":"host","target_id":"agent-1"}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/execute", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleExecute(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "Invalid target_type")
}

func TestHandleExecuteStream_RejectsLegacyHostTargetType(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	saveEnabledTestAIConfig(t, persistence)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{"prompt":"hi","target_type":"host","target_id":"agent-1"}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/execute/stream", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleExecuteStream(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "Invalid target_type")
}

func TestNormalizeAndValidateAIExecuteTargetType_StrictCanonicalV6(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr string
	}{
		{name: "empty allowed", in: "", want: ""},
		{name: "agent", in: "agent", want: "agent"},
		{name: "system container canonical", in: "SYSTEM-CONTAINER", want: "system-container"},
		{name: "vm", in: "vm", want: "vm"},
		{name: "legacy host rejected", in: "host", wantErr: "invalid target_type"},
		{name: "legacy container rejected", in: "container", wantErr: "invalid target_type"},
		{name: "legacy underscore container rejected", in: "system_container", wantErr: "invalid target_type"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeAndValidateAIExecuteTargetType(tt.in)
			if tt.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func TestNormalizeInvestigateAlertTargetType_StrictCanonicalV6(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    string
		wantErr string
	}{
		{name: "vm", in: "vm", want: "vm"},
		{name: "system container", in: "system-container", want: "system-container"},
		{name: "oci container maps to system-container", in: "oci-container", want: "system-container"},
		{name: "app container maps to agent", in: "app-container", want: "agent"},
		{name: "pod maps to agent", in: "pod", want: "agent"},
		{name: "k8s cluster maps to agent", in: "k8s-cluster", want: "agent"},
		{name: "node maps to agent", in: "node", want: "agent"},
		{name: "truenas alias maps to agent", in: "truenas", want: "agent"},
		{name: "legacy host rejected", in: "host", wantErr: "unsupported resource_type"},
		{name: "legacy guest rejected", in: "guest", wantErr: "unsupported resource_type"},
		{name: "legacy docker rejected", in: "docker", wantErr: "unsupported resource_type"},
		{name: "legacy container rejected", in: "container", wantErr: "unsupported resource_type"},
		{name: "legacy k8s alias rejected", in: "k8s", wantErr: "unsupported resource_type"},
		{name: "missing type", in: "", wantErr: "resource_type is required"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeInvestigateAlertTargetType(tt.in)
			if tt.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestAISettingsHandler_TestConnection_Ollama(t *testing.T) {
	t.Parallel()

	versionHits := 0
	tagsHits := 0
	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "unai" || password != "secret" {
			t.Fatalf("unexpected basic auth: ok=%v user=%q pass=%q", ok, username, password)
		}
		switch r.URL.Path {
		case "/api/version":
			versionHits++
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.1.0"})
		case "/api/tags":
			tagsHits++
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "llama3:latest"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	aiCfg.OllamaUsername = "unai"
	aiCfg.OllamaPassword = "secret"
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestAIConnection(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success, got %+v", resp)
	}
	if versionHits != 1 || tagsHits != 1 {
		t.Fatalf("expected one version check and one tags lookup for explicit Ollama model, got version=%d tags=%d", versionHits, tagsHits)
	}
}

func TestAISettingsHandler_TestProvider_Ollama(t *testing.T) {
	t.Parallel()

	versionHits := 0
	tagsHits := 0
	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		username, password, ok := r.BasicAuth()
		if !ok || username != "unai" || password != "secret" {
			t.Fatalf("unexpected basic auth: ok=%v user=%q pass=%q", ok, username, password)
		}
		switch r.URL.Path {
		case "/api/version":
			versionHits++
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.1.0"})
		case "/api/tags":
			tagsHits++
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "llama3:latest"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "openai:gpt-4o"
	aiCfg.PatrolModel = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	aiCfg.OllamaUsername = "unai"
	aiCfg.OllamaPassword = "secret"
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", rec.Code, rec.Body.String())
	}

	var resp struct {
		Success  bool   `json:"success"`
		Provider string `json:"provider"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Success || resp.Provider != "ollama" {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if versionHits != 1 || tagsHits != 1 {
		t.Fatalf("expected one version check and one tags lookup for the resolved Ollama provider test, got version=%d tags=%d", versionHits, tagsHits)
	}
}

// ========================================
// HandleTestAIConnection edge-case tests
// ========================================

func TestAISettingsHandler_TestConnection_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestAIConnection(rec, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestAISettingsHandler_TestConnection_Failure(t *testing.T) {
	t.Parallel()

	// Ollama server that always returns 500 for /api/version
	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestAIConnection(rec, req)

	// Should still return 200 with success=false (not an HTTP error)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Model          string `json:"model"`
		Cause          string `json:"cause"`
		Summary        string `json:"summary"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider connection issue", resp.Message)
	assert.Equal(t, "ollama:llama3", resp.Model)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderConnection), resp.Cause)
	assert.Contains(t, resp.Summary, "healthy connection to this provider")
	assert.Contains(t, resp.Recommendation, "Check provider reachability")
	assert.Equal(t, "open_provider_settings", resp.Action)
	assert.NotContains(t, rec.Body.String(), "Ollama returned status 500")
}

func TestAISettingsHandler_TestConnection_NoConfig(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	// Don't save any AI config — service will have no configured provider
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestAIConnection(rec, req)

	// Should return 200 with success=false (connection test fails gracefully)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Cause          string `json:"cause"`
		Recommendation string `json:"recommendation"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider not ready", resp.Message)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderNotConfigured), resp.Cause)
	assert.Contains(t, resp.Recommendation, "Provider & Models settings page")
}

// ========================================
// HandleTestProvider edge-case tests
// ========================================

func TestAISettingsHandler_TestProvider_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestAISettingsHandler_TestProvider_NotConfigured(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	// Configure Ollama only — so "openai" is unconfigured
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = "http://192.0.2.1:11434" // TEST-NET, non-routable
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/openai", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Provider       string `json:"provider"`
		Cause          string `json:"cause"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider not configured", resp.Message)
	assert.Equal(t, "openai", resp.Provider)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderNotConfigured), resp.Cause)
	assert.Contains(t, resp.Recommendation, "configure the provider")
	assert.Equal(t, "open_provider_settings", resp.Action)
}

func TestAISettingsHandler_TestProvider_NoAIConfig(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	// No AI config file saved — LoadConfig returns a default config (not nil),
	// so the handler falls through to the HasProvider check which returns false
	// for the default (empty) config.
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Provider       string `json:"provider"`
		Cause          string `json:"cause"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider not configured", resp.Message)
	assert.Equal(t, "ollama", resp.Provider)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderNotConfigured), resp.Cause)
	assert.Contains(t, resp.Recommendation, "Provider & Models settings page")
	assert.Equal(t, "open_provider_settings", resp.Action)
}

func TestAISettingsHandler_TestProvider_ConnectionFailure(t *testing.T) {
	t.Parallel()

	// Server that returns 500 for all requests
	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Provider       string `json:"provider"`
		Model          string `json:"model"`
		Cause          string `json:"cause"`
		Summary        string `json:"summary"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider connection issue", resp.Message)
	assert.Equal(t, "ollama", resp.Provider)
	assert.Equal(t, "ollama:llama3", resp.Model)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderConnection), resp.Cause)
	assert.Contains(t, resp.Summary, "healthy connection to this provider")
	assert.Contains(t, resp.Recommendation, "Check provider reachability")
	assert.Equal(t, "open_provider_settings", resp.Action)
	assert.NotContains(t, rec.Body.String(), "Ollama returned status 500")
}

func TestAISettingsHandler_TestProvider_AuthFailureUsesSafeDiagnostic(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Provider       string `json:"provider"`
		Model          string `json:"model"`
		Cause          string `json:"cause"`
		Summary        string `json:"summary"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Provider authentication issue", resp.Message)
	assert.Equal(t, "ollama", resp.Provider)
	assert.Equal(t, "ollama:llama3", resp.Model)
	assert.Equal(t, string(ai.PatrolFailureCauseProviderAuth), resp.Cause)
	assert.Contains(t, resp.Summary, "credentials")
	assert.Contains(t, resp.Recommendation, "API key")
	assert.Equal(t, "open_provider_settings", resp.Action)
	assert.NotContains(t, rec.Body.String(), "Ollama returned status 401")
}

func TestAISettingsHandler_TestProvider_ModelUnavailableUsesSafeDiagnostic(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.1.0"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "llama3:latest"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:missing:latest"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/test/ollama", nil)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success        bool   `json:"success"`
		Message        string `json:"message"`
		Provider       string `json:"provider"`
		Model          string `json:"model"`
		Cause          string `json:"cause"`
		Summary        string `json:"summary"`
		Recommendation string `json:"recommendation"`
		Action         string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Selected model unavailable", resp.Message)
	assert.Equal(t, "ollama", resp.Provider)
	assert.Equal(t, "ollama:missing:latest", resp.Model)
	assert.Equal(t, string(ai.PatrolFailureCauseModelUnavailable), resp.Cause)
	assert.Contains(t, resp.Summary, "selected model is not available")
	assert.Contains(t, resp.Recommendation, "Choose one of the models")
	assert.Equal(t, "open_provider_settings", resp.Action)
	assert.NotContains(t, rec.Body.String(), "found: llama3:latest")
}

func TestAISettingsHandler_TestProvider_UsesRequestedModelOverride(t *testing.T) {
	t.Parallel()

	ollama := newIPv4HTTPServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "0.1.0"})
		case "/api/tags":
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"name": "llama3:latest"}}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ollama.Close()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.Model = "ollama:llama3"
	aiCfg.OllamaBaseURL = ollama.URL
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(
		http.MethodPost,
		"/api/ai/test/ollama",
		strings.NewReader(`{"model":"ollama:missing:latest"}`),
	)
	rec := httptest.NewRecorder()
	handler.HandleTestProvider(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success  bool   `json:"success"`
		Message  string `json:"message"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
		Cause    string `json:"cause"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.Equal(t, "Selected model unavailable", resp.Message)
	assert.Equal(t, "ollama", resp.Provider)
	assert.Equal(t, "ollama:missing:latest", resp.Model)
	assert.Equal(t, string(ai.PatrolFailureCauseModelUnavailable), resp.Cause)
	assert.NotContains(t, rec.Body.String(), "found: llama3:latest")
}

// ========================================
// HandleGetAICostSummary tests
// ========================================

func TestHandleGetAICostSummary_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/cost/summary", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleGetAICostSummary_NoAIService(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days        int    `json:"days"`
		PricingAsOf string `json:"pricing_as_of"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 30 {
		t.Fatalf("expected Days=30 default, got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_CustomDays(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary?days=7", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days int `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 7 {
		t.Fatalf("expected Days=7, got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_MaxDays(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Test that days > 365 is capped at 365
	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary?days=1000", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days int `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 365 {
		t.Fatalf("expected Days=365 (capped), got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_NegativeDays(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary?days=-5", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days int `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 30 {
		t.Fatalf("expected Days=30 (default for negative), got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_ZeroDays(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary?days=0", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days int `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 30 {
		t.Fatalf("expected Days=30 (default for zero), got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_NonNumericDays(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary?days=abc", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days int `json:"days"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Days != 30 {
		t.Fatalf("expected Days=30 (default for non-numeric), got %d", resp.Days)
	}
}

func TestHandleGetAICostSummary_ResponseShape(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}

	requiredFields := []string{"days", "pricing_as_of", "provider_models", "use_cases", "targets", "daily_totals", "totals"}
	for _, field := range requiredFields {
		if _, ok := resp[field]; !ok {
			t.Errorf("missing required field %q in response", field)
		}
	}

	// Verify all array fields are arrays (not null)
	arrayFields := []string{"provider_models", "use_cases", "targets", "daily_totals"}
	for _, field := range arrayFields {
		v, ok := resp[field]
		if !ok {
			t.Fatalf("missing %s", field)
		}
		if _, ok := v.([]interface{}); !ok {
			t.Fatalf("expected %s to be array, got %T", field, v)
		}
	}
}

func TestHandleGetAICostSummary_NoService_InvalidDays(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{DataPath: t.TempDir()}
	// Pass nil persistence so defaultAIService is nil — exercises the no-service stub path
	handler := newTestAISettingsHandler(cfg, nil, nil)

	tests := []struct {
		name  string
		query string
		want  int
	}{
		{"negative", "?days=-5", 30},
		{"zero", "?days=0", 30},
		{"non-numeric", "?days=abc", 30},
		{"over-max", "?days=1000", 365},
		{"valid", "?days=7", 7},
		{"default", "", 30},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary"+tt.query, nil)
			rec := httptest.NewRecorder()
			handler.HandleGetAICostSummary(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
			}

			var resp struct {
				Days int `json:"days"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if resp.Days != tt.want {
				t.Fatalf("expected Days=%d, got %d", tt.want, resp.Days)
			}
		})
	}
}

func TestHandleGetAICostSummary_NoService_ResponseShape(t *testing.T) {
	t.Parallel()

	cfg := &config.Config{DataPath: t.TempDir()}
	// nil persistence → nil defaultAIService → exercises no-service stub
	handler := newTestAISettingsHandler(cfg, nil, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/summary", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetAICostSummary(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Days           int                    `json:"days"`
		RetentionDays  int                    `json:"retention_days"`
		EffectiveDays  int                    `json:"effective_days"`
		Truncated      bool                   `json:"truncated"`
		PricingAsOf    string                 `json:"pricing_as_of"`
		ProviderModels []interface{}          `json:"provider_models"`
		UseCases       []interface{}          `json:"use_cases"`
		Targets        []interface{}          `json:"targets"`
		DailyTotals    []interface{}          `json:"daily_totals"`
		Totals         map[string]interface{} `json:"totals"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}

	if resp.Days != 30 {
		t.Errorf("expected Days=30, got %d", resp.Days)
	}
	if resp.RetentionDays != 365 {
		t.Errorf("expected RetentionDays=365, got %d", resp.RetentionDays)
	}
	if resp.EffectiveDays != 30 {
		t.Errorf("expected EffectiveDays=30, got %d", resp.EffectiveDays)
	}
	if resp.Truncated {
		t.Errorf("expected Truncated=false, got true")
	}

	// All array fields must be non-null arrays in the stub response
	if resp.ProviderModels == nil {
		t.Error("provider_models is null, expected empty array")
	}
	if resp.UseCases == nil {
		t.Error("use_cases is null, expected empty array")
	}
	if resp.Targets == nil {
		t.Error("targets is null, expected empty array")
	}
	if resp.DailyTotals == nil {
		t.Error("daily_totals is null, expected empty array")
	}
}

// ========================================
// HandleResetAICostHistory tests
// ========================================

func TestHandleResetAICostHistory_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/cost/reset", nil)
	rec := httptest.NewRecorder()
	handler.HandleResetAICostHistory(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleResetAICostHistory_Success(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/cost/reset", nil)
	rec := httptest.NewRecorder()
	handler.HandleResetAICostHistory(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Ok bool `json:"ok"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !resp.Ok {
		t.Fatalf("expected ok=true")
	}
}

// ========================================
// HandleExportAICostHistory tests
// ========================================

func TestHandleExportAICostHistory_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/cost/export", nil)
	rec := httptest.NewRecorder()
	handler.HandleExportAICostHistory(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ========================================
// HandleGetSuppressionRules tests
// ========================================

func TestHandleGetSuppressionRules_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/suppressions", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetSuppressionRules(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ========================================
// HandleAddSuppressionRule tests
// ========================================

func TestHandleAddSuppressionRule_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/patrol/suppressions", nil)
	rec := httptest.NewRecorder()
	handler.HandleAddSuppressionRule(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestPatrolFindingsLimitFromQuery(t *testing.T) {
	t.Parallel()

	if got := patrolFindingsLimitFromQuery(url.Values{}, false); got != 0 {
		t.Fatalf("active-only default limit = %d, want 0", got)
	}
	if got := patrolFindingsLimitFromQuery(url.Values{}, true); got != defaultResolvedPatrolFindingsLimit {
		t.Fatalf("include-resolved default limit = %d, want %d", got, defaultResolvedPatrolFindingsLimit)
	}
	if got := patrolFindingsLimitFromQuery(url.Values{"limit": []string{"25"}}, true); got != 25 {
		t.Fatalf("explicit limit = %d, want 25", got)
	}
	if got := patrolFindingsLimitFromQuery(url.Values{"limit": []string{"9999"}}, true); got != maxPatrolFindingsLimit {
		t.Fatalf("oversized limit = %d, want %d", got, maxPatrolFindingsLimit)
	}
	if got := patrolFindingsLimitFromQuery(url.Values{"limit": []string{"0"}}, true); got != defaultResolvedPatrolFindingsLimit {
		t.Fatalf("invalid include-resolved limit = %d, want %d", got, defaultResolvedPatrolFindingsLimit)
	}
}

// ========================================
// HandleDeleteSuppressionRule tests
// ========================================

func TestHandleDeleteSuppressionRule_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/patrol/suppressions/rule-123", nil)
	rec := httptest.NewRecorder()
	handler.HandleDeleteSuppressionRule(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ========================================
// HandleGetDismissedFindings tests
// ========================================

func TestHandleGetDismissedFindings_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/dismissed", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetDismissedFindings(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ========================================
// HandleGetGuestKnowledge / HandleSaveGuestNote / HandleDeleteGuestNote / HandleClearGuestKnowledge
// tests have been consolidated into ai_handlers_knowledge_test.go
// ========================================

// ========================================
// HandleDebugContext tests
// ========================================

func TestHandleDebugContext_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/debug/context", nil)
	rec := httptest.NewRecorder()
	handler.HandleDebugContext(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

// ========================================
// HandleGetConnectedAgents tests
// ========================================

func TestHandleGetConnectedAgents_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/agents", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetConnectedAgents(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleGetConnectedAgents_NoAgentServer(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	// handler created with nil agentServer
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/agents", nil)
	rec := httptest.NewRecorder()
	handler.HandleGetConnectedAgents(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, rec.Code)
	}

	var resp struct {
		Count int    `json:"count"`
		Note  string `json:"note"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Count != 0 {
		t.Fatalf("expected count=0, got %d", resp.Count)
	}
	if resp.Note == "" {
		t.Fatalf("expected note to be present")
	}
}

// ========================================
// HandleRunCommand tests
// ========================================

func TestHandleRunCommand_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/run-command", nil)
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleRunCommand_InvalidBody(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader([]byte(`{invalid json}`)))
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	if rec.Code != http.StatusGone {
		t.Fatalf("expected status %d, got %d", http.StatusGone, rec.Code)
	}
}

func TestHandleRunCommand_RequiresApprovalID(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{"command":"uptime","target_type":"vm","target_id":"vm-101","run_on_host":false}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	if rec.Code != http.StatusGone {
		t.Fatalf("expected status %d, got %d", http.StatusGone, rec.Code)
	}
}

func TestHandleRunCommand_DefersConsumptionUntilAgentDispatch(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, agentexec.NewServer(func(string, string, string) bool { return true }))

	store, err := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	require.NoError(t, err)
	approval.SetStore(store)
	defer approval.SetStore(nil)

	appReq := &approval.ApprovalRequest{
		ID:         "approval-1",
		Command:    "uptime",
		TargetType: "vm",
		TargetID:   "vm-101",
		Plan:       &unifiedresources.ActionPlan{ActionID: "action-1", RequestID: "approval-1", Allowed: true, RequiresApproval: true},
	}
	require.NoError(t, store.CreateApproval(appReq))
	_, err = store.Approve(appReq.ID, "tester")
	require.NoError(t, err)

	body := []byte(`{"approval_id":"approval-1","command":"uptime","target_type":"vm","target_id":"vm-101","run_on_host":false}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	require.Equal(t, http.StatusGone, rec.Code, "body=%s", rec.Body.String())
	require.Contains(t, rec.Body.String(), agentcapabilities.AgentErrCodeRawCommandRetired)

	stored, found := store.GetApproval(appReq.ID)
	require.True(t, found)
	require.False(t, stored.Consumed)
}

func TestHandleRunCommand_RejectsCommandMismatch(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, agentexec.NewServer(func(string, string, string) bool { return true }))

	store, err := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	require.NoError(t, err)
	approval.SetStore(store)
	defer approval.SetStore(nil)

	appReq := &approval.ApprovalRequest{
		ID:         "approval-2",
		Command:    "uptime",
		TargetType: "vm",
		TargetID:   "vm-101",
		Plan:       &unifiedresources.ActionPlan{ActionID: "action-2", RequestID: "approval-2", Allowed: true, RequiresApproval: true},
	}
	require.NoError(t, store.CreateApproval(appReq))
	_, err = store.Approve(appReq.ID, "tester")
	require.NoError(t, err)

	body := []byte(`{"approval_id":"approval-2","command":"whoami","target_type":"vm","target_id":"vm-101","run_on_host":false}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	require.Equal(t, http.StatusGone, rec.Code)

	stored, found := store.GetApproval(appReq.ID)
	require.True(t, found)
	require.False(t, stored.Consumed)
}

func TestHandleRunCommand_RejectsUnsupportedTargetType(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, agentexec.NewServer(func(string, string, string) bool { return true }))

	store, err := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	require.NoError(t, err)
	approval.SetStore(store)
	defer approval.SetStore(nil)

	appReq := &approval.ApprovalRequest{
		ID:         "approval-docker-1",
		Command:    "docker restart web",
		TargetType: "docker",
		TargetID:   "host-1:web",
	}
	require.NoError(t, store.CreateApproval(appReq))
	_, err = store.Approve(appReq.ID, "tester")
	require.NoError(t, err)

	body := []byte(`{"approval_id":"approval-docker-1","command":"docker restart web","target_type":"docker","target_id":"host-1:web","run_on_host":false}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	require.Equal(t, http.StatusGone, rec.Code)
	require.Contains(t, rec.Body.String(), agentcapabilities.AgentErrCodeRawCommandRetired)

	stored, found := store.GetApproval(appReq.ID)
	require.True(t, found)
	require.False(t, stored.Consumed)
}

func TestHandleRunCommand_RejectsCrossOrgApproval(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, agentexec.NewServer(func(string, string, string) bool { return true }))

	store, err := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	require.NoError(t, err)
	prevStore := approval.GetStore()
	t.Cleanup(func() { approval.SetStore(prevStore) })
	approval.SetStore(store)

	appReq := &approval.ApprovalRequest{
		ID:         "approval-org-a",
		OrgID:      "org-a",
		Command:    "uptime",
		TargetType: "vm",
		TargetID:   "vm-101",
	}
	require.NoError(t, store.CreateApproval(appReq))
	_, err = store.Approve(appReq.ID, "tester")
	require.NoError(t, err)

	body := []byte(`{"approval_id":"approval-org-a","command":"uptime","target_type":"vm","target_id":"vm-101","run_on_host":false}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/run-command", bytes.NewReader(body))
	ctx := context.WithValue(req.Context(), OrgIDContextKey, "org-b")
	req = req.WithContext(ctx)

	rec := httptest.NewRecorder()
	handler.HandleRunCommand(rec, req)

	require.Equal(t, http.StatusGone, rec.Code)
	stored, found := store.GetApproval(appReq.ID)
	require.True(t, found)
	require.False(t, stored.Consumed)
}

// ========================================
// HandleAnalyzeKubernetesCluster tests
// ========================================

func TestHandleAnalyzeKubernetesCluster_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/kubernetes/analyze", nil)
	rec := httptest.NewRecorder()
	handler.HandleAnalyzeKubernetesCluster(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleAnalyzeKubernetesCluster_InvalidBody(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/kubernetes/analyze", bytes.NewReader([]byte(`{invalid json}`)))
	rec := httptest.NewRecorder()
	handler.HandleAnalyzeKubernetesCluster(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

// ========================================
// HandleInvestigateAlert tests
// ========================================

func TestHandleInvestigateAlert_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/investigate", nil)
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected status %d, got %d", http.StatusMethodNotAllowed, rec.Code)
	}
}

func TestHandleInvestigateAlert_InvalidBody(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/investigate", bytes.NewReader([]byte(`{invalid json}`)))
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

func TestHandleInvestigateAlert_MissingAlertIdentifier(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/investigate", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status %d, got %d", http.StatusBadRequest, rec.Code)
	}
}

func TestHandleInvestigateAlert_RejectsLegacyHostResourceType(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	saveEnabledTestAIConfig(t, persistence)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{"alertIdentifier":"alert-1","resource_id":"agent-1","resource_name":"node-1","resource_type":"host","alert_type":"cpu","level":"warning","message":"high cpu"}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/investigate", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), `unsupported resource_type "host"`)
	require.NotContains(t, rec.Header().Get("Content-Type"), "text/event-stream")
}

func TestHandleInvestigateAlert_AcceptsCanonicalAlertIdentifier(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	saveEnabledTestAIConfig(t, persistence)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	body := []byte(`{"alertIdentifier":"instance:node:100::metric/cpu","resource_id":"agent-1","resource_name":"node-1","resource_type":"host","alert_type":"cpu","level":"warning","message":"high cpu"}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/investigate", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), `unsupported resource_type "host"`)
	require.NotContains(t, rec.Header().Get("Content-Type"), "text/event-stream")
}

func TestHandleInvestigateAlert_UsesVisibleIdleProgressStream(t *testing.T) {
	setMockModeForTest(t, true)
	withLegacyAssistantStreamIdleInterval(t, 2*time.Millisecond)

	handler := newTestAISettingsHandlerWithService(t)

	body := []byte(`{"alertIdentifier":"alert-1","resource_id":"node-1","resource_name":"node-1","resource_type":"agent","alert_type":"cpu","level":"warning","message":"high cpu"}`)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/investigate-alert", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	handler.HandleInvestigateAlert(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assertLegacyAssistantStreamIdleBeforeTerminal(t, rec.Body.String())
}

// ========================================
// AISettingsHandler setter method tests
// ========================================

func TestAISettingsHandler_SetConfig(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// SetConfig with nil should be a no-op
	handler.SetConfig(nil)
	require.Same(t, cfg, handler.defaultConfig)

	// SetConfig with new config should update the handler's config
	newCfg := &config.Config{DataPath: tmp}
	handler.SetConfig(newCfg)
	require.Same(t, newCfg, handler.defaultConfig)
}

func TestAISettingsHandler_GetAlertTriggeredAnalyzer(t *testing.T) {
	// Not parallel: mutates package-global createAlertAnalyzerFunc
	mock := &mockAlertAnalyzerForTest{}
	SetCreateAlertAnalyzer(func(_ aicontracts.AlertAnalyzerDeps) aicontracts.AlertAnalyzer {
		return mock
	})
	t.Cleanup(func() { SetCreateAlertAnalyzer(nil) })

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)
	handler.defaultAIService.SetAlertAnalyzerFactory(getCreateAlertAnalyzer())

	handler.SetStateProvider(&MockStateProvider{})

	analyzer := handler.GetAlertTriggeredAnalyzer(context.Background())
	require.NotNil(t, analyzer)

	again := handler.GetAlertTriggeredAnalyzer(context.Background())
	require.Same(t, mock, again)
}

func TestAISettingsHandler_StartPatrol(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = true
	aiCfg.OllamaBaseURL = "http://localhost:11434"
	aiCfg.Model = "ollama:llama3"
	aiCfg.PatrolEnabled = true
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
	require.NoError(t, handler.defaultAIService.LoadConfig())

	handler.SetStateProvider(&MockStateProvider{})

	// Start patrol with a cancellable context
	ctx, cancel := context.WithCancel(context.Background())
	handler.StartPatrol(ctx)

	patrol := handler.defaultAIService.GetPatrolService()
	require.NotNil(t, patrol)
	status := patrol.GetStatus()
	require.True(t, status.Enabled)

	cancel()
	assert.NotPanics(t, func() { handler.StopPatrol() })

	after := patrol.GetStatus()
	require.False(t, after.Running)
}

func TestAISettingsHandler_SetPatrolFindingsPersistence(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Set nil persistence should not panic
	err := handler.SetPatrolFindingsPersistence(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAISettingsHandler_SetPatrolRunHistoryPersistence(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Set nil persistence should not panic
	err := handler.SetPatrolRunHistoryPersistence(nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAISettingsHandler_Approvals(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Initialize approval store
	approvalStore, _ := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	prevStore := approval.GetStore()
	t.Cleanup(func() { approval.SetStore(prevStore) })
	approval.SetStore(approvalStore)

	appID := "app-123"
	_ = approvalStore.CreateApproval(&approval.ApprovalRequest{
		ID:          appID,
		Command:     "ls -la",
		RequestedBy: approval.RequesterPulsePatrol,
		Status:      approval.StatusPending,
	})

	t.Run("HandleGetApproval", func(t *testing.T) {
		req := newLoopbackRequest(http.MethodGet, "/api/ai/approvals/"+appID, nil)
		rec := httptest.NewRecorder()
		handler.HandleGetApproval(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		var resp approval.ApprovalRequest
		err := json.Unmarshal(rec.Body.Bytes(), &resp)
		require.NoError(t, err)
		assert.Equal(t, appID, resp.ID)
		assert.Equal(t, approval.RequesterPulsePatrol, resp.RequestedBy)
	})

	t.Run("HandleListApprovals", func(t *testing.T) {
		req := newLoopbackRequest(http.MethodGet, "/api/ai/approvals", nil)
		rec := httptest.NewRecorder()
		handler.HandleListApprovals(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Approvals []approval.ApprovalRequest `json:"approvals"`
			Stats     map[string]int             `json:"stats"`
		}
		err := json.Unmarshal(rec.Body.Bytes(), &resp)
		require.NoError(t, err)
		require.Len(t, resp.Approvals, 1)
		assert.Equal(t, appID, resp.Approvals[0].ID)
		assert.Equal(t, approval.RequesterPulsePatrol, resp.Approvals[0].RequestedBy)
		assert.Equal(t, 1, resp.Stats["pending"])
	})

	t.Run("HandleListApprovalsWithoutStoreReturnsEmptyCollections", func(t *testing.T) {
		approval.SetStore(nil)
		t.Cleanup(func() { approval.SetStore(approvalStore) })

		req := newLoopbackRequest(http.MethodGet, "/api/ai/approvals", nil)
		rec := httptest.NewRecorder()
		handler.HandleListApprovals(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Approvals []approval.ApprovalRequest `json:"approvals"`
			Stats     map[string]int             `json:"stats"`
		}
		err := json.Unmarshal(rec.Body.Bytes(), &resp)
		require.NoError(t, err)
		require.NotNil(t, resp.Approvals)
		require.Len(t, resp.Approvals, 0)
		assert.Equal(t, 0, resp.Stats["pending"])
		assert.Equal(t, 0, resp.Stats["executions"])
	})

	t.Run("HandleApproveCommand", func(t *testing.T) {
		req := newLoopbackRequest(http.MethodPost, "/api/ai/approvals/"+appID+"/approve", nil)
		rec := httptest.NewRecorder()
		handler.HandleApproveCommand(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		app, _ := approvalStore.GetApproval(appID)
		assert.Equal(t, approval.StatusApproved, app.Status)
	})

	t.Run("HandleDenyCommand", func(t *testing.T) {
		appID2 := "app-456"
		_ = approvalStore.CreateApproval(&approval.ApprovalRequest{
			ID:      appID2,
			Command: "rm -rf /",
			Status:  approval.StatusPending,
		})

		body, _ := json.Marshal(map[string]string{"reason": "too dangerous"})
		req := newLoopbackRequest(http.MethodPost, "/api/ai/approvals/"+appID2+"/deny", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleDenyCommand(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		app, _ := approvalStore.GetApproval(appID2)
		assert.Equal(t, approval.StatusDenied, app.Status)
		assert.Equal(t, "too dangerous", app.DenyReason)
	})

	t.Run("HandleDenyCommand_RecordsRejectedInvestigationOutcome", func(t *testing.T) {
		findingID := "finding-denied-fix"
		handler.SetStateProvider(&MockStateProvider{})
		patrol := handler.defaultAIService.GetPatrolService()
		require.NotNil(t, patrol)
		patrol.GetFindings().Add(&ai.Finding{
			ID:                   findingID,
			ResourceID:           "vm:100",
			ResourceName:         "web-100",
			ResourceType:         "vm",
			Severity:             ai.FindingSeverityWarning,
			Category:             ai.FindingCategoryPerformance,
			Title:                "High CPU",
			Description:          "CPU stayed high.",
			InvestigationStatus:  string(ai.InvestigationStatusCompleted),
			InvestigationOutcome: string(ai.InvestigationOutcomeFixQueued),
		})
		appIDRejected := "app-investigation-deny"
		_ = approvalStore.CreateApproval(&approval.ApprovalRequest{
			ID:         appIDRejected,
			ToolID:     "investigation_fix",
			Command:    "systemctl restart workload.service",
			TargetType: "investigation",
			TargetID:   findingID,
			TargetName: "web-100",
			Context:    "Automated fix from patrol investigation: restart workload",
			Status:     approval.StatusPending,
		})

		body, _ := json.Marshal(map[string]string{"reason": "outside maintenance"})
		req := newLoopbackRequest(http.MethodPost, "/api/ai/approvals/"+appIDRejected+"/deny", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleDenyCommand(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		updated := patrol.GetFindings().Get(findingID)
		require.NotNil(t, updated)
		assert.Equal(t, string(ai.InvestigationOutcomeFixRejected), updated.InvestigationOutcome)
		assert.Equal(t, string(ai.FindingLoopStateNeedsAttention), updated.LoopState)
	})

	t.Run("HandleApproveCommand_AcceptsRelayMobileScope", func(t *testing.T) {
		appID3 := "app-789"
		_ = approvalStore.CreateApproval(&approval.ApprovalRequest{
			ID:      appID3,
			Command: "pwd",
			Status:  approval.StatusPending,
		})

		req := newLoopbackRequest(http.MethodPost, "/api/ai/approvals/"+appID3+"/approve", nil)
		record := config.APITokenRecord{ID: "relay-mobile-approve", Scopes: []string{config.ScopeRelayMobileAccess}}
		attachAPITokenRecord(req, &record)
		rec := httptest.NewRecorder()
		handler.HandleApproveCommand(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		app, _ := approvalStore.GetApproval(appID3)
		assert.Equal(t, approval.StatusApproved, app.Status)
	})

	t.Run("HandleDenyCommand_AcceptsRelayMobileScope", func(t *testing.T) {
		appID4 := "app-999"
		_ = approvalStore.CreateApproval(&approval.ApprovalRequest{
			ID:      appID4,
			Command: "rm -rf /tmp",
			Status:  approval.StatusPending,
		})

		body, _ := json.Marshal(map[string]string{"reason": "not now"})
		req := newLoopbackRequest(http.MethodPost, "/api/ai/approvals/"+appID4+"/deny", bytes.NewReader(body))
		record := config.APITokenRecord{ID: "relay-mobile-deny", Scopes: []string{config.ScopeRelayMobileAccess}}
		attachAPITokenRecord(req, &record)
		rec := httptest.NewRecorder()
		handler.HandleDenyCommand(rec, req)

		assert.Equal(t, http.StatusOK, rec.Code)
		app, _ := approvalStore.GetApproval(appID4)
		assert.Equal(t, approval.StatusDenied, app.Status)
		assert.Equal(t, "not now", app.DenyReason)
	})
}

func TestAISettingsHandler_Approvals_RejectCrossOrgAccess(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	store, err := approval.NewStore(approval.StoreConfig{
		DataDir:            tmp,
		DisablePersistence: true,
	})
	require.NoError(t, err)

	prevStore := approval.GetStore()
	t.Cleanup(func() { approval.SetStore(prevStore) })
	approval.SetStore(store)

	withOrg := func(req *http.Request, orgID string) *http.Request {
		ctx := context.WithValue(req.Context(), OrgIDContextKey, orgID)
		return req.WithContext(ctx)
	}

	require.NoError(t, store.CreateApproval(&approval.ApprovalRequest{
		ID:      "cross-org-get",
		OrgID:   "org-a",
		Command: "ls -la",
	}))

	getReq := withOrg(newLoopbackRequest(http.MethodGet, "/api/ai/approvals/cross-org-get", nil), "org-b")
	getRec := httptest.NewRecorder()
	handler.HandleGetApproval(getRec, getReq)
	require.Equal(t, http.StatusNotFound, getRec.Code)

	require.NoError(t, store.CreateApproval(&approval.ApprovalRequest{
		ID:      "cross-org-approve",
		OrgID:   "org-a",
		Command: "uptime",
	}))

	approveReq := withOrg(newLoopbackRequest(http.MethodPost, "/api/ai/approvals/cross-org-approve/approve", nil), "org-b")
	approveRec := httptest.NewRecorder()
	handler.HandleApproveCommand(approveRec, approveReq)
	require.Equal(t, http.StatusNotFound, approveRec.Code)
	approveApp, ok := store.GetApproval("cross-org-approve")
	require.True(t, ok)
	require.Equal(t, approval.StatusPending, approveApp.Status)

	require.NoError(t, store.CreateApproval(&approval.ApprovalRequest{
		ID:      "cross-org-deny",
		OrgID:   "org-a",
		Command: "rm -rf /tmp",
	}))

	denyReq := withOrg(
		newLoopbackRequest(http.MethodPost, "/api/ai/approvals/cross-org-deny/deny", bytes.NewReader([]byte(`{"reason":"no"}`))),
		"org-b",
	)
	denyRec := httptest.NewRecorder()
	handler.HandleDenyCommand(denyRec, denyReq)
	require.Equal(t, http.StatusNotFound, denyRec.Code)
	denyApp, ok := store.GetApproval("cross-org-deny")
	require.True(t, ok)
	require.Equal(t, approval.StatusPending, denyApp.Status)
}

// ========================================
// aiSettingsUpdateRequiresPatrolPreflight tests
// ========================================

func TestAISettingsUpdateRequiresPatrolPreflight(t *testing.T) {
	t.Parallel()

	enabled := func(model, key string) *config.AIConfig {
		return &config.AIConfig{
			Enabled:        true,
			PatrolModel:    model,
			DeepSeekAPIKey: key,
		}
	}
	disabled := func() *config.AIConfig {
		return &config.AIConfig{Enabled: false, PatrolModel: "deepseek:deepseek-v4-flash"}
	}

	cases := []struct {
		name string
		old  *config.AIConfig
		new  *config.AIConfig
		want bool
	}{
		{
			name: "nil new → skip",
			new:  nil,
			want: false,
		},
		{
			name: "new disabled → skip",
			old:  enabled("deepseek:deepseek-v4-flash", "sk-old"),
			new:  disabled(),
			want: false,
		},
		{
			name: "new enabled with no patrol model → skip",
			new:  &config.AIConfig{Enabled: true, PatrolModel: ""},
			want: false,
		},
		{
			name: "first save (no prior config) → trigger",
			old:  nil,
			new:  enabled("deepseek:deepseek-v4-flash", "sk-new"),
			want: true,
		},
		{
			// Same predicate also drives the startup-seed path in
			// NewAISettingsHandler — passing nil for the prior config
			// represents "no in-memory cache yet, just booted." When
			// the loaded config has assistant + Patrol model, we should
			// preflight to populate the cache before the first
			// /api/settings/ai poll arrives so the UI's "last verified"
			// indicator is not blank after every restart.
			name: "startup seed (no prior cache, assistant enabled with patrol model) → trigger",
			old:  nil,
			new:  enabled("deepseek:deepseek-v4-flash", "sk-loaded-from-disk"),
			want: true,
		},
		{
			// Startup-seed must NOT fire when assistant is disabled —
			// otherwise we'd write a misleading "Pulse Assistant is not
			// enabled" entry into the cache for an operator who simply
			// hasn't enabled assistant yet.
			name: "startup seed when assistant disabled → skip",
			old:  nil,
			new:  &config.AIConfig{Enabled: false, PatrolModel: "deepseek:deepseek-v4-flash"},
			want: false,
		},
		{
			name: "assistant just enabled → trigger",
			old:  &config.AIConfig{Enabled: false, PatrolModel: "deepseek:deepseek-v4-flash", DeepSeekAPIKey: "sk-same"},
			new:  enabled("deepseek:deepseek-v4-flash", "sk-same"),
			want: true,
		},
		{
			name: "patrol model changed → trigger",
			old:  enabled("deepseek:deepseek-v4-flash", "sk-same"),
			new:  enabled("deepseek:deepseek-v4-pro", "sk-same"),
			want: true,
		},
		{
			name: "API key for patrol model's provider changed → trigger",
			old:  enabled("deepseek:deepseek-v4-flash", "sk-old"),
			new:  enabled("deepseek:deepseek-v4-flash", "sk-new"),
			want: true,
		},
		{
			name: "nothing relevant changed → skip",
			old:  enabled("deepseek:deepseek-v4-flash", "sk-same"),
			new:  enabled("deepseek:deepseek-v4-flash", "sk-same"),
			want: false,
		},
		{
			name: "unrelated provider key changed → skip",
			old: &config.AIConfig{
				Enabled:        true,
				PatrolModel:    "deepseek:deepseek-v4-flash",
				DeepSeekAPIKey: "sk-same",
				OpenAIAPIKey:   "sk-openai-old",
			},
			new: &config.AIConfig{
				Enabled:        true,
				PatrolModel:    "deepseek:deepseek-v4-flash",
				DeepSeekAPIKey: "sk-same",
				OpenAIAPIKey:   "sk-openai-new",
			},
			want: false,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := aiSettingsUpdateRequiresPatrolPreflight(tc.old, tc.new)
			if got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// ========================================
// formatPatrolPreflightAge tests
// ========================================

func TestFormatPatrolPreflightAge(t *testing.T) {
	t.Parallel()

	cases := []struct {
		age  time.Duration
		want string
	}{
		{age: 0, want: "just now"},
		{age: 30 * time.Second, want: "just now"},
		{age: 59 * time.Second, want: "just now"},
		{age: 1 * time.Minute, want: "1m ago"},
		{age: 5 * time.Minute, want: "5m ago"},
		{age: 59 * time.Minute, want: "59m ago"},
		{age: 1 * time.Hour, want: "1h ago"},
		{age: 12 * time.Hour, want: "12h ago"},
		{age: 23 * time.Hour, want: "23h ago"},
		{age: 24 * time.Hour, want: "1d ago"},
		{age: 72 * time.Hour, want: "3d ago"},
	}
	for _, tc := range cases {
		got := formatPatrolPreflightAge(tc.age)
		if got != tc.want {
			t.Errorf("formatPatrolPreflightAge(%v) = %q, want %q", tc.age, got, tc.want)
		}
	}
}

// ========================================
// HandlePatrolPreflight tests
// ========================================

func TestAISettingsHandler_PatrolPreflight_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodGet, "/api/ai/patrol/preflight", nil)
	rec := httptest.NewRecorder()
	handler.HandlePatrolPreflight(rec, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestAISettingsHandler_PatrolPreflight_AssistantDisabled(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = false
	if err := persistence.SaveAIConfig(*aiCfg); err != nil {
		t.Fatalf("SaveAIConfig: %v", err)
	}

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/preflight", nil)
	rec := httptest.NewRecorder()
	handler.HandlePatrolPreflight(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success          bool   `json:"success"`
		Cause            string `json:"cause"`
		Message          string `json:"message"`
		ToolCallObserved bool   `json:"tool_call_observed"`
		DurationMs       int64  `json:"duration_ms"`
		Action           string `json:"action"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.False(t, resp.ToolCallObserved)
	assert.Equal(t, string(ai.PatrolFailureCauseAssistantDisabled), resp.Cause)
	assert.Equal(t, "open_provider_settings", resp.Action)
}

func TestAISettingsHandler_PatrolPreflight_RejectsInvalidProviderName(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/preflight",
		bytes.NewReader([]byte(`{"provider":"../etc/passwd"}`)))
	rec := httptest.NewRecorder()
	handler.HandlePatrolPreflight(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestAISettingsHandler_PatrolModelReadiness_MethodNotAllowed(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, config.NewConfigPersistence(tmp), nil)
	req := newLoopbackRequest(http.MethodGet, "/api/ai/patrol/readiness", nil)
	rec := httptest.NewRecorder()
	handler.HandlePatrolModelReadiness(rec, req)

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

func TestAISettingsHandler_PatrolModelReadiness_AssistantDisabledReturnsDimensionedResult(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	aiCfg := config.NewDefaultAIConfig()
	aiCfg.Enabled = false
	require.NoError(t, persistence.SaveAIConfig(*aiCfg))
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)

	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/readiness", nil)
	rec := httptest.NewRecorder()
	handler.HandlePatrolModelReadiness(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var response PatrolModelReadinessSnapshot
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
	require.NotNil(t, response.PatrolModelReadinessResult)
	assert.False(t, response.Success)
	assert.Equal(t, ai.PatrolModelReadinessProbeVersion, response.ProbeVersion)
	assert.Equal(t, ai.PatrolFailureCauseAssistantDisabled, response.Cause)
	assert.Equal(t, ai.PatrolModelReadinessNotAssessed, response.Dimensions.ToolProtocol.Status)
	assert.Equal(t, ai.PatrolModeNotAssessed, response.Modes.Assisted.Status)
	assert.NotZero(t, response.RecordedAtUnix)
}

func TestAISettingsHandler_PatrolModelReadiness_RejectsInvalidProviderName(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, config.NewConfigPersistence(tmp), nil)
	req := newLoopbackRequest(http.MethodPost, "/api/ai/patrol/readiness",
		bytes.NewReader([]byte(`{"provider":"../etc/passwd"}`)))
	rec := httptest.NewRecorder()
	handler.HandlePatrolModelReadiness(rec, req)

	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestPatrolModelReadinessBudgetScalesWithRequestTimeout(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 2*time.Minute, patrolModelReadinessBudget(nil))
	// A short configured timeout keeps the two-minute floor.
	assert.Equal(t, 2*time.Minute, patrolModelReadinessBudget(&config.AIConfig{RequestTimeoutSeconds: 10}))
	// Four streaming turns at the configured timeout plus slack: slow local
	// runtimes get the per-request patience the operator already granted
	// instead of being cut off by a fixed envelope (#1571).
	assert.Equal(t, 4*600*time.Second+time.Minute, patrolModelReadinessBudget(&config.AIConfig{RequestTimeoutSeconds: 600}))
}

// The adapters share base message fields but have distinct tool-call contracts.
// Orchestrator turns project provider arguments. Product history retains the
// observed result through the canonical result-bearing transcript type.
func TestOrchestratorAndChatAdaptersMapTheirMessageContracts(t *testing.T) {
	for _, tc := range []struct {
		file     string
		fn       string
		label    string
		required []string
	}{
		{
			file:  "ai_handlers.go",
			fn:    "func (a *orchestratorChatAdapter) GetMessages(",
			label: "orchestratorChatAdapter.GetMessages",
			required: []string{
				"ID:",
				"Role:",
				"Content:",
				"ReasoningContent:",
				"Timestamp:",
				"aicontracts.OrchestratorToolCallInfoFromProvider(tc.ProviderToolCall())",
				"aicontracts.OrchestratorToolResultInfoFromProvider(*msg.ToolResult)",
				".NormalizeCollections()",
			},
		},
		{
			file:  "chat_service_adapter.go",
			fn:    "func adaptChatMessage(",
			label: "adaptChatMessage",
			required: []string{
				"ID:",
				"Role:",
				"Content:",
				"ReasoningContent:",
				"Timestamp:",
				"tc.NormalizeCollections()",
				"toolResult := *m.ToolResult",
				".NormalizeCollections()",
			},
		},
	} {
		source, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatalf("read %s: %v", tc.file, err)
		}
		text := string(source)
		start := strings.Index(text, tc.fn)
		if start < 0 {
			t.Fatalf("%s must define %q", tc.file, tc.fn)
		}
		end := strings.Index(text[start:], "\nfunc ")
		if end < 0 {
			end = len(text) - start
		}
		body := text[start : start+end]
		for _, required := range tc.required {
			if !strings.Contains(body, required) {
				t.Errorf("%s %s must map %q — keep the adapter mirror in sync", tc.file, tc.label, required)
			}
		}
	}

	chatAdapter, err := os.ReadFile("chat_service_adapter.go")
	if err != nil {
		t.Fatalf("read chat_service_adapter.go: %v", err)
	}
	if !strings.Contains(string(chatAdapter), "result[i] = adaptChatMessage(m)") {
		t.Error("chatServiceAdapter.GetMessages must route through adaptChatMessage")
	}
}

func TestAssistantSettingsProjectionAndUnrelatedSave(t *testing.T) {
	for _, level := range []string{config.ControlLevelReadOnly, config.ControlLevelControlled, config.ControlLevelAutonomous, "suggest", "unknown"} {
		for _, licensed := range []bool{false, true} {
			name := level + map[bool]string{true: "/entitled", false: "/unentitled"}[licensed]
			t.Run(name, func(t *testing.T) {
				tmp := t.TempDir()
				persistence := config.NewConfigPersistence(tmp)
				cfg := config.NewDefaultAIConfig()
				cfg.ControlLevel = level
				cfg.PatrolAutonomyLevel = config.PatrolAutonomyFull
				cfg.PatrolActionEmergencyStop = true
				cfg.PatrolAutoFix = true
				require.NoError(t, persistence.SaveAIConfig(*cfg))
				handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
				handler.defaultAIService.SetLicenseChecker(stubLicenseChecker{allow: licensed})
				refreshes := 0
				handler.SetOnControlSettingsChange(func() { refreshes++ })
				want := config.ControlLevelReadOnly
				if level == config.ControlLevelControlled || level == config.ControlLevelAutonomous || level == "suggest" {
					want = config.ControlLevelControlled
				}
				for _, method := range []string{http.MethodGet, http.MethodPut} {
					rec := httptest.NewRecorder()
					if method == http.MethodGet {
						handler.HandleGetAISettings(rec, newLoopbackRequest(method, "/api/settings/ai", nil))
					} else {
						handler.HandleUpdateAISettings(rec, newLoopbackRequest(method, "/api/settings/ai/update", bytes.NewBufferString(`{"request_timeout_seconds":120}`)))
					}
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					var response AISettingsResponse
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
					require.Equal(t, want, response.ControlLevel, "interactive response must not advertise execution authority")
					persisted, err := persistence.LoadAIConfig()
					require.NoError(t, err)
					wantStored := level
					if level == "suggest" {
						wantStored = config.ControlLevelControlled
					}
					require.Equal(t, wantStored, persisted.ControlLevel, "unrelated save must preserve preference")
					require.Equal(t, config.PatrolAutonomyFull, persisted.PatrolAutonomyLevel)
					require.True(t, persisted.PatrolActionEmergencyStop)
					require.True(t, persisted.PatrolAutoFix)
					require.Zero(t, refreshes)
				}
			})
		}
	}
}

func TestAssistantLegacyClientUpdateKeepsEntitlementAndPreference(t *testing.T) {
	for _, licensed := range []bool{false, true} {
		t.Run(map[bool]string{true: "entitled", false: "unentitled"}[licensed], func(t *testing.T) {
			tmp := t.TempDir()
			persistence := config.NewConfigPersistence(tmp)
			cfg := config.NewDefaultAIConfig()
			cfg.ControlLevel = config.ControlLevelReadOnly
			cfg.PatrolAutonomyLevel = config.PatrolAutonomyMonitor
			require.NoError(t, persistence.SaveAIConfig(*cfg))
			handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
			handler.defaultAIService.SetLicenseChecker(stubLicenseChecker{allow: licensed})
			rec := httptest.NewRecorder()
			handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewBufferString(`{"control_level":"autonomous"}`)))
			if licensed {
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				var response AISettingsResponse
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
				require.Equal(t, config.ControlLevelControlled, response.ControlLevel)
			} else {
				require.Equal(t, http.StatusPaymentRequired, rec.Code, rec.Body.String())
			}
			persisted, err := persistence.LoadAIConfig()
			require.NoError(t, err)
			want := config.ControlLevelReadOnly
			if licensed {
				want = config.ControlLevelAutonomous
			}
			require.Equal(t, want, persisted.ControlLevel)
			require.Equal(t, config.PatrolAutonomyMonitor, persisted.PatrolAutonomyLevel)
		})
	}
}

func TestAssistantProjectedModeEchoPreservesLegacyPolicy(t *testing.T) {
	for _, licensed := range []bool{false, true} {
		t.Run(map[bool]string{true: "entitled", false: "unentitled"}[licensed], func(t *testing.T) {
			tmp := t.TempDir()
			persistence := config.NewConfigPersistence(tmp)
			cfg := config.NewDefaultAIConfig()
			cfg.ControlLevel = config.ControlLevelAutonomous
			cfg.PatrolAutonomyLevel = config.PatrolAutonomyFull
			cfg.PatrolActionEmergencyStop = true
			require.NoError(t, persistence.SaveAIConfig(*cfg))
			handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
			handler.defaultAIService.SetLicenseChecker(stubLicenseChecker{allow: licensed})
			get := httptest.NewRecorder()
			handler.HandleGetAISettings(get, newLoopbackRequest(http.MethodGet, "/api/settings/ai", nil))
			require.Equal(t, http.StatusOK, get.Code)
			var response AISettingsResponse
			require.NoError(t, json.Unmarshal(get.Body.Bytes(), &response))
			require.Equal(t, config.ControlLevelControlled, response.ControlLevel)
			body, err := json.Marshal(AISettingsUpdateRequest{ControlLevel: &response.ControlLevel, RequestTimeoutSeconds: ptr(120)})
			require.NoError(t, err)
			rec := httptest.NewRecorder()
			handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body)))
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			persisted, err := persistence.LoadAIConfig()
			require.NoError(t, err)
			require.Equal(t, config.ControlLevelAutonomous, persisted.ControlLevel, "a mode echo must not change legacy command admission")
			require.Equal(t, licensed, handler.defaultAIService.IsAutonomous(), "legacy entitlement/approval selection is unchanged")
			require.Equal(t, 120, persisted.RequestTimeoutSeconds)
			require.Equal(t, config.PatrolAutonomyFull, persisted.PatrolAutonomyLevel)
			require.True(t, persisted.PatrolActionEmergencyStop)
			// Explicit opt-out and a later opt-in remain real mode changes.
			for _, level := range []string{config.ControlLevelReadOnly, config.ControlLevelControlled} {
				rec = httptest.NewRecorder()
				handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewBufferString(`{"control_level":"`+level+`"}`)))
				require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
				persisted, err = persistence.LoadAIConfig()
				require.NoError(t, err)
				require.Equal(t, level, persisted.ControlLevel)
				require.False(t, handler.defaultAIService.IsAutonomous())
			}
		})
	}
}

// approvalOrgBoundaryFixture uses only inert approvals: approving changes the
// decision record, never dispatches a command. The endpoint stub counts the
// separate investigation delegation boundary.
func approvalOrgBoundaryFixture(t *testing.T) (*AISettingsHandler, *approval.Store, []*approval.ApprovalRequest) {
	t.Helper()
	store, err := approval.NewStore(approval.StoreConfig{DataDir: t.TempDir(), DisablePersistence: true})
	require.NoError(t, err)
	previous := approval.GetStore()
	t.Cleanup(func() { approval.SetStore(previous) })
	approval.SetStore(store)
	handler := &AISettingsHandler{defaultConfig: &config.Config{}}
	items := []*approval.ApprovalRequest{
		{ID: "fixture-default", OrgID: "default"},
		{ID: "fixture-legacy"},
		{ID: "fixture-tenant", OrgID: "org-a"},
		{ID: "fixture-opaque", OrgID: "opaque/é:key with space"},
		{ID: "fixture-investigation", OrgID: "default", ToolID: "investigation_fix"},
	}
	for _, item := range items {
		item.Command = "printf fixture-boundary"
		item.TargetType, item.TargetID = "agent", "fixture-host"
		item.Context = "Fixture approval review"
		item.ExpiresAt = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)
		require.NoError(t, store.CreateApproval(item))
	}
	return handler, store, items
}

func TestAIApprovalHandlersRejectRewrittenRequestOrg(t *testing.T) {
	for _, org := range []struct{ name, value string }{
		{"blank", ""}, {"ascii whitespace", " \t\r\n"}, {"unicode whitespace", "\u00a0\u2003"},
		{"default prefix", " default"}, {"default suffix", "default "},
		{"tenant suffix", "org-a\t"}, {"opaque prefix", "\u2003opaque/é:key with space"},
		{"opaque suffix", "opaque/é:key with space\u3000"},
	} {
		for _, ready := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/store=%t", org.name, ready), func(t *testing.T) {
				handler, store, items := approvalOrgBoundaryFixture(t)
				readSavedItems := func() []*approval.ApprovalRequest {
					saved := make([]*approval.ApprovalRequest, 0, len(items))
					for _, item := range items {
						current, ok := store.GetApproval(item.ID)
						require.True(t, ok)
						saved = append(saved, current)
					}
					return saved
				}
				delegate := &testAIAutoFixEndpoints{}
				handler.SetAIAutoFixEndpoints(delegate)
				if !ready {
					approval.SetStore(nil)
				}
				before, err := json.Marshal(readSavedItems())
				require.NoError(t, err)
				for _, route := range []struct {
					name, method, path string
					call               func(http.ResponseWriter, *http.Request)
				}{
					{"list", http.MethodGet, "/api/ai/approvals", handler.HandleListApprovals},
					{"detail", http.MethodGet, "/api/ai/approvals/fixture-default", handler.HandleGetApproval},
					{"approve", http.MethodPost, "/api/ai/approvals/fixture-default/approve", handler.HandleApproveCommand},
					{"deny", http.MethodPost, "/api/ai/approvals/fixture-default/deny", handler.HandleDenyCommand},
					{"investigation", http.MethodPost, "/api/ai/approvals/fixture-investigation/approve", handler.HandleApproveCommand},
				} {
					t.Run(route.name, func(t *testing.T) {
						req := newLoopbackRequest(route.method, route.path, strings.NewReader(`{"reason":"fixture"}`))
						req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, org.value))
						rec := httptest.NewRecorder()
						route.call(rec, req)
						assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
						var response struct {
							Code string `json:"code"`
						}
						require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &response))
						assert.Equal(t, "organization_unavailable", response.Code)
						for _, private := range []string{"fixture-default", "fixture-boundary", "org-a", "opaque/", "fixture-host"} {
							assert.NotContains(t, rec.Body.String(), private)
						}
						after, err := json.Marshal(readSavedItems())
						require.NoError(t, err)
						assert.Equal(t, string(before), string(after), "damaged request identity changed saved decisions")
						assert.Zero(t, delegate.approveFixCalls, "damaged identity reached investigation dispatch")
					})
				}
			})
		}
	}
}

func TestAIApprovalHandlersPreserveExactRequestOrg(t *testing.T) {
	for _, tc := range []struct {
		name, org, id string
		present       bool
	}{
		{"absent historical default", "", "fixture-default", false},
		{"explicit default", "default", "fixture-default", true},
		{"legacy record", "default", "fixture-legacy", true},
		{"tenant", "org-a", "fixture-tenant", true},
		{"opaque tenant", "opaque/é:key with space", "fixture-opaque", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler, store, _ := approvalOrgBoundaryFixture(t)
			request := func(method, path string, call http.HandlerFunc) *httptest.ResponseRecorder {
				req := newLoopbackRequest(method, path, strings.NewReader(`{"reason":"fixture"}`))
				if tc.present {
					req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, tc.org))
				}
				rec := httptest.NewRecorder()
				call(rec, req)
				return rec
			}
			rec := request(http.MethodGet, "/api/ai/approvals", handler.HandleListApprovals)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var list struct {
				Approvals []*approval.ApprovalRequest `json:"approvals"`
				Stats     map[string]int              `json:"stats"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
			wantIDs := []string{"fixture-default", "fixture-legacy", "fixture-investigation"}
			if tc.org == "org-a" {
				wantIDs = []string{"fixture-tenant"}
			}
			if tc.org == "opaque/é:key with space" {
				wantIDs = []string{"fixture-opaque"}
			}
			gotIDs := []string{}
			for _, item := range list.Approvals {
				gotIDs = append(gotIDs, item.ID)
			}
			require.ElementsMatch(t, wantIDs, gotIDs)
			assert.Equal(t, len(wantIDs), list.Stats["pending"])
			t.Logf("APPROVAL_READ_BODY %s list %s", tc.name, strings.TrimSpace(rec.Body.String()))
			rec = request(http.MethodGet, "/api/ai/approvals/"+tc.id, handler.HandleGetApproval)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			item, ok := store.GetApproval(tc.id)
			require.True(t, ok)
			encoded, err := json.Marshal(item)
			require.NoError(t, err)
			assert.JSONEq(t, string(encoded), rec.Body.String())
			t.Logf("APPROVAL_READ_BODY %s detail %s", tc.name, strings.TrimSpace(rec.Body.String()))
			for _, decision := range []struct {
				suffix string
				status approval.ApprovalStatus
			}{
				{"approve", approval.StatusApproved},
				{"deny", approval.StatusDenied},
			} {
				t.Run(decision.suffix, func(t *testing.T) {
					// Independent decisions start from a fresh fixture, not by
					// mutating a previously returned approval snapshot.
					freshHandler, freshStore, _ := approvalOrgBoundaryFixture(t)
					call := freshHandler.HandleApproveCommand
					if decision.suffix == "deny" {
						call = freshHandler.HandleDenyCommand
					}
					rec := request(http.MethodPost, "/api/ai/approvals/"+tc.id+"/"+decision.suffix, call)
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					current, ok := freshStore.GetApproval(tc.id)
					require.True(t, ok)
					assert.Equal(t, decision.status, current.Status)
					assert.False(t, current.Consumed)
				})
			}
		})
	}
}

func TestAIApprovalHandlersRequestOrgRecoveryAndNoStoreCompatibility(t *testing.T) {
	handler, store, _ := approvalOrgBoundaryFixture(t)
	for _, tc := range []struct {
		name  string
		org   *string
		ready bool
		want  int
	}{
		{"unknown is not empty", approvalOrgString(""), false, http.StatusServiceUnavailable},
		{"absent historical default without store", nil, false, http.StatusOK},
		{"explicit default without store", approvalOrgString("default"), false, http.StatusOK},
		{"tenant without store", approvalOrgString("org-a"), false, http.StatusOK},
		{"unknown with store", approvalOrgString(""), true, http.StatusServiceUnavailable},
		{"recovered default", approvalOrgString("default"), true, http.StatusOK},
		{"damaged tenant", approvalOrgString("org-a "), true, http.StatusServiceUnavailable},
		{"recovered tenant", approvalOrgString("org-a"), true, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			approval.SetStore(nil)
			if tc.ready {
				approval.SetStore(store)
			}
			req := newLoopbackRequest(http.MethodGet, "/api/ai/approvals", nil)
			if tc.org != nil {
				req = req.WithContext(context.WithValue(req.Context(), OrgIDContextKey, *tc.org))
			}
			rec := httptest.NewRecorder()
			handler.HandleListApprovals(rec, req)
			require.Equal(t, tc.want, rec.Code, rec.Body.String())
			if tc.want == http.StatusOK && !tc.ready {
				assert.JSONEq(t, `{"approvals":[],"stats":{"pending":0,"approved":0,"denied":0,"expired":0,"executions":0}}`, rec.Body.String())
			}
			if tc.want == http.StatusOK && tc.ready {
				assert.Contains(t, rec.Body.String(), "fixture-")
			}
		})
	}
}

func approvalOrgString(value string) *string { return &value }

package api

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/actionlifecycle"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

// runTogether starts all functions at once and waits for them.
func runTogether(fns ...func()) {
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn()
		}()
	}
	close(start)
	wg.Wait()
}

func serveJSON(t *testing.T, handler http.HandlerFunc, method, path, body string) {
	rec := httptest.NewRecorder()
	handler(rec, newLoopbackRequest(method, path, strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Errorf("%s %s: %d %s", method, path, rec.Code, rec.Body)
	}
}

// Turning the assistant on asks the provider for its models, which can take
// many seconds. Settings saved during that time must survive.
func TestAISettingsSaveKeepsSettingsSavedWhileAProviderAnswered(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)

	var once sync.Once
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() {
			serveJSON(t, handler.HandleUpdateAISettings, http.MethodPut, "/api/settings/ai/update",
				`{"cost_budget_usd_30d":25,"custom_context":"two sites"}`)
		})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"name":"llama3.1:8b","model":"llama3.1:8b"}]}`)
	}))
	defer provider.Close()

	serveJSON(t, handler.HandleUpdateAISettings, http.MethodPut, "/api/settings/ai/update",
		fmt.Sprintf(`{"enabled":true,"ollama_base_url":%q}`, provider.URL))

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.True(t, saved.Enabled)
	require.Equal(t, provider.URL, saved.OllamaBaseURL)
	require.Equal(t, 25.0, saved.CostBudgetUSD30d)
	require.Equal(t, "two sites", saved.CustomContext)
}

// Signing out of ChatGPT leaves no model selected, so the reload after it asks
// the remaining provider for one. Settings saved during that wait must stay in
// use, not only in the file.
func TestAISettingsSavedDuringAReloadStayInUse(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	var handler *AISettingsHandler
	var asked atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.CompareAndSwap(false, true) {
			serveJSON(t, handler.HandleUpdateAISettings, http.MethodPut, "/api/settings/ai/update",
				`{"custom_context":"two sites","cost_budget_usd_30d":25}`)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"models":[{"name":"llama3.1:8b","model":"llama3.1:8b"}]}`)
	}))
	defer provider.Close()

	initial := config.NewDefaultAIConfig()
	initial.Enabled = true
	initial.OllamaBaseURL = provider.URL
	initial.ChatGPTConnected = true
	initial.Model = config.DefaultModelForProvider(config.AIProviderChatGPT)
	require.NoError(t, persistence.SaveAIConfig(*initial))
	handler = newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)

	serveJSON(t, handler.HandleChatGPTSignOut, http.MethodPost, "/api/ai/chatgpt/sign-out", "")

	inUse := handler.GetAIService(context.Background()).GetConfig()
	require.False(t, inUse.ChatGPTConnected)
	require.Equal(t, "two sites", inUse.CustomContext)
	require.Equal(t, 25.0, inUse.CostBudgetUSD30d)
}

// Every writer of the AI settings file changes its own part of it, so all of the
// changes must be there afterwards, whatever order they ran in.
func TestAISettingsWritersKeepEachOthersChanges(t *testing.T) {
	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)
	handler.SetPolicyMutationCoordinator((&actionlifecycle.Service{}).WithPolicyMutation)
	initial := config.NewDefaultAIConfig()
	initial.AuthMethod = config.AuthMethodOAuth
	initial.OAuthAccessToken = "old-token"
	require.NoError(t, persistence.SaveAIConfig(*initial))

	save := func(body string) func() {
		return func() {
			serveJSON(t, handler.HandleUpdateAISettings, http.MethodPut, "/api/settings/ai/update", body)
		}
	}
	runTogether(
		save(`{"custom_context":"two sites"}`),
		save(`{"cost_budget_usd_30d":25}`),
		save(`{"chat_model":"ollama:chat"}`),
		save(`{"patrol_model":"ollama:patrol"}`),
		func() {
			serveJSON(t, handler.HandleOAuthDisconnect, http.MethodPost, "/api/ai/oauth/disconnect", "")
		},
		func() {
			err := handler.mutatePatrolAutopilotConfig(context.Background(), func(cfg *config.AIConfig, _ unifiedresources.PatrolAutopilotServerPolicy) (bool, error) {
				cfg.PatrolActionEmergencyStop = true
				return true, nil
			})
			if err != nil {
				t.Error(err)
			}
		},
	)

	saved, err := persistence.LoadAIConfig()
	require.NoError(t, err)
	require.Equal(t, "two sites", saved.CustomContext)
	require.Equal(t, 25.0, saved.CostBudgetUSD30d)
	require.Equal(t, "ollama:chat", saved.ChatModel)
	require.Equal(t, "ollama:patrol", saved.PatrolModel)
	require.Equal(t, config.AuthMethodAPIKey, saved.AuthMethod)
	require.Empty(t, saved.OAuthAccessToken)
	require.True(t, saved.PatrolActionEmergencyStop)
}

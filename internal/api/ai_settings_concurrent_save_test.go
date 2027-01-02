package api

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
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

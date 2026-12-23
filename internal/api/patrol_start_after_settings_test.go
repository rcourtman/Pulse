package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/monitoring"
	"github.com/stretchr/testify/require"
)

func savePatrolStartSettings(t *testing.T, router *Router, update AISettingsUpdateRequest) {
	t.Helper()
	body, err := json.Marshal(update)
	require.NoError(t, err)
	// The request ends as soon as it is answered. Patrol must not end with it.
	ctx, cancel := context.WithCancel(context.Background())
	req := newLoopbackRequest(http.MethodPut, "/api/settings/ai/update", bytes.NewReader(body)).WithContext(ctx)
	rec := httptest.NewRecorder()
	router.aiSettingsHandler.HandleUpdateAISettings(rec, req)
	cancel()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}

func patrolLoopStarted(t *testing.T, router *Router) bool {
	t.Helper()
	service := router.aiSettingsHandler.GetAIService(context.Background())
	require.NotNil(t, service)
	patrol := service.GetPatrolService()
	require.NotNil(t, patrol)
	return patrol.IsStarted()
}

func newPatrolStartRouter(t *testing.T, saved *config.AIConfig) *Router {
	t.Helper()
	dataDir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dataDir)
	if saved != nil {
		require.NoError(t, config.NewConfigPersistence(dataDir).SaveAIConfig(*saved))
	}
	cfg := &config.Config{DataPath: dataDir, ConfigPath: dataDir, PVEPollingInterval: 10 * time.Second}
	monitor, err := monitoring.New(cfg)
	require.NoError(t, err)
	t.Cleanup(monitor.Stop)
	router := newTestRouter(t, cfg, monitor, nil, nil, nil, "test")
	t.Cleanup(router.ShutdownAIIntelligence)
	router.StartPatrol(context.Background())
	return router
}

func TestPatrolStartsWhenAIIsFirstEnabled(t *testing.T) {
	router := newPatrolStartRouter(t, nil)
	require.False(t, patrolLoopStarted(t, router), "Patrol must not start before AI is set up")

	savePatrolStartSettings(t, router, AISettingsUpdateRequest{
		Enabled:       ptr(true),
		Model:         ptr("ollama:llama3"),
		OllamaBaseURL: ptr("http://127.0.0.1:9"),
		PatrolEnabled: ptr(true),
	})

	require.True(t, patrolLoopStarted(t, router), "enabling AI must start Patrol without a restart")
	require.NotNil(t, router.aiSettingsHandler.GetUnifiedStoreForOrg("default"), "Patrol started without its findings store")
}

func TestPatrolStartsWhenPatrolIsTurnedOnAfterStartup(t *testing.T) {
	saved := config.NewDefaultAIConfig()
	saved.Enabled = true
	saved.Model = "ollama:llama3"
	saved.OllamaBaseURL = "http://127.0.0.1:9"
	saved.PatrolEnabled = false
	router := newPatrolStartRouter(t, saved)
	require.False(t, patrolLoopStarted(t, router), "Patrol must stay off while it is disabled")
	store := router.aiSettingsHandler.GetUnifiedStoreForOrg("default")
	require.NotNil(t, store)

	savePatrolStartSettings(t, router, AISettingsUpdateRequest{PatrolEnabled: ptr(true)})

	require.True(t, patrolLoopStarted(t, router), "turning Patrol on must start it without a restart")
	require.Same(t, store, router.aiSettingsHandler.GetUnifiedStoreForOrg("default"), "starting the loop must not rebuild Patrol's stores")
}

func TestPatrolStaysOffWhenSettingsDoNotEnableIt(t *testing.T) {
	router := newPatrolStartRouter(t, nil)
	savePatrolStartSettings(t, router, AISettingsUpdateRequest{PatrolEnabled: ptr(true)})
	require.False(t, patrolLoopStarted(t, router))
}

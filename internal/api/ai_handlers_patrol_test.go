package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestAISettingsHandler_PatrolInterval_SpecificCheck(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)

	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// Step 1: Update settings to set patrol interval to 15 minutes explicitly
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			PatrolIntervalMinutes: ptr(15),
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

		// The API response should return 15 minutes, NOT 360 (6 hours)
		if resp.PatrolIntervalMinutes != 15 {
			t.Fatalf("expected PatrolIntervalMinutes=15, got %d. Did the migration logic override the user setting?", resp.PatrolIntervalMinutes)
		}

	}

	// Step 2: Verify persistence by fetching settings again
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

		if resp.PatrolIntervalMinutes != 15 {
			t.Fatalf("expected persisted PatrolIntervalMinutes=15, got %d", resp.PatrolIntervalMinutes)
		}
	}
}

func TestAISettingsHandler_PatrolEnabled_ResponseReflectsToggleImmediately(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	// First disable patrol explicitly.
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			PatrolEnabled: ptr(false),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("disable PUT status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("disable decode: %v", err)
		}
		if resp.PatrolEnabled {
			t.Fatalf("expected PatrolEnabled=false after disable, got true")
		}
	}

	// Then enable patrol; response must immediately reflect enabled=true.
	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			PatrolEnabled: ptr(true),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("enable PUT status = %d, body=%s", rec.Code, rec.Body.String())
		}
		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("enable decode: %v", err)
		}
		if !resp.PatrolEnabled {
			t.Fatalf("expected PatrolEnabled=true in update response, got false (would cause UI desync)")
		}
		if resp.PatrolIntervalMinutes <= 0 {
			t.Fatalf("expected patrol interval to be set when enabling, got %d", resp.PatrolIntervalMinutes)
		}
	}
}

func TestAISettingsHandler_PatrolTriggerSettings_SplitAndLegacyCompatibility(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	cfg := &config.Config{DataPath: tmp}
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(cfg, persistence, nil)

	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			PatrolAlertTriggersEnabled:   ptr(false),
			PatrolAnomalyTriggersEnabled: ptr(true),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("split PUT status = %d, body=%s", rec.Code, rec.Body.String())
		}

		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("split decode: %v", err)
		}
		if resp.PatrolAlertTriggersEnabled {
			t.Fatal("expected alert-triggered patrols to be disabled")
		}
		if !resp.PatrolAnomalyTriggersEnabled {
			t.Fatal("expected anomaly-triggered patrols to stay enabled")
		}
		if !resp.PatrolEventTriggersEnabled {
			t.Fatal("expected legacy aggregate toggle to remain true while one trigger source stays enabled")
		}
	}

	{
		body, _ := json.Marshal(AISettingsUpdateRequest{
			PatrolEventTriggersEnabled: ptr(false),
		})
		req := newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("legacy PUT status = %d, body=%s", rec.Code, rec.Body.String())
		}

		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("legacy decode: %v", err)
		}
		if resp.PatrolAlertTriggersEnabled || resp.PatrolAnomalyTriggersEnabled || resp.PatrolEventTriggersEnabled {
			t.Fatalf("expected legacy aggregate toggle to disable both scoped trigger sources, got %+v", resp)
		}
	}
}

func TestAISettingsHandler_PatrolManualOnly(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, config.NewConfigPersistence(tmp), nil)
	for _, step := range []struct {
		name    string
		body    string
		enabled bool
		minutes int
	}{
		{"manual only leaves Patrol on", `{"patrol_interval_minutes":0}`, true, 0},
		{"off", `{"patrol_enabled":false}`, false, 0},
		{"back on is still manual only", `{"patrol_enabled":true}`, true, 0},
		{"a schedule", `{"patrol_interval_minutes":60}`, true, 60},
		{"off is honoured next to a schedule", `{"patrol_interval_minutes":180,"patrol_enabled":false}`, false, 180},
	} {
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader([]byte(step.body))))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d, body=%s", step.name, rec.Code, rec.Body.String())
		}
		var resp AISettingsResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s: decode: %v", step.name, err)
		}
		if resp.PatrolEnabled != step.enabled || resp.PatrolIntervalMinutes != step.minutes {
			t.Fatalf("%s: enabled=%v minutes=%d, want %v and %d", step.name, resp.PatrolEnabled, resp.PatrolIntervalMinutes, step.enabled, step.minutes)
		}
		if !resp.PatrolAlertTriggersEnabled {
			t.Fatalf("%s: lost the saved alert trigger choice", step.name)
		}
	}
}

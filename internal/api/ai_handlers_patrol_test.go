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

func TestAISettingsHandler_PatrolTimeOfDay(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	persistence := config.NewConfigPersistence(tmp)
	handler := newTestAISettingsHandler(&config.Config{DataPath: tmp}, persistence, nil)

	for _, step := range []struct {
		name, body     string
		status         int
		time, timezone string
	}{
		{"refused on a shorter interval", `{"patrol_interval_minutes":720,"patrol_time_of_day":"03:00","patrol_timezone":"Europe/London"}`, 400, "", ""},
		{"refused on a part day", `{"patrol_interval_minutes":2000,"patrol_time_of_day":"03:00","patrol_timezone":"Europe/London"}`, 400, "", ""},
		{"daily alone", `{"patrol_interval_minutes":1440}`, 200, "", ""},
		{"needs a zone", `{"patrol_time_of_day":"03:00"}`, 400, "", ""},
		{"zone must exist", `{"patrol_time_of_day":"03:00","patrol_timezone":"Mars/Olympus_Mons"}`, 400, "", ""},
		{"server zone is not one", `{"patrol_time_of_day":"03:00","patrol_timezone":"Local"}`, 400, "", ""},
		{"time must be valid", `{"patrol_time_of_day":"25:00","patrol_timezone":"Europe/London"}`, 400, "", ""},
		{"time must be padded", `{"patrol_time_of_day":"3:00","patrol_timezone":"Europe/London"}`, 400, "", ""},
		{"set", `{"patrol_time_of_day":"03:00","patrol_timezone":"America/Toronto"}`, 200, "03:00", "America/Toronto"},
		{"another setting keeps it", `{"patrol_alert_triggers_enabled":false}`, 200, "03:00", "America/Toronto"},
		{"new zone alone", `{"patrol_timezone":"Europe/London"}`, 200, "03:00", "Europe/London"},
		{"longer whole days keep it", `{"patrol_interval_minutes":10080}`, 200, "03:00", "Europe/London"},
		{"turning Patrol off keeps it", `{"patrol_enabled":false}`, 200, "03:00", "Europe/London"},
		{"shorter interval drops it", `{"patrol_interval_minutes":360}`, 200, "", ""},
		{"and it stays dropped", `{"patrol_interval_minutes":1440}`, 200, "", ""},
		{"set again", `{"patrol_time_of_day":"04:15","patrol_timezone":"UTC"}`, 200, "04:15", "UTC"},
		{"cleared", `{"patrol_time_of_day":""}`, 200, "", ""},
	} {
		rec := httptest.NewRecorder()
		handler.HandleUpdateAISettings(rec, newLoopbackRequest(http.MethodPut, "/api/settings/ai", bytes.NewReader([]byte(step.body))))
		if rec.Code != step.status {
			t.Fatalf("%s: status = %d, want %d: %s", step.name, rec.Code, step.status, rec.Body.String())
		}
		if step.status == http.StatusOK {
			var resp AISettingsResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}
			if resp.PatrolTimeOfDay != step.time || resp.PatrolTimezone != step.timezone {
				t.Fatalf("%s: response has %q %q", step.name, resp.PatrolTimeOfDay, resp.PatrolTimezone)
			}
		}
		saved, err := persistence.LoadAIConfig()
		if err != nil {
			t.Fatal(err)
		}
		if saved.PatrolTimeOfDay != step.time || saved.PatrolTimezone != step.timezone {
			t.Fatalf("%s: saved %q %q", step.name, saved.PatrolTimeOfDay, saved.PatrolTimezone)
		}
	}
}

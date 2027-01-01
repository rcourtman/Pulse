package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai/chat"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/forecast"
	"github.com/rcourtman/pulse-go-rewrite/internal/ai/proxmox"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/stretchr/testify/mock"
)

type keyedForecastProvider map[string][]forecast.MetricDataPoint

func (p keyedForecastProvider) GetMetricHistory(resourceID, _ string, _, _ time.Time) ([]forecast.MetricDataPoint, error) {
	return p[resourceID], nil
}

func forecastTestHandler() *AISettingsHandler {
	svc := forecast.NewService(forecast.DefaultForecastConfig())
	svc.SetDataProvider(keyedForecastProvider{
		"pve:node:101": makeForecastPoints(60, time.Now().Add(-60*time.Hour), 50, 0.1),
	})
	svc.SetResourceIterator(stubForecastResourceIterator{})
	return &AISettingsHandler{forecastService: svc}
}

func getAIJSON(t *testing.T, handler http.HandlerFunc, path string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s: status %d, body %q is not a JSON object: %v", path, rec.Code, rec.Body.String(), err)
	}
	return rec.Code, body
}

func TestForecastFindsHistoryForCanonicalResourceID(t *testing.T) {
	h := forecastTestHandler()
	h.SetForecastTargetResolver(func(_, id string) string {
		if id == "vm-canonical" {
			return "pve:node:101"
		}
		return ""
	})
	_, body := getAIJSON(t, h.HandleGetForecast, "/api/ai/forecast?resource_id=vm-canonical&metric=cpu")
	result, _ := body["forecast"].(map[string]any)
	if result == nil || result["resource_id"] != "vm-canonical" {
		t.Fatalf("body = %v; want a forecast for vm-canonical", body)
	}

	status, body := getAIJSON(t, h.HandleGetForecast, "/api/ai/forecast?resource_id=vm-other&metric=cpu")
	if message, _ := body["error"].(string); status != http.StatusOK || !strings.Contains(message, "too little history") {
		t.Fatalf("status = %d, body = %v; want the reason there is no forecast", status, body)
	}
}

func TestForecastRejectsUnusableWindows(t *testing.T) {
	h := forecastTestHandler()
	for _, query := range []string{"threshold=Inf", "threshold=NaN", "threshold=-1", "threshold=high", "horizon_hours=soon", "horizon_hours=0", "horizon_hours=99999999999999999999"} {
		for path, handler := range map[string]http.HandlerFunc{
			"/api/ai/forecast?resource_id=pve:node:101&metric=cpu&": h.HandleGetForecast,
			"/api/ai/forecasts/overview?metric=cpu&":                h.HandleGetForecastOverview,
		} {
			if status, body := getAIJSON(t, handler, path+query); status != http.StatusBadRequest || body["error"] != "invalid_forecast_request" {
				t.Errorf("%s%s: status = %d, body = %v; want 400", path, query, status, body)
			}
		}
	}
	_, body := getAIJSON(t, h.HandleGetForecastOverview, "/api/ai/forecasts/overview?metric=cpu&horizon_hours=9000000")
	if body["horizon_hours"] != 720.0 {
		t.Errorf("horizon_hours = %v; want the 720 hours actually used", body["horizon_hours"])
	}
}

func TestEmptyAIListsAreArrays(t *testing.T) {
	h := forecastTestHandler()
	_, body := getAIJSON(t, h.HandleGetForecastOverview, "/api/ai/forecasts/overview?metric=cpu")
	if _, ok := body["forecasts"].([]any); !ok {
		t.Errorf("forecasts = %v; want []", body["forecasts"])
	}
	h.SetProxmoxCorrelatorForOrg("default", proxmox.NewEventCorrelator(proxmox.EventCorrelatorConfig{DataDir: t.TempDir()}))
	_, body = getAIJSON(t, h.HandleGetProxmoxEvents, "/api/ai/proxmox/events")
	for _, key := range []string{"events", "active_operations"} {
		if _, ok := body[key].([]any); !ok {
			t.Errorf("%s = %v; want []", key, body[key])
		}
	}

	settings, _, _, _ := setupAIHandlerWithPatrol(t)
	for path, handler := range map[string]http.HandlerFunc{
		"/api/ai/patrol/dismissed":    settings.HandleGetDismissedFindings,
		"/api/ai/patrol/suppressions": settings.HandleGetSuppressionRules,
	} {
		rec := httptest.NewRecorder()
		handler(rec, newLoopbackRequest(http.MethodGet, path, nil))
		if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
			t.Errorf("%s = %q; want []", path, got)
		}
	}

	rec := httptest.NewRecorder()
	settings.HandleGetFindingsHistory(rec, newLoopbackRequest(http.MethodGet, "/api/ai/patrol/history?start_time=yesterday", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("history with an unreadable start_time: status = %d; want 400", rec.Code)
	}

	service := new(MockAIService)
	service.On("IsRunning").Return(true)
	service.On("ListSessions", mock.Anything).Return([]chat.Session(nil), nil)
	assistant := newTestAIHandler(&config.Config{}, nil, nil)
	assistant.defaultService = service
	rec = httptest.NewRecorder()
	assistant.HandleSessions(rec, httptest.NewRequest(http.MethodGet, "/api/ai/sessions", nil))
	if got := strings.TrimSpace(rec.Body.String()); got != "[]" {
		t.Errorf("/api/ai/sessions = %q; want []", got)
	}
}

func TestHandleChatRejectsEmptyMessage(t *testing.T) {
	for body, want := range map[string]int{
		`{}`:                         http.StatusBadRequest,
		`{"prompt":"  "}`:            http.StatusBadRequest,
		`{"handoff_context":"disk"}`: http.StatusOK,
	} {
		service := new(MockAIService)
		service.On("IsRunning").Return(true)
		service.On("ExecuteStream", mock.Anything, mock.Anything, mock.Anything).Return(nil)
		h := newTestAIHandler(&config.Config{}, nil, nil)
		h.defaultService = service
		rec := httptest.NewRecorder()
		h.HandleChat(rec, httptest.NewRequest(http.MethodPost, "/api/ai/chat", strings.NewReader(body)))
		if rec.Code != want {
			t.Errorf("%s: status = %d, body = %s; want %d", body, rec.Code, rec.Body.String(), want)
		}
		if want == http.StatusBadRequest {
			service.AssertNotCalled(t, "ExecuteStream", mock.Anything, mock.Anything, mock.Anything)
		}
	}
}

func TestAIJSONAnswersSayTheyAreJSON(t *testing.T) {
	h := newTestAISettingsHandlerWithService(t)
	note := `{"guest_id":"vm-1","category":"service","title":"T","content":"C"}`
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		body    string
	}{
		"save note":     {h.HandleSaveGuestNote, note},
		"test provider": {h.HandleTestProvider, ""},
		"preflight":     {h.HandlePatrolPreflight, "{bad"},
	} {
		rec := httptest.NewRecorder()
		tc.handler(rec, httptest.NewRequest(http.MethodPost, "/api/ai/test/", strings.NewReader(tc.body)))
		if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "application/json") || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s: Content-Type = %q, body = %q; want JSON", name, got, rec.Body.String())
		}
	}
}

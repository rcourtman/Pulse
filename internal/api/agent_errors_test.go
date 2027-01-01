package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func assertAgentErrorEnvelope(t *testing.T, rec *httptest.ResponseRecorder, code string) {
	t.Helper()
	var body struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Errorf("error body %q is not JSON: %v", rec.Body.String(), err)
		return
	}
	if body.Error != code || body.Message == "" {
		t.Errorf("error body = %+v; want code %q with a message", body, code)
	}
}

func TestAgentReadsAnswerBadRequestsInTheStableEnvelope(t *testing.T) {
	h, _ := agentContextFixtureHandlers(t, "vm:101")
	for path, handler := range map[string]http.HandlerFunc{
		"/api/agent/changes?since=yesterday": h.HandleRecentChanges,
		"/api/agent/topology?limit=zero":     h.HandleTopology,
		"/api/agent/resource-context/":       h.HandleResourceContext,
		"/api/agent/resource-capabilities/":  h.HandleResourceCapabilities,
	} {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, body=%s; want 400", path, rec.Code, rec.Body.String())
		}
		assertAgentErrorEnvelope(t, rec, "invalid_request")
	}
}

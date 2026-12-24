package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
)

func TestPatrolStopHoldsUntilItIsTurnedOff(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAIConfig(*config.NewDefaultAIConfig()); err != nil {
		t.Fatal(err)
	}
	handler := newTestAISettingsHandler(&config.Config{DataPath: dir}, persistence, nil)
	ask := func(method, body string) (int, string) {
		response := httptest.NewRecorder()
		handler.HandlePatrolStop(response, httptest.NewRequest(method, "/api/ai/patrol/stop", strings.NewReader(body)))
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	stored := func() bool {
		t.Helper()
		saved, err := persistence.LoadAIConfig()
		if err != nil {
			t.Fatal(err)
		}
		return saved.PatrolActionEmergencyStop
	}

	if code, body := ask(http.MethodPut, `{"stopped":true}`); code != http.StatusOK || body != `{"stopped":true}` || !stored() {
		t.Fatalf("stop: %d %s", code, body)
	}
	for _, body := range []string{`{}`, `not json`} {
		if code, _ := ask(http.MethodPut, body); code != http.StatusBadRequest || !stored() {
			t.Fatalf("%q answered %d", body, code)
		}
	}
	if code, _ := ask(http.MethodGet, ""); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET answered %d", code)
	}
	if code, body := ask(http.MethodPut, `{"stopped":false}`); code != http.StatusOK || body != `{"stopped":false}` || stored() {
		t.Fatalf("carry on: %d %s", code, body)
	}
}

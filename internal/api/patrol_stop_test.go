package api

import (
	"errors"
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

	if code, body := ask(http.MethodPut, `{"stopped":true}`); code != http.StatusOK || body != `{"stopped":true,"until_restart":false}` || !stored() {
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
	if code, body := ask(http.MethodPut, `{"stopped":false}`); code != http.StatusOK || body != `{"stopped":false,"until_restart":false}` || stored() {
		t.Fatalf("carry on: %d %s", code, body)
	}
}

func TestPatrolStopHoldsBeforeAndWithoutSaving(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAIConfig(*config.NewDefaultAIConfig()); err != nil {
		t.Fatal(err)
	}
	handler := newTestAISettingsHandler(&config.Config{DataPath: dir}, persistence, nil)
	ask := func(body string) (int, string) {
		response := httptest.NewRecorder()
		handler.HandlePatrolStop(response, httptest.NewRequest(http.MethodPut, "/api/ai/patrol/stop", strings.NewReader(body)))
		return response.Code, strings.TrimSpace(response.Body.String())
	}
	stoppedNow := func() bool {
		stopped, _ := handler.patrolChangesStopped("default")
		return stopped
	}

	// An action that waits for its agent holds up saving, not the stop.
	full := errors.New("no space left on device")
	handler.SetPolicyMutationCoordinator(func(func() error) error {
		if !stoppedNow() {
			t.Error("not stopped while saving waits")
		}
		return full
	})
	if code, body := ask(`{"stopped":true}`); code != http.StatusOK || body != `{"stopped":true,"until_restart":true}` {
		t.Fatalf("stop on a full disk: %d %s", code, body)
	}
	if handler.patrolStops.current("other") != 0 {
		t.Error("another organization was stopped too")
	}
	if code, _ := ask(`{"stopped":false}`); code != http.StatusInternalServerError || !stoppedNow() {
		t.Fatalf("allowed without saving: %d, stopped %v", code, stoppedNow())
	}

	// A stop that somebody asks for while changes are being allowed wins.
	handler.SetPolicyMutationCoordinator(func(write func() error) error {
		handler.patrolStops.hold("default")
		return write()
	})
	if code, body := ask(`{"stopped":false}`); code != http.StatusOK || !stoppedNow() {
		t.Fatalf("the later stop was lost: %d %s", code, body)
	}
	handler.SetPolicyMutationCoordinator(func(write func() error) error { return write() })
	if code, body := ask(`{"stopped":false}`); code != http.StatusOK || body != `{"stopped":false,"until_restart":false}` {
		t.Fatalf("allowed: %d %s", code, body)
	}
}

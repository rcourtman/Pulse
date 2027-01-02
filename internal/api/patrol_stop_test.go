package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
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

// Everything that can change a monitored system asks one of these three: the
// action service, Patrol's own policy, or the Pro command runner.
func TestPatrolStopReachesEveryWayToChangeSomething(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PULSE_DATA_DIR", dir)
	start := func() *Router {
		return newMultiTenantRouter(t, &config.Config{DataPath: dir, ConfigPath: dir})
	}
	ask := func(router *Router, org, body string) int {
		request := httptest.NewRequest(http.MethodPut, "/api/ai/patrol/stop", strings.NewReader(body))
		response := httptest.NewRecorder()
		router.aiSettingsHandler.HandlePatrolStop(response, request.WithContext(context.WithValue(request.Context(), OrgIDContextKey, org)))
		return response.Code
	}
	expect := func(router *Router, when, org string, want bool) {
		t.Helper()
		if stopped, err := router.resourceHandlers.ActionLifecycle().EmergencyStop(org); err != nil || stopped != want {
			t.Errorf("%s, %s: actions stopped = %v, %v", when, org, stopped, err)
		}
		if policy, err := router.patrolActionPolicy(context.Background(), org); err != nil || policy.EmergencyStop != want {
			t.Errorf("%s, %s: Patrol's policy = %+v, %v", when, org, policy, err)
		}
		runner := &agentCommandAdapter{handler: router.aiSettingsHandler}
		_, _, _, err := runner.ExecuteCommand(context.WithValue(context.Background(), OrgIDContextKey, org), "no-such-agent", "true")
		if err == nil || errors.Is(err, unifiedresources.ErrActionEmergencyStop) != want {
			t.Errorf("%s, %s: command runner answered %v", when, org, err)
		}
	}

	router := start()
	expect(router, "at first", "default", false)
	if code := ask(router, "org-a", `{"stopped":true}`); code != http.StatusOK {
		t.Fatalf("stop: %d", code)
	}
	expect(router, "stopped", "org-a", true)
	expect(router, "stopped", "default", false)

	router = start()
	expect(router, "after a restart", "org-a", true)
	expect(router, "after a restart", "default", false)
	// Saving other settings from a copy that is older than the stop keeps it.
	ctx := context.WithValue(context.Background(), OrgIDContextKey, "org-a")
	if err := router.aiSettingsHandler.saveAISettingsConfig(ctx, config.AIConfig{}, config.NewDefaultAIConfig()); err != nil {
		t.Fatal(err)
	}
	if err := router.aiSettingsHandler.GetAIService(ctx).LoadConfig(); err != nil {
		t.Fatal(err)
	}
	expect(router, "after other settings were saved", "org-a", true)
	if code := ask(router, "org-a", `{"stopped":false}`); code != http.StatusOK {
		t.Fatalf("allow: %d", code)
	}
	expect(router, "allowed", "org-a", false)

	file := filepath.Join(dir, "ai.enc")
	if err := os.WriteFile(file, []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	router = start()
	expect(router, "with unreadable settings", "default", true)
	if code := ask(router, "default", `{"stopped":false}`); code != http.StatusInternalServerError {
		t.Errorf("allowed with unreadable settings: %d", code)
	}
	if left, err := os.ReadFile(file); err != nil || string(left) != "damaged" {
		t.Errorf("the unreadable settings were replaced: %q, %v", left, err)
	}
	expect(router, "with unreadable settings", "default", true)
}

// The agent is still answering whether it can install when somebody stops
// everything. The request to stop has to wait for that answer to be saved.
func TestPatrolStopCatchesAnUpdateThatIsAboutToStart(t *testing.T) {
	dir := t.TempDir()
	persistence := config.NewConfigPersistence(dir)
	if err := persistence.SaveAIConfig(*config.NewDefaultAIConfig()); err != nil {
		t.Fatal(err)
	}
	handler := newTestAISettingsHandler(&config.Config{DataPath: dir}, persistence, nil)
	f := newUpdateInstallerFixture(t, nil)
	f.installer.resources.SetActionEmergencyStopChecker(func(orgID string) (bool, error) {
		stopped, _ := handler.patrolChangesStopped(orgID)
		return stopped, nil
	})
	handler.SetPolicyMutationCoordinator(f.installer.resources.ActionLifecycle().WithPolicyMutation)

	answered := make(chan int, 1)
	f.installer.licensed = func() bool {
		// Asked while the action service holds its admission lock.
		if handler.patrolStops.current("default") == 0 {
			go func() {
				response := httptest.NewRecorder()
				handler.HandlePatrolStop(response, httptest.NewRequest(http.MethodPut, "/api/ai/patrol/stop", strings.NewReader(`{"stopped":true}`)))
				answered <- response.Code
			}()
			for handler.patrolStops.current("default") == 0 {
				time.Sleep(time.Millisecond)
			}
		}
		return true
	}
	run, _ := f.install(true)
	if run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("run = %+v, %d requests to the agent", run, len(f.agent.requests))
	}
	if code := <-answered; code != http.StatusOK {
		t.Fatalf("stop: %d", code)
	}
	if saved, err := persistence.LoadAIConfig(); err != nil || !saved.PatrolActionEmergencyStop {
		t.Fatalf("the stop was not saved: %v", err)
	}
	if run, _ = f.install(true); run.State != ai.PatrolUpdateSkipped || len(f.agent.requests) != 0 {
		t.Fatalf("the next try: %+v, %d requests to the agent", run, len(f.agent.requests))
	}
}

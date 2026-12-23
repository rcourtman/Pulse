package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rcourtman/pulse-go-rewrite/internal/ai"
	"github.com/rcourtman/pulse-go-rewrite/internal/unifiedresources"
)

type watchedContainerProvider struct{ stubUnifiedResourceProvider }

func (watchedContainerProvider) GetAll() []unifiedresources.Resource {
	return []unifiedresources.Resource{{
		ID: "pihole", Name: "pihole", Type: unifiedresources.ResourceTypeSystemContainer,
		Status: unifiedresources.StatusOnline,
	}}
}

func newWatchHandler(t *testing.T) (*AISettingsHandler, *ai.TriggerManager) {
	t.Helper()
	handler := NewAISettingsHandler(nil, nil, nil)
	handler.SetUnifiedResourceProvider(watchedContainerProvider{})
	triggers := ai.NewTriggerManager(ai.TriggerManagerConfig{MaxPendingTriggers: 10})
	handler.GetAIService(t.Context()).GetPatrolService().SetTriggerManager(triggers)
	return handler, triggers
}

func TestPatrolInstructionIsReadWithoutSaving(t *testing.T) {
	handler, _ := newWatchHandler(t)
	read := func(body string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.HandlePatrolInstruction(response, httptest.NewRequest(http.MethodPost, "/api/ai/patrol/instructions/read", strings.NewReader(body)))
		return response
	}

	response := read(`{"text":"Tell me if it stops, and keep it updated","resource_id":"pihole"}`)
	var payload struct {
		Parts []ai.PatrolInstructionReading `json:"parts"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || response.Code != http.StatusOK {
		t.Fatalf("status %d, %v, body %s", response.Code, err, response.Body)
	}
	if len(payload.Parts) != 2 || !payload.Parts[0].Ready || payload.Parts[1].Ready {
		t.Fatalf("parts = %+v", payload.Parts)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/ai/patrol/objectives", nil)
	if saved := handler.patrolObjectiveStore(request).List(true, time.Now()); len(saved) != 0 {
		t.Fatalf("reading an instruction saved %+v", saved)
	}

	for body, want := range map[string]int{
		`{"text":" ","resource_id":"pihole"}`:                                 http.StatusBadRequest,
		`{"text":"Tell me if it stops","resource_id":"other"}`:                http.StatusNotFound,
		`{"text":"Tell me if it stops","unknown":"field"}`:                    http.StatusBadRequest,
		`{"text":"` + strings.Repeat("a", 4096) + `","resource_id":"pihole"}`: http.StatusBadRequest,
	} {
		if got := read(body); got.Code != want {
			t.Errorf("%.60s: status %d, want %d", body, got.Code, want)
		}
	}
}

func TestPatrolObjectiveBecomesAWatchWithoutAModel(t *testing.T) {
	handler, triggers := newWatchHandler(t)
	response := httptest.NewRecorder()
	handler.HandlePatrolObjectives(response, httptest.NewRequest(http.MethodPost, "/api/ai/patrol/objectives",
		strings.NewReader(`{"brief":"Tell me if it stops","resource_ids":["pihole"]}`)))
	var created patrolObjectiveResponse
	if err := json.Unmarshal(response.Body.Bytes(), &created); err != nil || response.Code != http.StatusCreated {
		t.Fatalf("status %d, %v, body %s", response.Code, err, response.Body)
	}
	if created.Watch == nil || created.Watch.State != ai.PatrolWatchChecking {
		t.Fatalf("watch = %+v", created.Watch)
	}
	if pending := triggers.GetPendingCount(); pending != 0 {
		t.Fatalf("a watch queued %d model runs", pending)
	}
}

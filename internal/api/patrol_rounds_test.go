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

func TestPatrolRoundsAreShownWithoutAI(t *testing.T) {
	handler, _ := newWatchHandler(t)
	ask := func(method, target, body string) (int, patrolRoundsView) {
		t.Helper()
		response := httptest.NewRecorder()
		handler.HandlePatrolRounds(response, httptest.NewRequest(method, target, strings.NewReader(body)))
		var view patrolRoundsView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			t.Fatalf("%v, body %s", err, response.Body)
		}
		return response.Code, view
	}

	if code, view := ask(http.MethodGet, "/api/ai/patrol/rounds", ""); code != http.StatusOK || view.CompletedAt != nil || view.Resources == nil {
		t.Fatalf("before the first round: %d, %+v", code, view)
	}
	code, view := ask(http.MethodPost, "/api/ai/patrol/rounds", `{"now":true}`)
	if code != http.StatusOK || view.CompletedAt == nil || view.Total != 1 || view.Attention != 0 {
		t.Fatalf("after a round: %d, %+v", code, view)
	}
	for _, totals := range view.Checks {
		if totals.ID == "security_updates" && (totals.Unknown != 1 || len(totals.Gaps) != 1 || totals.Gaps[0].ResourceIDs[0] != "pihole") {
			t.Fatalf("a check that wasn't possible has to say why: %+v", totals)
		}
	}
	if code, _ := ask(http.MethodPost, "/api/ai/patrol/rounds", `{"resource_id":"pihole","check":"running","accepted":true}`); code != http.StatusNotFound {
		t.Fatalf("accepted something that is fine: %d", code)
	}

	if _, off := ask(http.MethodPost, "/api/ai/patrol/rounds", `{"enabled":false}`); off.Enabled || off.CompletedAt != nil {
		t.Fatalf("turned off: %+v", off)
	}
	if _, off := ask(http.MethodPost, "/api/ai/patrol/rounds", `{"now":true}`); off.CompletedAt != nil {
		t.Fatal("made a round while turned off")
	}
	if _, on := ask(http.MethodPost, "/api/ai/patrol/rounds", `{"enabled":true}`); !on.Enabled || on.Total != 1 {
		t.Fatalf("turned on again: %+v", on)
	}

	response := httptest.NewRecorder()
	handler.HandlePatrolRounds(response, httptest.NewRequest(http.MethodGet, "/api/ai/patrol/rounds?resource_id=pihole", nil))
	if !strings.Contains(response.Body.String(), `"id":"running","state":"ok","summary":"Up and running."`) {
		t.Fatalf("one resource: %s", response.Body)
	}
}

// A schedule keeps changing systems with the rounds off, so the page that shows
// it has to stay reachable.
func TestPatrolRoundsSayWhatPatrolWasGivenToDoWhileOff(t *testing.T) {
	handler, _ := newWatchHandler(t)
	patrol := handler.GetAIService(t.Context()).GetPatrolService()
	read := func() patrolRoundsView {
		t.Helper()
		response := httptest.NewRecorder()
		handler.HandlePatrolRounds(response, httptest.NewRequest(http.MethodGet, "/api/ai/patrol/rounds", nil))
		var view patrolRoundsView
		if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil {
			t.Fatalf("%v, body %s", err, response.Body)
		}
		return view
	}
	if view := read(); view.Instructions != 0 || view.UpdateSchedules != 0 {
		t.Fatalf("nothing asked: %+v", view)
	}

	now := time.Now().UTC()
	if _, err := patrol.GetObjectiveStore().Create(ai.CreatePatrolObjectiveInput{Brief: "Tell me if it stops", ResourceIDs: []string{"pihole"}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := patrol.GetUpdatePlanStore().Save(ai.PatrolUpdatePlan{ResourceID: "pihole", StartMinute: 180, EndMinute: 300, Timezone: "UTC", CreatedBy: "sam"}, now); err != nil {
		t.Fatal(err)
	}
	if err := patrol.SetRoundsOn(false); err != nil {
		t.Fatal(err)
	}
	if view := read(); view.Enabled || view.Instructions != 1 || view.UpdateSchedules != 1 {
		t.Fatalf("asked, with the rounds off: %+v", view)
	}
}

type guestWithAgentProvider struct{ stubUnifiedResourceProvider }

func (guestWithAgentProvider) GetAll() []unifiedresources.Resource {
	return []unifiedresources.Resource{
		{
			ID: "vm", Name: "web", Type: unifiedresources.ResourceTypeVM, Status: unifiedresources.StatusOnline,
			Proxmox: &unifiedresources.ProxmoxData{SourceID: "pve:200"},
		},
		{
			ID: "agent", Name: "web", Type: unifiedresources.ResourceTypeAgent, Status: unifiedresources.StatusOnline,
			Agent: &unifiedresources.AgentData{LinkedVMID: "pve:200", OSName: "Ubuntu", OSVersion: "18.04"},
		},
	}
}

func TestPatrolRoundsMarkTheAgentInsideAGuest(t *testing.T) {
	handler, _ := newWatchHandler(t)
	handler.SetUnifiedResourceProvider(guestWithAgentProvider{})
	response := httptest.NewRecorder()
	handler.HandlePatrolRounds(response, httptest.NewRequest(http.MethodPost, "/api/ai/patrol/rounds", strings.NewReader(`{"now":true}`)))
	var view patrolRoundsView
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || view.Total != 1 || len(view.Resources) != 2 {
		t.Fatalf("%v, body %s", err, response.Body)
	}
	for _, looked := range view.Resources {
		if looked.Repeats != (looked.ResourceID == "agent") || len(looked.Issues) == 0 {
			t.Errorf("%+v", looked)
		}
	}
}

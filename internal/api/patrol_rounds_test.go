package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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

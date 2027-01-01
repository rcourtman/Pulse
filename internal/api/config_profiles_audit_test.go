package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func TestAgentProfileChangesRecordWhoMadeThem(t *testing.T) {
	logger := &auditCaptureLogger{}
	setAuditLogger(t, logger)
	handler := NewConfigProfileHandler(config.NewMultiTenantPersistence(t.TempDir()))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req.WithContext(auth.WithUser(req.Context(), "jane")))
		return rec
	}
	create := func(body string) models.AgentProfile {
		t.Helper()
		rec := call(http.MethodPost, "/", body)
		var profile models.AgentProfile
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &profile) != nil {
			t.Fatalf("create = %d %s", rec.Code, rec.Body)
		}
		return profile
	}

	parent := create(`{"name":"base","config":{"interval":"1m"}}`)
	child := create(`{"name":"child","parent_id":"` + parent.ID + `","config":{}}`)
	if parent.CreatedBy != "jane" {
		t.Fatalf("created by %q, want jane", parent.CreatedBy)
	}

	for _, tc := range []struct {
		name, method, path, body string
		status                   int
	}{
		{"no name", http.MethodPut, "/" + child.ID, `{"name":" ","config":{}}`, http.StatusBadRequest},
		{"own parent", http.MethodPut, "/" + child.ID, `{"name":"child","parent_id":"` + child.ID + `"}`, http.StatusBadRequest},
		{"parent loop", http.MethodPut, "/" + parent.ID, `{"name":"base","parent_id":"` + child.ID + `"}`, http.StatusBadRequest},
		{"unknown parent", http.MethodPost, "/", `{"name":"x","parent_id":"ghost"}`, http.StatusBadRequest},
		{"interval slip", http.MethodPost, "/", `{"name":"x","config":{"interval":"5ms"}}`, http.StatusBadRequest},
		{"delete a parent in use", http.MethodDelete, "/" + parent.ID, "", http.StatusConflict},
	} {
		if rec := call(tc.method, tc.path, tc.body); rec.Code != tc.status {
			t.Errorf("%s = %d %s, want %d", tc.name, rec.Code, rec.Body, tc.status)
		}
	}

	for _, step := range []struct{ method, path, body string }{
		{http.MethodPut, "/" + child.ID, `{"name":"child","config":{}}`},
		{http.MethodPost, "/" + child.ID + "/rollback/1", ""},
		{http.MethodPost, "/assignments", `{"agent_id":"a1","profile_id":"` + child.ID + `"}`},
		{http.MethodDelete, "/assignments/a1", ""},
		{http.MethodDelete, "/" + child.ID, ""},
	} {
		if rec := call(step.method, step.path, step.body); rec.Code >= 300 {
			t.Fatalf("%s %s = %d %s", step.method, step.path, rec.Code, rec.Body)
		}
	}

	want := []string{
		"agent_profile_created", "agent_profile_created", "agent_profile_updated", "agent_profile_rolled_back",
		"agent_profile_assigned", "agent_profile_unassigned", "agent_profile_deleted",
	}
	if len(logger.events) != len(want) {
		t.Fatalf("audit events = %+v, want %v", logger.events, want)
	}
	for i, event := range logger.events {
		if event.EventType != want[i] || event.User != "jane" || !strings.HasPrefix(event.Path, "/api/admin/profiles/") {
			t.Errorf("event %d = %s by %q at %s, want %s by jane", i, event.EventType, event.User, event.Path, want[i])
		}
	}

	rec := call(http.MethodGet, "/changelog", "")
	var changes []models.ProfileChangeLog
	if err := json.Unmarshal(rec.Body.Bytes(), &changes); err != nil || len(changes) != len(want) {
		t.Fatalf("change log = %s (%v)", rec.Body, err)
	}
	for _, change := range changes {
		if change.User != "jane" {
			t.Errorf("change log %s has user %q, want jane", change.Action, change.User)
		}
	}
}

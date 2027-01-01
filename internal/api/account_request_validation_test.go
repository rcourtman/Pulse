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

func TestUserRolesUpdateNeedsRoleList(t *testing.T) {
	handler := NewRBACHandlers(&config.Config{}, NewTenantRBACProvider(t.TempDir()))
	manager, err := handler.getManager(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	put := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.HandleUserRoleActions(rec, httptest.NewRequest(http.MethodPut, "/api/admin/users/jane/roles", strings.NewReader(body)))
		return rec
	}
	if rec := put(`{"roleIds":["` + auth.RoleViewer + `"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("assign = %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{`{"roles":["viewer"]}`, `{"roleIds":null,"role_ids":["viewer"]}`} {
		rec := put(body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s, want 400", body, rec.Code, rec.Body.String())
		}
		if got := decodeJSONError(t, rec); got.Code != "missing_role_ids" {
			t.Fatalf("%s code = %q", body, got.Code)
		}
		if assignment, ok := manager.GetUserAssignment("jane"); !ok || len(assignment.RoleIDs) != 1 {
			t.Fatalf("%s removed the saved roles: %+v", body, assignment)
		}
	}
	if rec := put(`{"roleIds":[]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("clear = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRecoveryAndLockoutRefuseUnusableRequests(t *testing.T) {
	cfg := newTestConfigWithTokens(t)
	router := newTestRouter(t, cfg, nil, nil, nil, nil, "1.0.0")
	post := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:4321"
		rec := httptest.NewRecorder()
		router.Handler().ServeHTTP(rec, req)
		return rec
	}
	for _, tc := range []struct{ path, body, want string }{
		{"/api/security/recovery", `{"action":"unlock"}`, "generate_token"},
		{"/api/security/recovery", `{"action":"generate_token","duration":600}`, "from 1 to 60"},
		{"/api/security/recovery", `{"action":"generate_token","duration":-5}`, "from 1 to 60"},
		{"/api/security/reset-lockout", `{"identifier":"  "}`, "is required"},
	} {
		rec := post(tc.path, tc.body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s %s = %d %s, want 400", tc.path, tc.body, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s %s body = %q, want %q", tc.path, tc.body, rec.Body.String(), tc.want)
		}
	}
	if rec := post("/api/security/recovery", `{"action":"generate_token","duration":5}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"expires_in_minutes":5`) {
		t.Fatalf("valid token request = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPendingShareHasNoAcceptedTime(t *testing.T) {
	pending, err := json.Marshal(models.OrganizationShare{ID: "shr-1"})
	if err != nil || strings.Contains(string(pending), "acceptedAt") {
		t.Fatalf("pending share = %s (%v), want no acceptedAt", pending, err)
	}
}

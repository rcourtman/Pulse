package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

func TestRoleChangesThatCannotWorkAreRejectedWithoutChangingAnything(t *testing.T) {
	manager, err := auth.NewSQLiteManager(auth.SQLiteManagerConfig{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewSQLiteManager: %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	previous := auth.GetManager()
	auth.SetManager(manager)
	t.Cleanup(func() { auth.SetManager(previous) })
	h := NewRBACHandlers(nil)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if strings.HasPrefix(path, "/api/admin/users/") {
			h.HandleUserRoleActions(rec, req)
		} else {
			h.HandleRoles(rec, req)
		}
		return rec
	}

	if rec := call(http.MethodPost, "/api/admin/roles", `{"id":"ops","name":"Ops","permissions":[{"action":"write","resource":"nodes"}]}`); rec.Code != http.StatusOK {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPut, "/api/admin/users/bob/roles", `{"roleIds":["ops"]}`); rec.Code != http.StatusNoContent {
		t.Fatalf("assign = %d %s", rec.Code, rec.Body)
	}
	before := len(manager.GetRoles())

	for _, tc := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"create over another role", http.MethodPost, "/api/admin/roles", `{"id":"ops","name":"Other","permissions":[{"action":"admin","resource":"*"}]}`, http.StatusConflict, "role_exists"},
		{"create over a built-in role", http.MethodPost, "/api/admin/roles", `{"id":"viewer","name":"Mine"}`, http.StatusConflict, "role_exists"},
		{"no ID", http.MethodPost, "/api/admin/roles", `{"name":"Mine"}`, http.StatusBadRequest, "invalid_role_id"},
		{"no ID on update", http.MethodPut, "/api/admin/roles", `{"name":"Mine"}`, http.StatusBadRequest, "invalid_role_id"},
		{"no name", http.MethodPost, "/api/admin/roles", `{"id":"mine","name":" "}`, http.StatusBadRequest, "missing_role_name"},
		{"misspelled deny", http.MethodPost, "/api/admin/roles", `{"id":"mine","name":"Mine","permissions":[{"action":"write","resource":"nodes","effect":"Deny"}]}`, http.StatusBadRequest, "invalid_permission"},
		{"no resource", http.MethodPost, "/api/admin/roles", `{"id":"mine","name":"Mine","permissions":[{"action":"write"}]}`, http.StatusBadRequest, "invalid_permission"},
		{"unknown parent", http.MethodPost, "/api/admin/roles", `{"id":"mine","name":"Mine","parentId":"ghost"}`, http.StatusBadRequest, "unknown_role"},
		{"own parent", http.MethodPut, "/api/admin/roles/ops", `{"name":"Ops","parentId":"ops"}`, http.StatusBadRequest, "role_inheritance_cycle"},
		{"change a built-in role", http.MethodPut, "/api/admin/roles/viewer", `{"name":"Mine"}`, http.StatusConflict, "built_in_role"},
		{"delete a built-in role", http.MethodDelete, "/api/admin/roles/viewer", "", http.StatusConflict, "built_in_role"},
		{"assign an unknown role", http.MethodPut, "/api/admin/users/bob/roles", `{"roleIds":["viewer","ghost"]}`, http.StatusBadRequest, "unknown_role"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(tc.method, tc.path, tc.body)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Fatalf("response = %d %s, want %d %s", rec.Code, rec.Body, tc.status, tc.code)
			}
		})
	}

	role, ok := manager.GetRole("ops")
	if !ok || role.Name != "Ops" || len(role.Permissions) != 1 || role.Permissions[0].Action != "write" {
		t.Fatalf("existing role changed: %+v", role)
	}
	if got := len(manager.GetRoles()); got != before {
		t.Fatalf("roles = %d, want %d", got, before)
	}
	if got, _ := manager.GetUserAssignment("bob"); len(got.RoleIDs) != 1 || got.RoleIDs[0] != "ops" {
		t.Fatalf("bob's roles changed: %v", got.RoleIDs)
	}
}

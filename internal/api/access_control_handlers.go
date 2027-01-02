package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/rcourtman/pulse-go-rewrite/internal/config"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
	"github.com/rs/zerolog/log"
)

// validRoleID matches alphanumeric IDs with hyphens and underscores (1-64 chars)
var validRoleID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// validUsername accepts local identities plus the colon-delimited opaque SSO
// principals emitted by stableSSOPrincipal. Slashes and path traversal
// characters remain excluded.
var validUsername = regexp.MustCompile(`^[a-zA-Z0-9._@+:-]{1,256}$`)

// RBACHandlers provides HTTP handlers for RBAC management.
type RBACHandlers struct {
	config       *config.Config
	rbacProvider *TenantRBACProvider
}

// NewRBACHandlers creates a new RBACHandlers instance.
func NewRBACHandlers(cfg *config.Config, rbacProvider ...*TenantRBACProvider) *RBACHandlers {
	var provider *TenantRBACProvider
	if len(rbacProvider) > 0 {
		provider = rbacProvider[0]
	}

	return &RBACHandlers{
		config:       cfg,
		rbacProvider: provider,
	}
}

// rbacMigrationFailure reports a store whose legacy import was rejected.
//
// The store itself stays live so admin recovery keeps working, but RBAC
// management routes must still fail closed: the operator is looking at data
// that does not include their legacy roles and assignments, and editing it
// would build on an incomplete picture. Recovery reaches the provider directly
// and so is deliberately not routed through this check.
func rbacMigrationFailure(manager any) error {
	degraded, ok := manager.(interface{ MigrationError() error })
	if !ok {
		return nil
	}
	return degraded.MigrationError()
}

// getManager returns the RBAC Manager for the org in the request context.
// Falls back to global manager if no provider is set (backward compat).
func (h *RBACHandlers) getManager(ctx context.Context) (auth.Manager, error) {
	if h.rbacProvider != nil {
		orgID := GetOrgID(ctx)
		manager, err := h.rbacProvider.GetManager(orgID)
		if err != nil {
			return nil, err
		}
		if err := rbacMigrationFailure(manager); err != nil {
			return nil, err
		}
		return manager, nil
	}
	return auth.GetManager(), nil
}

// getExtendedManager returns the ExtendedManager for the org in the request context.
func (h *RBACHandlers) getExtendedManager(ctx context.Context) (auth.ExtendedManager, error) {
	if h.rbacProvider != nil {
		orgID := GetOrgID(ctx)
		manager, err := h.rbacProvider.GetManager(orgID)
		if err != nil {
			return nil, err
		}
		if err := rbacMigrationFailure(manager); err != nil {
			return nil, err
		}
		return manager, nil
	}
	return auth.GetExtendedManager(), nil
}

func writeRBACStoreError(w http.ResponseWriter, err error) {
	log.Error().Err(err).Msg("RBAC store is unavailable")
	writeErrorResponse(
		w,
		http.StatusServiceUnavailable,
		"rbac_store_unavailable",
		"RBAC data could not be loaded; check the server logs before retrying",
		nil,
	)
}

// validateRoleForSave checks the fields a saved role cannot do without, and
// writes a 400 when one is missing or unusable. A role saved without an ID
// could never be edited or deleted, and a misspelled deny effect would be
// stored but never deny anything.
func validateRoleForSave(w http.ResponseWriter, role *auth.Role) bool {
	if !validRoleID.MatchString(role.ID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_role_id", "Role ID is required, and can use up to 64 letters, numbers, hyphens and underscores", nil)
		return false
	}
	role.Name = strings.TrimSpace(role.Name)
	if role.Name == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_role_name", "Role name is required", nil)
		return false
	}
	for _, permission := range role.Permissions {
		if permission.Action == "" || permission.Resource == "" {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_permission", "Every permission needs an action and a resource", nil)
			return false
		}
		if effect := permission.GetEffect(); effect != auth.EffectAllow && effect != auth.EffectDeny {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_permission", `A permission's effect must be "allow" or "deny"`, nil)
			return false
		}
	}
	return true
}

func roleExists(manager auth.Manager, roleID string) (bool, error) {
	if errorAware, ok := manager.(auth.ErrorAwareRoleReader); ok {
		_, exists, err := errorAware.GetRoleWithError(roleID)
		return exists, err
	}
	_, exists := manager.GetRole(roleID)
	return exists, nil
}

// writeRoleChangeError separates a change that can never work, which the caller
// has to correct, from a storage failure that may have worked or can be retried.
func writeRoleChangeError(w http.ResponseWriter, err error, code, message string) {
	switch {
	case errors.Is(err, auth.ErrBuiltInRole):
		writeErrorResponse(w, http.StatusConflict, "built_in_role", "Built-in roles can't be changed or deleted", nil)
	case errors.Is(err, auth.ErrRoleNotFound):
		writeErrorResponse(w, http.StatusBadRequest, "unknown_role", "A role named in this request does not exist", nil)
	case errors.Is(err, auth.ErrRoleInheritsSelf):
		writeErrorResponse(w, http.StatusBadRequest, "role_inheritance_cycle", "A role can't inherit from itself, directly or through another role", nil)
	default:
		log.Error().Err(err).Msg(message)
		writeErrorResponse(w, http.StatusInternalServerError, code, message, nil)
	}
}

// HandleRoles handles list, create, update, and delete actions for roles.
func (h *RBACHandlers) HandleRoles(w http.ResponseWriter, r *http.Request) {
	manager, err := h.getManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if manager == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}

	roleID := strings.TrimPrefix(r.URL.Path, "/api/admin/roles")
	roleID = strings.TrimPrefix(roleID, "/")
	roleID = strings.TrimSuffix(roleID, "/")

	// Validate role ID format if provided
	if roleID != "" && !validRoleID.MatchString(roleID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_role_id", "Invalid role ID format", nil)
		return
	}

	switch r.Method {
	case http.MethodGet:
		if roleID == "" {
			// List all roles
			var roles []auth.Role
			if errorAware, ok := manager.(auth.ErrorAwareManager); ok {
				roles, err = errorAware.GetRolesWithError()
				if err != nil {
					writeRBACStoreError(w, err)
					return
				}
			} else {
				roles = manager.GetRoles()
			}
			if roles == nil {
				roles = []auth.Role{}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(roles)
		} else {
			// Get specific role
			var role auth.Role
			var ok bool
			if errorAware, supportsErrors := manager.(auth.ErrorAwareRoleReader); supportsErrors {
				role, ok, err = errorAware.GetRoleWithError(roleID)
				if err != nil {
					writeRBACStoreError(w, err)
					return
				}
			} else {
				role, ok = manager.GetRole(roleID)
			}
			if !ok {
				writeErrorResponse(w, http.StatusNotFound, "not_found", "Role not found", nil)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(role)
		}

	case http.MethodPost:
		if roleID != "" {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_request", "POST is for creating roles; do not include an ID in the path", nil)
			return
		}

		var role auth.Role
		if err := decodeAdminJSONObject(w, r, &role, 64*1024); err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid role data", nil)
			return
		}

		if !validateRoleForSave(w, &role) {
			return
		}

		// Creating a role must never replace another one: everyone who holds
		// that role would silently get the new permissions.
		exists, err := roleExists(manager, role.ID)
		if err != nil {
			writeRBACStoreError(w, err)
			return
		}
		if exists {
			writeErrorResponse(w, http.StatusConflict, "role_exists", fmt.Sprintf("Role %s already exists. Choose a different ID, or update that role with PUT.", role.ID), nil)
			return
		}

		if err := manager.SaveRole(role); err != nil {
			LogAuditEventForTenant(GetOrgID(r.Context()), "role_create_failed", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, false, fmt.Sprintf("Failed to create role %s", role.ID))
			writeRoleChangeError(w, err, "save_failed", "Failed to save role")
			return
		}

		LogAuditEventForTenant(GetOrgID(r.Context()), "role_created", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, true, "Created role "+role.ID)
		RecordRBACRoleMutation("create")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(role)

	case http.MethodPut:
		var role auth.Role
		if err := decodeAdminJSONObject(w, r, &role, 64*1024); err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid role data", nil)
			return
		}

		if roleID != "" {
			role.ID = roleID
		}

		if !validateRoleForSave(w, &role) {
			return
		}

		if err := manager.SaveRole(role); err != nil {
			LogAuditEventForTenant(GetOrgID(r.Context()), "role_update_failed", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, false, fmt.Sprintf("Failed to update role %s", role.ID))
			writeRoleChangeError(w, err, "save_failed", "Failed to save role")
			return
		}

		LogAuditEventForTenant(GetOrgID(r.Context()), "role_updated", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, true, "Updated role "+role.ID)
		RecordRBACRoleMutation("update")
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(role)

	case http.MethodDelete:
		if roleID == "" {
			writeErrorResponse(w, http.StatusBadRequest, "missing_id", "Role ID is required", nil)
			return
		}

		if err := manager.DeleteRole(roleID); err != nil {
			LogAuditEventForTenant(GetOrgID(r.Context()), "role_delete_failed", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, false, fmt.Sprintf("Failed to delete role %s", roleID))
			writeRoleChangeError(w, err, "delete_failed", "Failed to delete role")
			return
		}

		LogAuditEventForTenant(GetOrgID(r.Context()), "role_deleted", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, true, "Deleted role "+roleID)
		RecordRBACRoleMutation("delete")
		w.WriteHeader(http.StatusNoContent)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleGetUsers lists users with their assigned roles.
func (h *RBACHandlers) HandleGetUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	manager, err := h.getManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if manager == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}

	var assignments []auth.UserRoleAssignment
	if errorAware, ok := manager.(auth.ErrorAwareManager); ok {
		assignments, err = errorAware.GetUserAssignmentsWithError()
		if err != nil {
			writeRBACStoreError(w, err)
			return
		}
	} else {
		assignments = manager.GetUserAssignments()
	}
	if assignments == nil {
		assignments = []auth.UserRoleAssignment{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(assignments)
}

// HandleUserRoleActions handles assigning/updating roles for a user.
func (h *RBACHandlers) HandleUserRoleActions(w http.ResponseWriter, r *http.Request) {
	// Match the complete escaped path before resolving a store or reading a
	// mutation body. The subtree registration must not turn an unknown suffix
	// (or a read-only permissions path) into a role assignment write. Split
	// before unescaping so an encoded slash cannot select a different user.
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/admin/users/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(strings.TrimSuffix(path, "/"), "/")
	if parts[0] == "" {
		writeErrorResponse(w, http.StatusBadRequest, "missing_username", "Username is required", nil)
		return
	}
	username, err := url.PathUnescape(parts[0])
	if err != nil || !validUsername.MatchString(username) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_username", "Invalid username format", nil)
		return
	}

	allowedMethods := []string{http.MethodGet, http.MethodDelete}
	action := ""
	if len(parts) > 1 {
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		action, err = url.PathUnescape(parts[1])
		if err != nil {
			http.NotFound(w, r)
			return
		}
		switch action {
		case "roles":
			allowedMethods = []string{http.MethodGet, http.MethodPut, http.MethodPost}
		case "permissions":
			allowedMethods = []string{http.MethodGet}
		default:
			http.NotFound(w, r)
			return
		}
	}
	if !slices.Contains(allowedMethods, r.Method) {
		w.Header().Set("Allow", strings.Join(allowedMethods, ", "))
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	manager, err := h.getManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if manager == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}

	switch r.Method {
	case http.MethodDelete:
		callerUser := auth.GetUser(r.Context())
		if callerUser != "" && strings.EqualFold(callerUser, username) {
			LogAuditEventForTenant(GetOrgID(r.Context()), "user_deprovision_self_denied", callerUser, GetClientIP(r), r.URL.Path, false, "Attempted to deprovision own identity")
			writeErrorResponse(w, http.StatusForbidden, "self_deprovision_denied", "Cannot remove your own user access", nil)
			return
		}

		contextual, supportsContextualDelete := manager.(auth.ContextualUserDeprovisioner)
		deprovisioner, supportsDelete := manager.(auth.UserDeprovisioner)
		if !supportsContextualDelete && !supportsDelete {
			writeErrorResponse(w, http.StatusNotImplemented, "deprovision_unavailable", "User removal is not available for this RBAC store", nil)
			return
		}
		var exists bool
		if errorAware, ok := manager.(auth.ErrorAwareManager); ok {
			_, exists, err = errorAware.GetUserAssignmentWithError(username)
		} else {
			_, exists = manager.GetUserAssignment(username)
		}
		if err != nil {
			writeRBACStoreError(w, err)
			return
		}
		if !exists {
			writeErrorResponse(w, http.StatusNotFound, "not_found", "User assignment not found", nil)
			return
		}

		// Revoke first so a storage failure can never leave an authenticated
		// session alive after its RBAC identity has disappeared. If the delete
		// then fails, the retained identity can safely establish a new session.
		InvalidateUserSessions(username)
		var deleted bool
		if supportsContextualDelete {
			deleted, err = contextual.DeleteUserWithContext(username, callerUser)
		} else {
			deleted, err = deprovisioner.DeleteUser(username)
		}
		if err != nil {
			LogAuditEventForTenant(GetOrgID(r.Context()), "user_deprovision_failed", callerUser, GetClientIP(r), r.URL.Path, false, "Revoked sessions but failed to remove user "+username)
			writeRBACStoreError(w, err)
			return
		}
		if !deleted {
			writeErrorResponse(w, http.StatusNotFound, "not_found", "User assignment not found", nil)
			return
		}

		LogAuditEventForTenant(GetOrgID(r.Context()), "user_deprovisioned", callerUser, GetClientIP(r), r.URL.Path, true, "Removed user "+username+" and revoked active sessions")
		RecordRBACRoleMutation("deprovision")
		w.WriteHeader(http.StatusNoContent)

	case http.MethodPut, http.MethodPost:
		// Self-escalation prevention: users cannot modify their own role assignments.
		// This prevents privilege escalation and ensures audit trail integrity.
		// Only blocks writes — reads (GET) on own roles/permissions are allowed.
		callerUser := auth.GetUser(r.Context())
		if callerUser != "" && strings.EqualFold(callerUser, username) {
			LogAuditEventForTenant(GetOrgID(r.Context()), "user_roles_self_modify_denied", callerUser, GetClientIP(r), r.URL.Path, false, "Attempted to modify own role assignments")
			writeErrorResponse(w, http.StatusForbidden, "self_modification_denied", "Cannot modify your own role assignments", nil)
			return
		}

		var req struct {
			RoleIDs []string `json:"roleIds"`
		}
		body, err := decodeAdminJSONObjectData(w, r, &req, 64*1024)
		if err != nil {
			writeErrorResponse(w, http.StatusBadRequest, "invalid_json", "Invalid request body", nil)
			return
		}

		// No roles means remove every role. A body that names the list wrongly,
		// such as {"roles": [...]}, asks for roles and must not do that.
		var members map[string]json.RawMessage
		if err := json.Unmarshal(body, &members); err == nil && req.RoleIDs == nil {
			delete(members, "roleIds")
			if len(members) > 0 {
				writeErrorResponse(w, http.StatusBadRequest, "missing_role_ids", "Send the roles in roleIds; an empty list removes every role", nil)
				return
			}
		}

		// Validate all role IDs
		for _, roleID := range req.RoleIDs {
			if !validRoleID.MatchString(roleID) {
				writeErrorResponse(w, http.StatusBadRequest, "invalid_role_id", fmt.Sprintf("Invalid role ID format: %s", roleID), nil)
				return
			}
		}

		if blocked, limitExceeded := enforceUserLimitForRBACAssignment(w, r.Context(), manager, username, req.RoleIDs); blocked {
			if limitExceeded {
				LogAuditEventForTenant(GetOrgID(r.Context()), "user_roles_seat_limit_denied", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, false, "License user seat limit reached while assigning roles to "+username)
			}
			return
		}

		if err := manager.UpdateUserRoles(username, req.RoleIDs); err != nil {
			LogAuditEventForTenant(GetOrgID(r.Context()), "user_roles_update_failed", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, false, fmt.Sprintf("Failed to update roles for user %s", username))
			writeRoleChangeError(w, err, "update_failed", "Failed to update user roles")
			return
		}

		LogAuditEventForTenant(GetOrgID(r.Context()), "user_roles_updated", auth.GetUser(r.Context()), GetClientIP(r), r.URL.Path, true, "Updated roles for user "+username+": ["+strings.Join(req.RoleIDs, ", ")+"]")
		RecordRBACRoleMutation("assign")
		w.WriteHeader(http.StatusNoContent)

	case http.MethodGet:
		// Get effective permissions
		if action == "permissions" {
			var perms []auth.Permission
			if errorAware, ok := manager.(auth.ErrorAwareManager); ok {
				perms, err = errorAware.GetUserPermissionsWithError(username)
				if err != nil {
					writeRBACStoreError(w, err)
					return
				}
			} else {
				perms = manager.GetUserPermissions(username)
			}
			if perms == nil {
				perms = []auth.Permission{}
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(perms)
			return
		}

		// Get specific assignment
		var assignment auth.UserRoleAssignment
		var ok bool
		if errorAware, supportsErrors := manager.(auth.ErrorAwareManager); supportsErrors {
			assignment, ok, err = errorAware.GetUserAssignmentWithError(username)
			if err != nil {
				writeRBACStoreError(w, err)
				return
			}
		} else {
			assignment, ok = manager.GetUserAssignment(username)
		}
		if !ok {
			writeErrorResponse(w, http.StatusNotFound, "not_found", "User assignment not found", nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(assignment)

	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

// HandleRBACChangelog returns the RBAC change history.
func (h *RBACHandlers) HandleRBACChangelog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	em, err := h.getExtendedManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if em == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC changelog is not available (requires Pro)", nil)
		return
	}

	// Parse query parameters
	limit := 100
	offset := 0
	if l := r.URL.Query().Get("limit"); l != "" {
		if _, err := fmt.Sscanf(l, "%d", &limit); err == nil {
			if limit <= 0 || limit > 1000 {
				limit = 100
			}
		}
	}
	if o := r.URL.Query().Get("offset"); o != "" {
		if _, err := fmt.Sscanf(o, "%d", &offset); err == nil {
			if offset < 0 {
				offset = 0
			}
		}
	}

	// Filter by entity if provided
	entityType := r.URL.Query().Get("entity_type")
	entityID := r.URL.Query().Get("entity_id")

	var logs []auth.RBACChangeLog
	if entityType != "" && entityID != "" {
		logs = em.GetChangeLogsForEntity(entityType, entityID)
	} else {
		logs = em.GetChangeLogs(limit, offset)
	}

	// Return empty array instead of null
	if logs == nil {
		logs = []auth.RBACChangeLog{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(logs)
}

// HandleRoleEffective returns a role with all inherited permissions.
func (h *RBACHandlers) HandleRoleEffective(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	em, err := h.getExtendedManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if em == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "Role inheritance is not available (requires Pro)", nil)
		return
	}

	// Extract role ID from path: /api/admin/roles/{id}/effective
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/roles/")
	path = strings.TrimSuffix(path, "/effective")
	roleID := strings.TrimSuffix(path, "/")

	if roleID == "" || !validRoleID.MatchString(roleID) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_role_id", "Invalid role ID format", nil)
		return
	}

	role, effectivePerms, ok := em.GetRoleWithInheritance(roleID)
	if !ok {
		writeErrorResponse(w, http.StatusNotFound, "not_found", "Role not found", nil)
		return
	}

	// Return role with effective permissions
	response := struct {
		auth.Role
		EffectivePermissions []auth.Permission `json:"effectivePermissions"`
	}{
		Role:                 role,
		EffectivePermissions: effectivePerms,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// HandleUserEffectivePermissions returns a user's effective permissions with inheritance.
func (h *RBACHandlers) HandleUserEffectivePermissions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	manager, err := h.getManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if manager == nil {
		writeErrorResponse(w, http.StatusNotImplemented, "rbac_unavailable", "RBAC management is not available", nil)
		return
	}

	// Extract username from path: /api/admin/users/{username}/effective-permissions
	path := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	path = strings.TrimSuffix(path, "/effective-permissions")
	username := strings.TrimSuffix(path, "/")

	if username == "" || !validUsername.MatchString(username) {
		writeErrorResponse(w, http.StatusBadRequest, "invalid_username", "Invalid username format", nil)
		return
	}

	// Check if we have extended manager for inheritance
	em, err := h.getExtendedManager(r.Context())
	if err != nil {
		writeRBACStoreError(w, err)
		return
	}
	if em != nil {
		roles := em.GetRolesWithInheritance(username)

		// Collect all effective permissions
		permMap := make(map[string]auth.Permission)
		for _, role := range roles {
			for _, perm := range role.Permissions {
				key := perm.Action + ":" + perm.Resource + ":" + perm.GetEffect()
				permMap[key] = perm
			}
		}

		var perms []auth.Permission
		for _, perm := range permMap {
			perms = append(perms, perm)
		}

		response := struct {
			Username    string            `json:"username"`
			Roles       []auth.Role       `json:"roles"`
			Permissions []auth.Permission `json:"permissions"`
		}{
			Username:    username,
			Roles:       roles,
			Permissions: perms,
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(response)
		return
	}

	// Fall back to basic permissions
	perms := manager.GetUserPermissions(username)
	if perms == nil {
		perms = []auth.Permission{}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(perms)
}

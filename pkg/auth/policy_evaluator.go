package auth

import (
	"context"
	"strings"
	"sync"
)

// PolicyEvaluator implements Authorizer with advanced policy evaluation.
// It supports:
// - Deny precedence (deny rules override allow rules)
// - Role inheritance
// - Attribute-based conditions
// - Resource wildcards
type PolicyEvaluator struct {
	manager Manager
}

// NewPolicyEvaluator creates a new policy evaluator.
func NewPolicyEvaluator(manager Manager) *PolicyEvaluator {
	return &PolicyEvaluator{manager: manager}
}

// Authorize checks if the user in the context can perform the action on the resource.
// Returns true if allowed, false if denied.
func (e *PolicyEvaluator) Authorize(ctx context.Context, action string, resource string) (bool, error) {
	return e.AuthorizeWithAttributes(ctx, action, resource, nil)
}

// AuthorizeNamed is Authorize for a resource that access to everything does not
// include: a permission for the resource "*" cannot allow it, but can deny it.
func (e *PolicyEvaluator) AuthorizeNamed(ctx context.Context, action string, resource string) (bool, error) {
	username := GetUser(ctx)
	if username == "" {
		return false, nil
	}
	permissions, err := e.getUserEffectivePermissions(username)
	if err != nil {
		return false, err
	}
	var named []Permission
	for _, perm := range permissions {
		if perm.Resource != "*" || perm.GetEffect() == EffectDeny {
			named = append(named, perm)
		}
	}
	return e.evaluateWithDenyPrecedence(e.filterMatching(named, action, resource), username, nil), nil
}

// AuthorizeWithAttributes checks authorization with additional attributes for ABAC.
func (e *PolicyEvaluator) AuthorizeWithAttributes(ctx context.Context, action string, resource string, attributes map[string]string) (bool, error) {
	username := GetUser(ctx)
	if username == "" {
		return false, nil // No user in context = deny
	}

	// Get all permissions for the user
	permissions, err := e.getUserEffectivePermissions(username)
	if err != nil {
		return false, err
	}
	if len(permissions) == 0 {
		return false, nil // No permissions = deny
	}

	// Filter permissions that match the requested action and resource
	matching := e.filterMatching(permissions, action, resource)
	if len(matching) == 0 {
		return false, nil // No matching permissions = deny
	}

	// Evaluate conditions and apply deny precedence
	return e.evaluateWithDenyPrecedence(matching, username, attributes), nil
}

// getUserEffectivePermissions returns all permissions for a user including inherited ones.
func (e *PolicyEvaluator) getUserEffectivePermissions(username string) ([]Permission, error) {
	// Check if we have an extended manager with inheritance support
	if em, ok := e.manager.(ExtendedManager); ok {
		var roles []Role
		if reader, ok := em.(ErrorAwareInheritedRoleReader); ok {
			var err error
			roles, err = reader.GetRolesWithInheritanceWithError(username)
			if err != nil {
				return nil, err
			}
		} else {
			roles = em.GetRolesWithInheritance(username)
		}
		var allPerms []Permission
		for _, role := range roles {
			allPerms = append(allPerms, role.Permissions...)
		}
		return allPerms, nil
	}

	// Basic managers may also preserve read errors. Never evaluate a partial
	// result or silently downgrade a failed read to an ordinary policy denial.
	if reader, ok := e.manager.(ErrorAwareManager); ok {
		return reader.GetUserPermissionsWithError(username)
	}
	return e.manager.GetUserPermissions(username), nil
}

// filterMatching returns permissions that match the requested action and resource.
func (e *PolicyEvaluator) filterMatching(permissions []Permission, action, resource string) []Permission {
	var matching []Permission

	for _, perm := range permissions {
		// Check action match
		// The Roles editor offers "*". As a deny it covers every action.
		deniesAll := perm.Action == "*" && perm.GetEffect() == EffectDeny
		if !deniesAll && !MatchesAction(perm.Action, action) {
			continue
		}

		// Check resource match
		if !MatchesResource(perm.Resource, resource) {
			continue
		}

		matching = append(matching, perm)
	}

	return matching
}

// evaluateWithDenyPrecedence evaluates permissions with deny taking precedence.
// Order: explicit deny > explicit allow > implicit deny
func (e *PolicyEvaluator) evaluateWithDenyPrecedence(permissions []Permission, username string, attributes map[string]string) bool {
	var allowFound bool

	for _, perm := range permissions {
		// Check conditions
		if !e.evaluateConditions(perm, username, attributes) {
			continue // Condition not met, skip this permission
		}

		// Check effect
		effect := perm.GetEffect()
		if effect == EffectDeny {
			return false // Explicit deny wins immediately
		}

		if effect == EffectAllow {
			allowFound = true
		}
	}

	return allowFound // Return true only if we found an allow
}

// evaluateConditions checks if all conditions in a permission are satisfied.
func (e *PolicyEvaluator) evaluateConditions(perm Permission, username string, attributes map[string]string) bool {
	if len(perm.Conditions) == 0 {
		return true // No conditions = always matches
	}

	for key, expectedValue := range perm.Conditions {
		// Handle variable substitution
		expectedValue = e.substituteVariables(expectedValue, username, attributes)

		// Get actual value from attributes
		actualValue, exists := attributes[key]
		if !exists {
			return false // Required attribute missing
		}

		if actualValue != expectedValue {
			return false // Value doesn't match
		}
	}

	return true
}

// substituteVariables replaces ${variable} placeholders in condition values.
func (e *PolicyEvaluator) substituteVariables(value, username string, attributes map[string]string) string {
	// Replace ${user} with the current username
	value = strings.ReplaceAll(value, "${user}", username)

	// Replace ${attr.key} with attribute values
	for key, val := range attributes {
		value = strings.ReplaceAll(value, "${attr."+key+"}", val)
	}

	return value
}

// RBACAuthorizer wraps PolicyEvaluator to implement Authorizer for the RBAC system.
type RBACAuthorizer struct {
	evaluator *PolicyEvaluator
	adminMu   sync.RWMutex
	adminUser string
}

// NewRBACAuthorizer creates a new RBAC authorizer.
func NewRBACAuthorizer(manager Manager) *RBACAuthorizer {
	return &RBACAuthorizer{
		evaluator: NewPolicyEvaluator(manager),
	}
}

// Authorize checks if the user can perform the action on the resource.
func (a *RBACAuthorizer) Authorize(ctx context.Context, action string, resource string) (bool, error) {
	username := GetUser(ctx)

	// Admin user bypass
	a.adminMu.RLock()
	isAdmin := a.adminUser != "" && username == a.adminUser
	a.adminMu.RUnlock()
	if isAdmin {
		return true, nil
	}

	return a.evaluator.Authorize(ctx, action, resource)
}

// SetAdminUser sets the admin user who has full access.
func (a *RBACAuthorizer) SetAdminUser(username string) {
	a.adminMu.Lock()
	a.adminUser = username
	a.adminMu.Unlock()
}

// AttributeAuthorizer extends Authorizer with attribute-based authorization.
type AttributeAuthorizer interface {
	Authorizer
	AuthorizeWithAttributes(ctx context.Context, action string, resource string, attributes map[string]string) (bool, error)
}

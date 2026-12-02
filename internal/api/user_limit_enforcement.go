package api

import (
	"context"
	"net/http"

	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"github.com/rcourtman/pulse-go-rewrite/pkg/auth"
)

// maxUsersLimitForContext returns the max_users limit from the license for the current context.
// Returns 0 if no limit is set (unlimited).
func maxUsersLimitForContext(ctx context.Context) int {
	service := getLicenseServiceForContext(ctx)
	if service == nil {
		return 0
	}

	lic := service.Current()
	return maxUsersLimitFromLicensing(lic)
}

// currentUserCount returns the number of members in the organization.
func currentUserCount(org *models.Organization) int {
	if org == nil {
		return 0
	}
	return len(org.Members)
}

// enforceUserLimitForMemberAdd checks if adding a new member would exceed the max_users limit.
// Returns true if the request was blocked (402 written), false if allowed.
// Only call this for NEW member additions, not for role updates of existing members.
func enforceUserLimitForMemberAdd(w http.ResponseWriter, ctx context.Context, org *models.Organization) bool {
	limit := maxUsersLimitForContext(ctx)
	if limit <= 0 {
		return false // No limit set - unlimited
	}

	current := currentUserCount(org)
	if !exceedsUserLimitFromLicensing(current, 1, limit) {
		return false // Within limit
	}

	WriteLicenseRequired(
		w,
		maxUsersLicenseGateKey,
		userLimitExceededMessageFromLicensing(current, limit),
	)
	return true
}

func countSeatedRBACUsers(assignments []auth.UserRoleAssignment) int {
	count := 0
	for _, assignment := range assignments {
		if len(assignment.RoleIDs) > 0 {
			count++
		}
	}
	return count
}

// enforceUserLimitForRBACAssignment checks if assigning roles to a newly seated
// user would exceed the license max_users limit on single-instance RBAC.
// Returns (blocked, limitExceeded) where blocked=true means a response (402 or
// store error) was already written. Updating roles for an already-seated user
// or clearing roles ([]string{}) is always permitted.
func enforceUserLimitForRBACAssignment(
	w http.ResponseWriter,
	ctx context.Context,
	manager auth.Manager,
	username string,
	roleIDs []string,
) (bool, bool) {
	limit := maxUsersLimitForContext(ctx)
	if limit <= 0 || len(roleIDs) == 0 || manager == nil {
		return false, false
	}

	var existing auth.UserRoleAssignment
	var hasExisting bool
	var assignments []auth.UserRoleAssignment

	if errorAware, ok := manager.(auth.ErrorAwareManager); ok {
		var err error
		existing, hasExisting, err = errorAware.GetUserAssignmentWithError(username)
		if err != nil {
			writeRBACStoreError(w, err)
			return true, false
		}
		if hasExisting && len(existing.RoleIDs) > 0 {
			return false, false
		}
		assignments, err = errorAware.GetUserAssignmentsWithError()
		if err != nil {
			writeRBACStoreError(w, err)
			return true, false
		}
	} else {
		existing, hasExisting = manager.GetUserAssignment(username)
		if hasExisting && len(existing.RoleIDs) > 0 {
			return false, false
		}
		assignments = manager.GetUserAssignments()
	}

	current := countSeatedRBACUsers(assignments)
	if !exceedsUserLimitFromLicensing(current, 1, limit) {
		return false, false
	}

	WriteLicenseRequired(
		w,
		maxUsersLicenseGateKey,
		userLimitExceededMessageFromLicensing(current, limit),
	)
	return true, true
}

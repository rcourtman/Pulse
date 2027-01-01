package auth

import (
	"fmt"
	"slices"
	"testing"
)

// Guards: a loop of any length is saved, after which every request from anyone
// holding one of the roles fails.
func TestInheritanceLoopIsRefusedAtAnyDepth(t *testing.T) {
	for _, depth := range []int{2, 11, 25} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			s := openRBACGapStore(t)
			id := func(i int) string { return fmt.Sprintf("role-%d", i) }
			for i := range depth {
				role := Role{ID: id(i), Name: id(i)}
				if i == 0 {
					role.Permissions = []Permission{{Action: "read", Resource: "nodes"}}
				} else {
					role.ParentID = id(i - 1)
				}
				s.must(s.SaveRole(role))
			}
			s.must(s.UpdateUserRoles("alice", []string{id(depth - 1)}))

			if err := s.SaveRole(Role{ID: id(0), Name: id(0), ParentID: id(depth - 1)}); err == nil {
				t.Error("an inheritance loop was saved")
			}
			if !s.allowed("alice", "read", "nodes") {
				t.Error("alice lost access inherited from the first role")
			}
		})
	}
}

// Guards: a script or form that names a role twice gets a server error and the
// user's roles are not saved.
func TestRepeatedRoleIsAssignedOnce(t *testing.T) {
	s := openRBACGapStore(t)
	s.must(s.UpdateUserRoles("alice", []string{RoleViewer, RoleAuditor, RoleViewer}))
	s.reopen()
	assignment, ok := s.GetUserAssignment("alice")
	slices.Sort(assignment.RoleIDs)
	if want := []string{RoleAuditor, RoleViewer}; !ok || !slices.Equal(assignment.RoleIDs, want) {
		t.Errorf("roles = %v, want %v", assignment.RoleIDs, want)
	}
}

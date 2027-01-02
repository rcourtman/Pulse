package auth

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// rbacGapStore opens the role store in dir. reopen closes it and opens the
// same directory again, which is what a Pulse restart does.
type rbacGapStore struct {
	*SQLiteManager
	t   *testing.T
	dir string
}

func openRBACGapStore(t *testing.T) *rbacGapStore {
	t.Helper()
	s := &rbacGapStore{t: t, dir: t.TempDir()}
	s.open()
	t.Cleanup(func() { _ = s.SQLiteManager.Close() })
	return s
}

func (s *rbacGapStore) open() {
	s.t.Helper()
	m, err := NewSQLiteManager(SQLiteManagerConfig{DataDir: s.dir, MigrateFromFiles: true})
	if err != nil {
		s.t.Fatalf("open role store: %v", err)
	}
	s.SQLiteManager = m
}

func (s *rbacGapStore) reopen() {
	s.t.Helper()
	if err := s.SQLiteManager.Close(); err != nil {
		s.t.Fatalf("close role store: %v", err)
	}
	s.open()
}

func (s *rbacGapStore) must(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatal(err)
	}
}

// allowed asks the authorizer every request goes through.
func (s *rbacGapStore) allowed(user, action, resource string) bool {
	s.t.Helper()
	ok, err := NewRBACAuthorizer(s.SQLiteManager).Authorize(WithUser(context.Background(), user), action, resource)
	if err != nil {
		s.t.Fatalf("authorize %s %s %s: %v", user, action, resource, err)
	}
	return ok
}

// Guards: an administrator takes a permission, a role or a user away, and the
// person still has the access now or gets it back when Pulse restarts.
func TestWithdrawnAccessStaysWithdrawnAfterRestart(t *testing.T) {
	for _, tc := range []struct {
		name     string
		withdraw func(*rbacGapStore) error
	}{
		{"permission removed from the role", func(s *rbacGapStore) error {
			return s.SaveRole(Role{ID: "ops", Name: "Ops", Permissions: []Permission{{Action: "read", Resource: "nodes"}}})
		}},
		{"role taken from the user", func(s *rbacGapStore) error { return s.RemoveRole("alice", "ops") }},
		{"role list replaced", func(s *rbacGapStore) error { return s.UpdateUserRoles("alice", []string{RoleViewer}) }},
		{"user removed", func(s *rbacGapStore) error {
			deleted, err := s.DeleteUser("alice")
			if err == nil && !deleted {
				return errors.New("user was not deleted")
			}
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openRBACGapStore(t)
			s.must(s.SaveRole(Role{ID: "ops", Name: "Ops", Permissions: []Permission{
				{Action: "read", Resource: "nodes"}, {Action: "write", Resource: "nodes"},
			}}))
			s.must(s.SaveRole(Role{ID: "other", Name: "Other", Permissions: []Permission{{Action: "write", Resource: "nodes"}}}))
			s.must(s.AssignRole("alice", "ops"))
			s.must(s.AssignRole("bob", "other"))
			if !s.allowed("alice", "write", "nodes") {
				t.Fatal("alice cannot write before the change")
			}

			s.must(tc.withdraw(s))
			for _, when := range []string{"at once", "after a restart"} {
				if s.allowed("alice", "write", "nodes") {
					t.Errorf("%s: alice can still write", when)
				}
				if !s.allowed("bob", "write", "nodes") {
					t.Errorf("%s: bob lost access nobody withdrew", when)
				}
				s.reopen()
			}
		})
	}
}

// Guards: a refused edit half-applies, leaving a role with no permissions or a
// user with no roles.
func TestRefusedAccessChangeKeepsPreviousAccess(t *testing.T) {
	s := openRBACGapStore(t)
	s.must(s.SaveRole(Role{ID: "ops", Name: "Ops", Permissions: []Permission{{Action: "write", Resource: "nodes"}}}))
	s.must(s.UpdateUserRoles("alice", []string{"ops"}))

	if err := s.SaveRole(Role{ID: "ops", Name: "Ops", ParentID: "missing"}); err == nil {
		t.Error("a role was saved with a parent that does not exist")
	}
	if err := s.UpdateUserRoles("alice", []string{RoleViewer, "missing"}); err == nil {
		t.Error("a user was given a role that does not exist")
	}
	if err := s.AssignRole("alice", "missing"); err == nil {
		t.Error("a role that does not exist was assigned")
	}

	s.reopen()
	if !s.allowed("alice", "write", "nodes") {
		t.Error("a refused change took away alice's access")
	}
	if s.allowed("alice", "read", "vms") {
		t.Error("a refused role list was partly applied")
	}
}

// Guards: moving a person's saved access to their stable sign-in identity loses
// the roles, or leaves the old name holding them for someone else to use.
func TestIdentityMigrationMovesAccessOnce(t *testing.T) {
	const old, principal = "alice@example.com", "sso:oidc:okta:alice"
	s := openRBACGapStore(t)
	s.must(s.UpdateUserRoles(old, []string{RoleOperator}))
	s.must(s.MigrateUserAssignment(old, principal))
	s.reopen()

	if !s.allowed(principal, "write", "nodes") {
		t.Error("the new identity did not receive the saved role")
	}
	if s.allowed(old, "read", "nodes") {
		t.Error("the old name still has access")
	}
	if _, exists := s.GetUserAssignment(old); exists {
		t.Error("the old name is still listed as a user")
	}
}

// Guards: a sign-in name chosen to match another person's identity takes over
// that person's access.
func TestIdentityMigrationNeverTakesABoundIdentity(t *testing.T) {
	s := openRBACGapStore(t)
	const bound, canonical, attacker = "bob@example.com", "SSO:oidc:okta:bob", "sso:oidc:okta:mallory"
	s.must(s.UpdateUserRoles(bound, []string{RoleAdmin}))
	s.must(s.UpsertUserIdentity(bound, UserIdentityMetadata{ProviderType: "oidc", ProviderID: "okta"}))
	s.must(s.UpdateUserRoles(canonical, []string{RoleAdmin}))

	for _, victim := range []string{bound, canonical} {
		if err := s.MigrateUserAssignment(victim, attacker); err == nil {
			t.Errorf("%s was migrated to another identity", victim)
		}
		if !s.allowed(victim, "write", "nodes") {
			t.Errorf("%s lost their access", victim)
		}
	}
	if s.allowed(attacker, "read", "nodes") {
		t.Error("the other identity gained access")
	}
}

// Guards: pointing an existing provider at a different server lets that
// server's users inherit the identities of the first one.
func TestProviderKeepsItsFirstIssuer(t *testing.T) {
	s := openRBACGapStore(t)
	bind := func(typ, id, issuer string) string {
		t.Helper()
		got, err := s.GetOrBindProviderOriginalIssuer(typ, id, issuer)
		s.must(err)
		return got
	}
	const first, second = "https://first.example.com", "https://second.example.com"
	s.must(s.BindProviderOriginalIssuer("oidc", "main", first))
	s.reopen()
	if got := bind("OIDC", " main ", second); got != first {
		t.Errorf("issuer = %q, want the first one", got)
	}
	if got := bind("oidc", "other", second); got != second {
		t.Errorf("another provider's issuer = %q, want its own", got)
	}
	if got := bind("saml", "main", second); got != second {
		t.Errorf("another protocol's issuer = %q, want its own", got)
	}
}

// Guards: an upgrade from the file-based store drops an inherited deny or a
// condition, so people come out of it with more access than they had.
func TestLegacyRestrictionsStillApplyAfterUpgrade(t *testing.T) {
	s := openRBACGapStore(t)
	// The child is listed before the parent it inherits its deny from.
	s.must(os.WriteFile(filepath.Join(s.dir, "rbac_roles.json"), []byte(`[
		{"id":"child","name":"Child","parentId":"base","permissions":[
			{"action":"read","resource":"*"},
			{"action":"write","resource":"nodes","conditions":{"tag":"lab"}}]},
		{"id":"base","name":"Base","permissions":[{"action":"read","resource":"settings","effect":"deny"}]}]`), 0o600))
	s.must(os.WriteFile(filepath.Join(s.dir, "rbac_assignments.json"), []byte(`[{"username":"alice","roleIds":["child"]}]`), 0o600))
	s.reopen()
	s.must(s.MigrationError())

	if !s.allowed("alice", "read", "nodes") {
		t.Error("alice lost her access in the upgrade")
	}
	if s.allowed("alice", "read", "settings") {
		t.Error("the inherited deny was lost in the upgrade")
	}
	if s.allowed("alice", "write", "nodes") {
		t.Error("a conditional grant became unconditional in the upgrade")
	}
}

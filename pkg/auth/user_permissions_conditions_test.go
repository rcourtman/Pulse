package auth

import "testing"

func TestUserPermissionsListRulesThatDifferInConditions(t *testing.T) {
	manager, err := NewSQLiteManager(SQLiteManagerConfig{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	rule := func(tag string) Permission {
		return Permission{Action: "write", Resource: "nodes", Effect: EffectDeny, Conditions: map[string]string{"tag": tag, "site": "a"}}
	}
	for id, perms := range map[string][]Permission{"one": {rule("prod"), rule("lab")}, "two": {rule("prod")}} {
		if err := manager.SaveRole(Role{ID: id, Name: id, Permissions: perms}); err != nil {
			t.Fatal(err)
		}
	}
	if err := manager.UpdateUserRoles("alice", []string{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	perms, err := manager.GetUserPermissionsWithError("alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(perms) != 2 {
		t.Fatalf("got %d rules, want the prod and lab rules once each: %+v", len(perms), perms)
	}
}

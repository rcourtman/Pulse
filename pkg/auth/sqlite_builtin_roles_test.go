package auth

import (
	"database/sql"
	"path/filepath"
	"testing"

	pdb "github.com/rcourtman/pulse-go-rewrite/pkg/db"
)

// A full disk or a kill on first start can stop the built-in roles halfway.
// The next start must finish them: nobody can edit a built-in role, so one
// left without permissions would lock its users out for good.
func TestBuiltInRolesAreCompleteAfterAnInterruptedFirstStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	cfg := SQLiteManagerConfig{DataDir: dir}

	// Lay down the tables, then empty them again with one insert set to fail.
	m, err := NewSQLiteManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{}
	for _, role := range m.GetRoles() {
		want[role.ID] = len(role.Permissions)
	}
	if want[RoleAdmin] == 0 || want[RoleOperator] < 2 {
		t.Fatalf("unexpected built-in roles: %v", want)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	exec := func(statement string) {
		t.Helper()
		db, err := pdb.OpenSQLite(filepath.Join(dir, "rbac", "rbac.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer func(db *sql.DB) { _ = db.Close() }(db)
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM rbac_permissions; DELETE FROM rbac_roles;
		CREATE TRIGGER disk_full BEFORE INSERT ON rbac_permissions WHEN NEW.resource = 'containers'
		BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END;`)

	if broken, err := NewSQLiteManager(cfg); err == nil {
		_ = broken.Close()
		t.Fatal("first start must report the failed write")
	}
	exec(`DROP TRIGGER disk_full`)

	m, err = NewSQLiteManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, role := range m.GetRoles() {
		if len(role.Permissions) != want[role.ID] {
			t.Errorf("role %s has %d permissions, want %d", role.ID, len(role.Permissions), want[role.ID])
		}
		delete(want, role.ID)
	}
	if len(want) != 0 {
		t.Errorf("built-in roles missing: %v", want)
	}
}

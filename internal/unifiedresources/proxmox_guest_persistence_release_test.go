//go:build release

package unifiedresources

import (
	"github.com/rcourtman/pulse-go-rewrite/internal/models"
	"testing"
)

func TestGuestIdentityReleaseBoundary(t *testing.T) {
	db, err := NewSQLiteResourceStore(t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='proxmox_guest_identity'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("unexpected development table %d %v", count, err)
	}
	if _, err := db.db.Exec("CREATE TABLE proxmox_guest_identity(binding TEXT PRIMARY KEY, owner TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	adapter := NewMonitorAdapter(NewRegistry(db))
	for _, uid := range []string{"first", "next"} {
		adapter.PopulateFromSnapshot(models.StateSnapshot{VMs: []models.VM{{ID: "lab:a:801", VMID: 801, Node: "a", Instance: "lab", GuestUID: uid}}})
		if adapter.GetByType(ResourceTypeVM)[0].ID != ProxmoxGuestCanonicalID(ResourceTypeVM, "lab", 801) {
			t.Fatal("development identity escaped into release")
		}
	}
	if err := db.db.QueryRow("SELECT count(*) FROM proxmox_guest_identity").Scan(&count); err != nil || count != 0 {
		t.Fatalf("release wrote development bindings %d %v", count, err)
	}
}
